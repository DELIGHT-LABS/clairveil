package scan

import (
	"context"
	"errors"
	"math/big"
	"testing"

	privacyamount "github.com/DELIGHT-LABS/clairveil/x/privacy/amount"
	cmttypes "github.com/cometbft/cometbft/rpc/core/types"
	"github.com/stretchr/testify/require"

	privacyfield "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/field"
	privacyidentity "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/identity"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
)

type typedPrivacyScanSource struct {
	latest    int64
	responses []*privacytypes.QueryPrivacyScanResponse
	errors    []error
	requests  []*privacytypes.PrivacyScanCursorV1
}

func (s *typedPrivacyScanSource) LatestBlockHeight(context.Context) (int64, error) {
	return s.latest, nil
}
func (s *typedPrivacyScanSource) SearchPrivacyTxs(context.Context, int64, int, int) ([]*cmttypes.ResultTx, error) {
	return nil, errors.New("lossy ABCI fallback must not be called")
}
func (s *typedPrivacyScanSource) PrivacyScan(_ context.Context, after *privacytypes.PrivacyScanCursorV1, _, _ uint32, _ uint64, _ []string) (*privacytypes.QueryPrivacyScanResponse, error) {
	s.requests = append(s.requests, &privacytypes.PrivacyScanCursorV1{Height: after.Height, GlobalSequence: after.GlobalSequence, OutputIndex: after.OutputIndex})
	if len(s.errors) > 0 {
		err := s.errors[0]
		s.errors = s.errors[1:]
		if err != nil {
			return nil, err
		}
	}
	response := s.responses[0]
	s.responses = s.responses[1:]
	return response, nil
}

func TestTypedScannerRecovers32OutputsAndRetriesTransactionally(t *testing.T) {
	rootSeed := []byte("typed-batch-32-output-wallet")
	outputs, used := typedOwnedBatchOutputs(t, rootSeed, 32)
	first := &privacytypes.QueryPrivacyScanResponse{
		Outputs: outputs[:17], Summaries: []*privacytypes.PrivacyScanSummaryV2{typedSummary(outputs[0], len(outputs))}, NextCursor: &privacytypes.PrivacyScanCursorV1{Height: 10, GlobalSequence: 7, OutputIndex: 16}, HasMore: true, ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2,
	}
	second := &privacytypes.QueryPrivacyScanResponse{
		Outputs: outputs[17:], Summaries: []*privacytypes.PrivacyScanSummaryV2{typedSummary(outputs[0], len(outputs))}, NextCursor: &privacytypes.PrivacyScanCursorV1{Height: 10, GlobalSequence: 7, OutputIndex: 31}, ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2,
	}
	wallet := &LocalWalletData{}
	checker := &stubBatchNullifierUsageChecker{batchUsed: used}
	failing := &typedPrivacyScanSource{latest: 10, responses: []*privacytypes.QueryPrivacyScanResponse{first}, errors: []error{nil, errors.New("temporary typed query failure")}}
	_, err := SyncNotes(context.Background(), failing, checker, nil, SyncInput{UserAddress: "clair1typed", RootSeed: rootSeed, Wallet: wallet, PageLimit: 17})
	require.ErrorContains(t, err, "ABCI fallback disabled")
	require.Empty(t, wallet.Notes)
	require.Zero(t, wallet.LastHeight)
	require.Zero(t, wallet.LastSequence)
	require.Zero(t, wallet.LastOutputIndex)

	retry := &typedPrivacyScanSource{latest: 10, responses: []*privacytypes.QueryPrivacyScanResponse{first, second}}
	result, err := SyncNotes(context.Background(), retry, checker, nil, SyncInput{UserAddress: "clair1typed", RootSeed: rootSeed, Wallet: wallet, PageLimit: 17})
	require.NoError(t, err)
	require.Len(t, result.Notes, 32)
	require.Equal(t, uint32(31), result.Wallet.LastOutputIndex)
	require.Equal(t, uint64(7), result.Wallet.LastSequence)
	require.Len(t, retry.requests, 2)
	require.Equal(t, uint32(16), retry.requests[1].OutputIndex)
	seen := make(map[string]struct{}, 32)
	for _, note := range result.Notes {
		_, duplicate := seen[note.Commitment]
		require.False(t, duplicate)
		seen[note.Commitment] = struct{}{}
	}
}

func TestTypedScannerFailedResetPreservesExistingWallet(t *testing.T) {
	rootSeed := []byte("typed-wallet-failed-reset")
	outputs, used := typedOwnedBatchOutputs(t, rootSeed, 1)
	first := &privacytypes.QueryPrivacyScanResponse{
		Outputs: outputs, Summaries: []*privacytypes.PrivacyScanSummaryV2{typedSummary(outputs[0], len(outputs))}, NextCursor: &privacytypes.PrivacyScanCursorV1{Height: 10, GlobalSequence: 7},
		HasMore: true, ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2,
	}
	for _, force := range []bool{true, false} {
		for _, firstPageFails := range []bool{true, false} {
			wallet := &LocalWalletData{Network: testScanNetwork.Identity, LastHeight: 12, LastSequence: 8, LastOutputIndex: 3,
				Notes: []SecretFoundNote{{Nullifier: "aa", IsSpent: true, Height: 12}},
			}
			source := &typedPrivacyScanSource{latest: 10, responses: []*privacytypes.QueryPrivacyScanResponse{first},
				errors: []error{nil, errors.New("scan failed")}}
			if firstPageFails {
				source.errors = source.errors[1:]
			}
			originalNotes := append([]SecretFoundNote(nil), wallet.Notes...)
			original := *wallet
			original.Notes = originalNotes
			result, err := SyncNotes(context.Background(), source, &stubBatchNullifierUsageChecker{batchUsed: used}, nil,
				SyncInput{UserAddress: "clair1typed", RootSeed: rootSeed, Wallet: wallet, Network: &testScanNetwork, ForceRescan: force})
			require.ErrorContains(t, err, "scan failed")
			require.Nil(t, result)
			require.Equal(t, original, *wallet)
		}
	}
}

func TestTypedScannerResumesPartialCursorAtSameHeight(t *testing.T) {
	rootSeed := []byte("typed-wallet-resume-at-tip")
	outputs, used := typedOwnedBatchOutputs(t, rootSeed, 2)
	after := &privacytypes.PrivacyScanCursorV1{Height: 10, GlobalSequence: 7}
	last := &privacytypes.PrivacyScanCursorV1{Height: 10, GlobalSequence: 7, OutputIndex: 1}
	summaries := []*privacytypes.PrivacyScanSummaryV2{typedSummary(outputs[0], 2)}
	page := &privacytypes.QueryPrivacyScanResponse{Outputs: outputs[:1], Summaries: summaries, NextCursor: after,
		ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2}
	source := &typedPrivacyScanSource{latest: 10, responses: []*privacytypes.QueryPrivacyScanResponse{page}}
	checker := &stubBatchNullifierUsageChecker{batchUsed: used}
	input := SyncInput{UserAddress: "clair1typed", RootSeed: rootSeed, Network: &testScanNetwork,
		Wallet: &LocalWalletData{Network: testScanNetwork.Identity}}
	_, err := SyncNotes(context.Background(), source, checker, nil, input)
	require.ErrorContains(t, err, "incomplete output event")
	require.Zero(t, input.Wallet.LastHeight)

	page.HasMore = true
	changed := *summaries[0]
	outputs[1].TxHash[0] = 1
	changed.TxHash = outputs[1].TxHash
	second := &privacytypes.QueryPrivacyScanResponse{Outputs: outputs[1:], Summaries: []*privacytypes.PrivacyScanSummaryV2{&changed},
		NextCursor: last, ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2}
	source.responses = []*privacytypes.QueryPrivacyScanResponse{page, second}
	_, err = SyncNotes(t.Context(), source, checker, nil, input)
	require.ErrorContains(t, err, "previously announced")
	require.Zero(t, input.Wallet.LastHeight)
	require.Empty(t, input.Wallet.Notes)

	second.Summaries = summaries
	source.responses = []*privacytypes.QueryPrivacyScanResponse{page, second}
	_, err = SyncNotes(t.Context(), source, checker, nil, input)
	require.ErrorContains(t, err, "tx/effect identity mismatch")
	require.Zero(t, input.Wallet.LastHeight)
	require.Empty(t, input.Wallet.Notes)

	outputs[1].TxHash = outputs[0].TxHash
	second.Summaries = summaries
	source.responses = []*privacytypes.QueryPrivacyScanResponse{page, second}
	full, err := SyncNotes(t.Context(), source, checker, nil, input)
	require.NoError(t, err)
	require.Len(t, full.Notes, 2)

	input.Wallet = &LocalWalletData{Network: testScanNetwork.Identity, LastHeight: after.Height, LastSequence: after.GlobalSequence}
	source.responses = []*privacytypes.QueryPrivacyScanResponse{{Outputs: outputs[1:], Summaries: summaries, NextCursor: last,
		ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2}}
	result, err := SyncNotes(context.Background(), source, checker, nil, input)
	require.NoError(t, err)
	require.Equal(t, after, source.requests[len(source.requests)-1])
	require.Equal(t, uint32(1), result.Wallet.LastOutputIndex)
	require.Len(t, result.Notes, 1)
}

func TestTypedScannerResumesAnnouncedEventBeforeSavingCursor(t *testing.T) {
	seed := []byte("typed-wallet-byte-limit")
	outputs, used := typedOwnedBatchOutputs(t, seed, 1)
	firstCursor := &privacytypes.PrivacyScanCursorV1{Height: 10, GlobalSequence: 6}
	announced := typedSummary(outputs[0], 1)
	first := &privacytypes.QueryPrivacyScanResponse{ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2, HasMore: true,
		NextCursor: firstCursor, Summaries: []*privacytypes.PrivacyScanSummaryV2{{Height: 10, GlobalSequence: 6}, announced}}
	second := &privacytypes.QueryPrivacyScanResponse{ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2, NextCursor: firstCursor}
	source := &typedPrivacyScanSource{latest: 10, responses: []*privacytypes.QueryPrivacyScanResponse{first, second}}
	wallet := &LocalWalletData{}
	input := SyncInput{UserAddress: "clair1typed", RootSeed: seed, Wallet: wallet}
	checker := &stubBatchNullifierUsageChecker{batchUsed: used}
	_, err := SyncNotes(t.Context(), source, checker, nil, input)
	require.ErrorContains(t, err, "previously announced")
	require.Zero(t, wallet.LastHeight)
	require.Empty(t, wallet.Notes)

	second.Summaries, second.Outputs = []*privacytypes.PrivacyScanSummaryV2{announced}, outputs
	second.NextCursor = &privacytypes.PrivacyScanCursorV1{Height: 10, GlobalSequence: 7}
	source.responses = []*privacytypes.QueryPrivacyScanResponse{first, second}
	result, err := SyncNotes(t.Context(), source, checker, nil, input)
	require.NoError(t, err)
	require.Len(t, result.Notes, 1)
	require.Equal(t, uint64(7), result.Wallet.LastSequence)
}

func TestTypedScannerRediscoversIndexedGenesisNotesAndKeepsConfirmedSpends(t *testing.T) {
	ctx := context.Background()
	rootSeed := []byte("typed-genesis-restart-wallet")
	outputs, used := typedOwnedBatchOutputs(t, rootSeed, 1)
	output := outputs[0]
	output.CircuitSetId, output.AuditKeyEpoch = privacytypes.AuditFieldCircuitSetID, 2
	spend, _, _, err := privacyidentity.DeriveSpendKeys(rootSeed)
	require.NoError(t, err)
	view, _, _, err := privacyidentity.DeriveViewKeys(rootSeed)
	require.NoError(t, err)
	found, err := ProcessSecretPrivacyScanOutput(output, rootSeed, &spend, &view, false)
	require.NoError(t, err)

	network := testScanNetwork
	network.GenesisCommitments = map[[32]byte]struct{}{[32]byte(output.Commitment): {}}
	old := *found
	old.Height, old.GlobalSequence, old.AuditKeyEpoch = 9, 6, 1
	wallet := &LocalWalletData{LastHeight: 11, LastSequence: 9, Notes: []SecretFoundNote{old}}
	cursor := &privacytypes.PrivacyScanCursorV1{Height: output.Height, GlobalSequence: output.GlobalSequence}
	source := &typedPrivacyScanSource{latest: 11, responses: []*privacytypes.QueryPrivacyScanResponse{
		{Outputs: outputs, Summaries: []*privacytypes.PrivacyScanSummaryV2{typedSummary(outputs[0], 1)},
			NextCursor: cursor, ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2},
	}}
	used[found.Nullifier] = true
	checker := &stubBatchNullifierUsageChecker{batchUsed: used}
	input := SyncInput{UserAddress: "clair1typed", RootSeed: rootSeed, Network: &network, Wallet: wallet}
	result, err := SyncNotes(ctx, source, checker, nil, input)
	require.NoError(t, err)
	require.Equal(t, &privacytypes.PrivacyScanCursorV1{}, source.requests[0])
	require.Equal(t, 1, result.Diagnostics.NewNotesFound)
	require.Len(t, result.Notes, 1)
	require.Equal(t, found.Height, result.Notes[0].Height)
	require.Equal(t, found.AuditKeyEpoch, result.Notes[0].AuditKeyEpoch)
	require.True(t, result.Notes[0].IsSpent)
	require.Equal(t, old, wallet.Notes[0])

	home := t.TempDir()
	require.NoError(t, SaveLocalWalletFile(NetworkWalletFilePath(home, input.UserAddress, network.Identity), result.Wallet))
	reloaded, err := LoadNetworkWalletFile(home, input.UserAddress, network.Identity)
	require.NoError(t, err)
	input.Wallet = reloaded.Wallet
	used[found.Nullifier] = false
	source.responses = []*privacytypes.QueryPrivacyScanResponse{{NextCursor: cursor, ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2}}
	result, err = SyncNotes(ctx, source, checker, nil, input)
	require.NoError(t, err)
	require.Len(t, result.Notes, 1)
	require.True(t, result.Notes[0].IsSpent)
}

func TestTypedScannerPreservesConfirmedSpendsAcrossSameGenesisRescans(t *testing.T) {
	ctx := context.Background()
	rootSeed := []byte("wallet-rescan-spent")
	outputs, used := typedOwnedBatchOutputs(t, rootSeed, 1)
	output := outputs[0]
	cursor := &privacytypes.PrivacyScanCursorV1{Height: output.Height, GlobalSequence: output.GlobalSequence}
	page := &privacytypes.QueryPrivacyScanResponse{
		Outputs: outputs, Summaries: []*privacytypes.PrivacyScanSummaryV2{typedSummary(outputs[0], len(outputs))}, NextCursor: cursor, ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2,
	}
	source := &typedPrivacyScanSource{latest: output.Height, responses: []*privacytypes.QueryPrivacyScanResponse{page}}
	for nullifier := range used {
		used[nullifier] = true
	}
	checker := &stubBatchNullifierUsageChecker{batchUsed: used}
	input := SyncInput{UserAddress: "clair1typed", RootSeed: rootSeed, Network: &testScanNetwork}
	result, err := SyncNotes(ctx, source, checker, nil, input)
	require.NoError(t, err)
	require.Len(t, result.Notes, 1)
	require.True(t, result.Notes[0].IsSpent)

	input.Wallet, input.ForceRescan = result.Wallet, true
	used[result.Notes[0].Nullifier] = false
	source.responses = []*privacytypes.QueryPrivacyScanResponse{page}
	result, err = SyncNotes(ctx, source, checker, nil, input)
	require.NoError(t, err)
	require.True(t, result.Diagnostics.ForcedRescan)
	require.Equal(t, &privacytypes.PrivacyScanCursorV1{}, source.requests[1])
	require.Len(t, result.Notes, 1)
	require.True(t, result.Notes[0].IsSpent)

	input.ForceRescan = false
	source.latest = output.Height - 1
	source.responses = []*privacytypes.QueryPrivacyScanResponse{{NextCursor: &privacytypes.PrivacyScanCursorV1{}, ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2}}
	result, err = SyncNotes(ctx, source, checker, nil, input)
	require.NoError(t, err)
	require.True(t, result.Diagnostics.RollbackReset)
	require.Zero(t, result.Wallet.LastHeight)
	require.Zero(t, result.Diagnostics.NewNotesFound)
	require.Len(t, result.Notes, 1)
	require.True(t, result.Notes[0].IsSpent)

	home := t.TempDir()
	path := NetworkWalletFilePath(home, input.UserAddress, testScanNetwork.Identity)
	require.NoError(t, SaveLocalWalletFile(path, result.Wallet))
	reloaded, err := LoadNetworkWalletFile(home, input.UserAddress, testScanNetwork.Identity)
	require.NoError(t, err)
	input.Wallet = reloaded.Wallet
	source.latest = output.Height
	source.responses = []*privacytypes.QueryPrivacyScanResponse{page}
	result, err = SyncNotes(ctx, source, checker, nil, input)
	require.NoError(t, err)
	require.Equal(t, &privacytypes.PrivacyScanCursorV1{}, source.requests[3])
	require.Equal(t, cursor.Height, result.Wallet.LastHeight)
	require.Len(t, result.Notes, 1)
	require.True(t, result.Notes[0].IsSpent)
	spendable, _, err := SummarizeSpendableNotes(result.Notes)
	require.NoError(t, err)
	require.Empty(t, spendable)
}

func TestTypedScannerCarriesKnownOutputCountAcrossPages(t *testing.T) {
	rootSeed := []byte("typed-wallet-carry-output-count")
	outputs, used := typedOwnedBatchOutputs(t, rootSeed, 2)
	input := SyncInput{UserAddress: "clair1typed", RootSeed: rootSeed}
	source := &typedPrivacyScanSource{latest: 10, responses: []*privacytypes.QueryPrivacyScanResponse{
		{Outputs: outputs[:1], Summaries: []*privacytypes.PrivacyScanSummaryV2{typedSummary(outputs[0], 3)},
			NextCursor: &privacytypes.PrivacyScanCursorV1{Height: 10, GlobalSequence: 7}, HasMore: true, ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2},
		{Outputs: outputs[1:], Summaries: []*privacytypes.PrivacyScanSummaryV2{typedSummary(outputs[0], 3)}, NextCursor: &privacytypes.PrivacyScanCursorV1{Height: 10, GlobalSequence: 7, OutputIndex: 1},
			ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2},
	}}
	result, err := SyncNotes(context.Background(), source, &stubBatchNullifierUsageChecker{batchUsed: used}, nil, input)
	require.ErrorContains(t, err, "incomplete output event")
	require.Nil(t, result)
}

func TestTypedScannerAllowsCursorPastLastOutputForZeroOutputTail(t *testing.T) {
	rootSeed := []byte("typed-zero-output-tail-wallet")
	outputs, used := typedOwnedBatchOutputs(t, rootSeed, 1)
	source := &typedPrivacyScanSource{
		latest: 11,
		responses: []*privacytypes.QueryPrivacyScanResponse{{
			Summaries: []*privacytypes.PrivacyScanSummaryV2{
				typedSummary(outputs[0], 1),
				{Height: 11, GlobalSequence: 8, OutputCount: 0},
			},
			Outputs:           outputs,
			NextCursor:        &privacytypes.PrivacyScanCursorV1{Height: 11, GlobalSequence: 8, OutputIndex: 0},
			ScannedEventCount: 2,
			ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2,
		}},
	}

	result, err := SyncNotes(context.Background(), source, &stubBatchNullifierUsageChecker{batchUsed: used}, nil, SyncInput{UserAddress: "clair1typed", RootSeed: rootSeed, Wallet: &LocalWalletData{}})
	require.NoError(t, err)
	require.Len(t, result.Notes, 1)
	require.Equal(t, int64(11), result.Wallet.LastHeight)
	require.Equal(t, uint64(8), result.Wallet.LastSequence)
	require.Zero(t, result.Wallet.LastOutputIndex)
}

func TestTypedScannerRejectsCursorAdvancePastIncompleteOutputEvent(t *testing.T) {
	rootSeed := []byte("typed-incomplete-event-wallet")
	outputs, used := typedOwnedBatchOutputs(t, rootSeed, 1)
	source := &typedPrivacyScanSource{
		latest: 11,
		responses: []*privacytypes.QueryPrivacyScanResponse{{
			Summaries: []*privacytypes.PrivacyScanSummaryV2{
				typedSummary(outputs[0], 2),
				{Height: 11, GlobalSequence: 8, OutputCount: 0},
			},
			Outputs:           outputs,
			NextCursor:        &privacytypes.PrivacyScanCursorV1{Height: 11, GlobalSequence: 8, OutputIndex: 0},
			ScannedEventCount: 2,
			ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2,
		}},
	}

	wallet := &LocalWalletData{}
	_, err := SyncNotes(context.Background(), source, &stubBatchNullifierUsageChecker{batchUsed: used}, nil, SyncInput{UserAddress: "clair1typed", RootSeed: rootSeed, Wallet: wallet})
	require.ErrorContains(t, err, "incomplete output event")
	require.Empty(t, wallet.Notes)
	require.Zero(t, wallet.LastHeight)
}

func TestTypedScannerFailsClosedAfterOwnedPlaintextCommitmentMismatch(t *testing.T) {
	rootSeed := []byte("typed-batch-corrupt-wallet")
	outputs, used := typedOwnedBatchOutputs(t, rootSeed, 1)
	outputs[0].Commitment = append([]byte(nil), outputs[0].Commitment...)
	outputs[0].Commitment[31] ^= 1
	source := &typedPrivacyScanSource{latest: 10, responses: []*privacytypes.QueryPrivacyScanResponse{{Outputs: outputs, Summaries: []*privacytypes.PrivacyScanSummaryV2{typedSummary(outputs[0], len(outputs))}, NextCursor: &privacytypes.PrivacyScanCursorV1{Height: 10, GlobalSequence: 7}, ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2}}}
	_, err := SyncNotes(context.Background(), source, &stubBatchNullifierUsageChecker{batchUsed: used}, nil, SyncInput{UserAddress: "clair1typed", RootSeed: rootSeed, Wallet: &LocalWalletData{}})
	require.ErrorContains(t, err, "commitment mismatch")
}

func TestTypedScannerAllowsLegacy2x2SelfViewOnlyOnRealOutput(t *testing.T) {
	outputs := []*privacytypes.PrivacyScanOutputV2{
		{Height: 10, GlobalSequence: 7, OutputIndex: 0, EventType: privacytypes.EventTypeShieldedTransfer, SelfViewDisclosurePayload: []byte{1}},
		{Height: 10, GlobalSequence: 7, OutputIndex: 1, EventType: privacytypes.EventTypeShieldedTransfer},
	}
	response := &privacytypes.QueryPrivacyScanResponse{
		Outputs: outputs, Summaries: []*privacytypes.PrivacyScanSummaryV2{typedSummary(outputs[0], len(outputs))}, NextCursor: &privacytypes.PrivacyScanCursorV1{Height: 10, GlobalSequence: 7, OutputIndex: 1}, ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2,
	}
	require.NoError(t, validateTypedScanResponseForSync(response, &privacytypes.PrivacyScanCursorV1{}, make(map[string]bool)))
}

func TestTypedScannerBatchSelfViewAcrossPages(t *testing.T) {
	size, err := privacytypes.EncryptedEnvelopeV1Size(privacytypes.EnvelopeSelfViewDisclosureV1)
	require.NoError(t, err)
	payload, err := privacytypes.WrapEncryptedEnvelopeV1(privacytypes.EnvelopeSelfViewDisclosureV1, make([]byte, size-privacytypes.EncryptedEnvelopeV1HeaderSize))
	require.NoError(t, err)
	first := &privacytypes.QueryPrivacyScanResponse{
		Outputs:    []*privacytypes.PrivacyScanOutputV2{{Height: 10, GlobalSequence: 7, OutputIndex: 0, EventType: privacytypes.EventTypeBatchTransferV1, SelfViewDisclosurePayload: payload}},
		NextCursor: &privacytypes.PrivacyScanCursorV1{Height: 10, GlobalSequence: 7}, HasMore: true, ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2,
	}
	second := &privacytypes.QueryPrivacyScanResponse{
		Outputs:    []*privacytypes.PrivacyScanOutputV2{{Height: 10, GlobalSequence: 7, OutputIndex: 1, EventType: privacytypes.EventTypeBatchTransferV1}},
		NextCursor: &privacytypes.PrivacyScanCursorV1{Height: 10, GlobalSequence: 7, OutputIndex: 1}, ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2,
	}
	for _, setID := range []string{privacytypes.ActiveCircuitSetID, privacytypes.AuditFieldCircuitSetID} {
		t.Run(setID, func(t *testing.T) {
			first.Outputs[0].CircuitSetId, second.Outputs[0].CircuitSetId = setID, setID
			first.Summaries = []*privacytypes.PrivacyScanSummaryV2{typedSummary(first.Outputs[0], 2)}
			second.Summaries = first.Summaries
			state := make(map[string]bool)
			require.NoError(t, validateTypedScanResponseForSync(first, &privacytypes.PrivacyScanCursorV1{}, state))
			err := validateTypedScanResponseForSync(second, first.NextCursor, state)
			if setID == privacytypes.ActiveCircuitSetID {
				require.ErrorContains(t, err, "batch self-view disclosure is not all-or-none")
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func typedSummary(o *privacytypes.PrivacyScanOutputV2, count int) *privacytypes.PrivacyScanSummaryV2 {
	return &privacytypes.PrivacyScanSummaryV2{
		Height: o.Height, GlobalSequence: o.GlobalSequence, OutputCount: uint32(count),
		EventType: o.EventType, TxHash: o.TxHash, EffectId: o.EffectId,
		CircuitSetId: o.CircuitSetId, PayloadVersion: o.PayloadVersion, ScanSchemaVersion: o.ScanSchemaVersion,
		AuditKeyId: o.AuditKeyId, AuditKeyEpoch: o.AuditKeyEpoch, AuditTargetPubkey: o.AuditTargetPubkey,
	}
}

func typedOwnedBatchOutputs(t *testing.T, rootSeed []byte, count int) ([]*privacytypes.PrivacyScanOutputV2, map[string]bool) {
	t.Helper()
	spendScalar, spendPubKey, _, err := privacyidentity.DeriveSpendKeys(rootSeed)
	require.NoError(t, err)
	_, viewPubKey, _, err := privacyidentity.DeriveViewKeys(rootSeed)
	require.NoError(t, err)
	_ = spendScalar
	outputs := make([]*privacytypes.PrivacyScanOutputV2, count)
	used := make(map[string]bool, count)
	for i := 0; i < count; i++ {
		note, err := privacytypes.NewNote(pointBigInt(&spendPubKey.X), pointBigInt(&spendPubKey.Y), pointBigInt(&viewPubKey.X), pointBigInt(&viewPubKey.Y), big.NewInt(int64(i+1)), "uclair", "typed-batch")
		require.NoError(t, err)
		commitment, err := privacyfield.CanonicalBytesFromBigInt(note.ComputeCommitment())
		require.NoError(t, err)
		raw, tag, err := privacycrypto.AsymEncryptWithViewTag(mustNoteBytes(t, note), *viewPubKey, commitment, uint32(i))
		require.NoError(t, err)
		ciphertext, err := privacytypes.WrapEncryptedEnvelopeV1(privacytypes.EnvelopeTransferNoteV1, raw)
		require.NoError(t, err)
		outputs[i] = &privacytypes.PrivacyScanOutputV2{Height: 10, GlobalSequence: 7, OutputIndex: uint32(i), EventType: privacytypes.EventTypeBatchTransferV1, Commitment: commitment, Ciphertext: ciphertext, ViewTag: tag, TxHash: make([]byte, 32)}
		nullifier, err := privacyfield.CanonicalHexFromBigInt(note.ComputeNullifier())
		require.NoError(t, err)
		used[nullifier] = false
	}
	return outputs, used
}

func TestTypedScannerSkipsForeignDepositAndRecoversOwnedDeposit(t *testing.T) {
	rootSeed := []byte("owned-deposit-wallet")
	outputs, used := typedOwnedBatchOutputs(t, rootSeed, 2)
	view, _, _, err := privacyidentity.DeriveViewKeys(rootSeed)
	require.NoError(t, err)
	for i, output := range outputs {
		ciphertext, err := privacytypes.UnwrapEncryptedEnvelopeV1(output.Ciphertext, privacytypes.EnvelopeTransferNoteV1)
		require.NoError(t, err)
		plaintext, err := privacycrypto.AsymDecrypt(ciphertext, view)
		require.NoError(t, err)
		encryptionSeed := rootSeed
		if i == 0 {
			encryptionSeed = []byte("another-wallet")
		}
		raw, err := privacycrypto.Encrypt(plaintext, encryptionSeed)
		clear(plaintext)
		require.NoError(t, err)
		output.EncryptedNote = wrapDepositNoteCipherText(t, raw)
		output.EventType = privacytypes.EventTypeDeposit
		output.GlobalSequence = uint64(7 + i)
		output.OutputIndex = 0
		output.Ciphertext = nil
		output.ViewTag = nil
	}
	source := &typedPrivacyScanSource{latest: 10, responses: []*privacytypes.QueryPrivacyScanResponse{{Outputs: outputs, Summaries: []*privacytypes.PrivacyScanSummaryV2{typedSummary(outputs[0], 1), typedSummary(outputs[1], 1)}, NextCursor: &privacytypes.PrivacyScanCursorV1{Height: 10, GlobalSequence: 8, OutputIndex: 0}, ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2}}}
	result, err := SyncNotes(context.Background(), source, &stubBatchNullifierUsageChecker{batchUsed: used}, nil, SyncInput{UserAddress: "clair1typed", RootSeed: rootSeed, Wallet: &LocalWalletData{}})
	require.NoError(t, err)
	require.Len(t, result.Notes, 1)
	require.Equal(t, privacyamount.FromUint64(2), result.Notes[0].Note.Amount)
	require.Equal(t, uint64(8), result.Wallet.LastSequence)
}

func TestBuildSecretFoundNotePropagatesProfileFailure(t *testing.T) {
	sx, sy := privacycrypto.FieldValueFromUint64(1), privacycrypto.FieldValueFromUint64(2)
	note := privacytypes.SecretNoteV1{ReceiverSpendPubKeyX: sx, ReceiverSpendPubKeyY: sy}
	t.Setenv("GODEBUG", "cpu.all=off")
	result, err := BuildSecretFoundNote(&note, nil)
	require.Error(t, err)
	require.Equal(t, SecretFoundNote{}, result)
}

func TestTypedScanRejectsMalformedViewTagBeforeDecrypt(t *testing.T) {
	seed := []byte("strict-view-tag")
	outputs, _ := typedOwnedBatchOutputs(t, seed, 1)
	spend, _, _, err := privacyidentity.DeriveSpendKeys(seed)
	require.NoError(t, err)
	view, _, _, err := privacyidentity.DeriveViewKeys(seed)
	require.NoError(t, err)
	for _, tag := range [][]byte{nil, {1}, {1, 2, 3}} {
		output := *outputs[0]
		output.ViewTag = tag
		note, err := ProcessSecretPrivacyScanOutput(&output, seed, &spend, &view, false)
		require.ErrorContains(t, err, "view tag has invalid framing")
		require.Nil(t, note)
	}
}
