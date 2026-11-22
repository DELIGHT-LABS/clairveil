package scan

import (
	"context"
	"encoding/hex"
	"errors"
	"math/big"
	"os"
	"strings"
	"testing"

	privacyamount "github.com/DELIGHT-LABS/clairveil/x/privacy/amount"
	abci "github.com/cometbft/cometbft/abci/types"
	cmttypes "github.com/cometbft/cometbft/rpc/core/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	privacyfield "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/field"
	privacyidentity "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/identity"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
)

var testScanNetwork = WalletNetwork{
	Identity: NetworkIdentity{ChainID: "scan-test", GenesisHash: strings.Repeat("a", 64)},
}

func TestSyncNotesFindsNotesAndMarksSpent(t *testing.T) {
	rootSeed := []byte("scan-service-root-seed")
	txNote, txRes := newScanServiceDepositTx(t, rootSeed, big.NewInt(7), "uclair", 11)
	existingFound := BuildFoundNote(txNote, txRes)
	txSource := stubPrivacyTxSource{
		latestBlockHeight: 11,
		searchResults: map[int][]*cmttypes.ResultTx{
			1: {txRes},
		},
	}
	nullifierChecker := &stubNullifierUsageChecker{
		used: map[string]bool{
			existingFound.Nullifier: true,
		},
	}
	observer := &stubSyncObserver{}

	result, err := SyncNotes(
		context.Background(),
		txSource,
		nullifierChecker,
		observer,
		SyncInput{
			UserAddress: "clair1scanservice",
			RootSeed:    rootSeed,
			Network:     &testScanNetwork,
			Wallet: &LocalWalletData{
				Network:    testScanNetwork.Identity,
				LastHeight: 3,
				Notes:      []SecretFoundNote{mustSecretFoundNoteFromLegacy(t, existingFound)},
			},
		},
	)

	require.NoError(t, err)
	require.NotNil(t, result)
	require.True(t, result.WalletChanged)
	require.Equal(t, int64(11), result.Wallet.LastHeight)
	require.Equal(t, ^uint64(0), result.Wallet.LastSequence)
	require.Len(t, result.Notes, 1)
	require.Equal(t, privacyamount.FromUint64(7), result.Notes[0].Note.Amount)
	require.True(t, result.Notes[0].IsSpent)
	require.Equal(t, int64(3), result.Diagnostics.LoadedLastHeight)
	require.Equal(t, 1, result.Diagnostics.LoadedNoteCount)
	require.Equal(t, int64(4), result.Diagnostics.ScannedFromHeight)
	require.Equal(t, int64(11), result.Diagnostics.ScannedToHeight)
	require.True(t, result.Diagnostics.NormalizedCache)
	require.Equal(t, 1, result.Diagnostics.NewNotesFound)
	require.Equal(t, 1, result.Diagnostics.FinalNoteCount)
	require.Equal(t, [][2]int64{{4, 11}}, observer.syncRanges)
	require.Equal(t, []noteFoundEvent{{txHash: "AABB", count: 1}}, observer.notesFound)
}

func TestSyncNotesResetsWalletWhenCachedHeightRollsBack(t *testing.T) {
	rootSeed := []byte("scan-service-rollback-seed")
	txSource := stubPrivacyTxSource{latestBlockHeight: 5}
	checker := &stubNullifierUsageChecker{}
	observer := &stubSyncObserver{}

	result, err := SyncNotes(
		context.Background(),
		txSource,
		checker,
		observer,
		SyncInput{
			UserAddress: "clair1scanrollback",
			RootSeed:    rootSeed,
			Network:     &testScanNetwork,
			Wallet: &LocalWalletData{
				Network:      testScanNetwork.Identity,
				LastHeight:   8,
				LastSequence: 3,
				Notes:        []SecretFoundNote{{Nullifier: "aa"}},
			},
		},
	)

	require.NoError(t, err)
	require.Equal(t, int64(5), result.Wallet.LastHeight)
	require.Equal(t, ^uint64(0), result.Wallet.LastSequence)
	require.Empty(t, result.Notes)
	require.True(t, result.Diagnostics.RollbackReset)
	require.Equal(t, [][2]int64{{8, 5}}, observer.rollbackResets)
}

func TestSyncNotesUsesScanEventsCursorAndBatchNullifiers(t *testing.T) {
	rootSeed := []byte("scan-service-cursor-seed")
	note, scanEvent := newScanServiceDepositScanEvent(t, rootSeed, big.NewInt(9), "uclair", 12, 10)
	foundNote := BuildFoundNoteFromScanEvent(note, scanEvent)
	txSource := &stubPrivacyScanEventSource{
		latestBlockHeight: 20,
		responses: []*privacytypes.QueryScanEventsResponse{
			{
				Events:            []*privacytypes.QueryScanEvent{scanEvent},
				NextHeight:        12,
				NextSequence:      10,
				Limit:             1,
				HasMore:           false,
				ScanFormatVersion: privacytypes.ScanFormatVersion,
				ViewTagVersion:    privacytypes.ViewTagVersion,
			},
		},
	}
	nullifierChecker := &stubBatchNullifierUsageChecker{
		batchUsed: map[string]bool{
			foundNote.Nullifier: true,
		},
	}
	observer := &stubSyncObserver{}

	result, err := SyncNotes(
		context.Background(),
		txSource,
		nullifierChecker,
		observer,
		SyncInput{
			UserAddress: "clair1scancursor",
			RootSeed:    rootSeed,
			PageLimit:   1,
			Network:     &testScanNetwork,
			Wallet: &LocalWalletData{
				Network:      testScanNetwork.Identity,
				LastHeight:   3,
				LastSequence: 7,
				Notes:        []SecretFoundNote{},
			},
		},
	)

	require.NoError(t, err)
	require.Len(t, txSource.scanRequests, 1)
	require.Equal(t, scanRequest{afterHeight: 3, afterSequence: 7, limit: 1}, txSource.scanRequests[0])
	require.Equal(t, int64(20), result.Wallet.LastHeight)
	require.Equal(t, ^uint64(0), result.Wallet.LastSequence)
	require.Len(t, result.Notes, 1)
	require.Equal(t, privacyamount.FromUint64(9), result.Notes[0].Note.Amount)
	require.True(t, result.Notes[0].IsSpent)
	require.Equal(t, 1, result.Diagnostics.NewNotesFound)
	require.Equal(t, []noteFoundEvent{{txHash: "CCDD", count: 1}}, observer.notesFound)
	require.Equal(t, [][]string{{foundNote.Nullifier}}, nullifierChecker.batchRequests)
	require.Empty(t, nullifierChecker.singleRequests)
}

func TestSyncNotesContinuesAcrossEmptyScanEventPages(t *testing.T) {
	rootSeed := []byte("scan-service-empty-page-seed")
	note, scanEvent := newScanServiceDepositScanEvent(t, rootSeed, big.NewInt(10), "uclair", 14, 4)
	txSource := &stubPrivacyScanEventSource{
		latestBlockHeight: 20,
		responses: []*privacytypes.QueryScanEventsResponse{
			{
				Events:            nil,
				NextHeight:        13,
				NextSequence:      3,
				Limit:             2,
				HasMore:           true,
				ScanFormatVersion: privacytypes.ScanFormatVersion,
				ViewTagVersion:    privacytypes.ViewTagVersion,
			},
			{
				Events:            []*privacytypes.QueryScanEvent{scanEvent},
				NextHeight:        14,
				NextSequence:      4,
				Limit:             2,
				HasMore:           false,
				ScanFormatVersion: privacytypes.ScanFormatVersion,
				ViewTagVersion:    privacytypes.ViewTagVersion,
			},
		},
	}
	nullifierChecker := &stubBatchNullifierUsageChecker{}

	result, err := SyncNotes(
		context.Background(),
		txSource,
		nullifierChecker,
		nil,
		SyncInput{
			UserAddress: "clair1scanemptypage",
			RootSeed:    rootSeed,
			PageLimit:   2,
			Network:     &testScanNetwork,
			Wallet: &LocalWalletData{
				Network:      testScanNetwork.Identity,
				LastHeight:   3,
				LastSequence: 0,
				Notes:        []SecretFoundNote{},
			},
		},
	)

	require.NoError(t, err)
	require.Equal(t, []scanRequest{
		{afterHeight: 3, afterSequence: 0, limit: 2},
		{afterHeight: 13, afterSequence: 3, limit: 2},
	}, txSource.scanRequests)
	require.Len(t, result.Notes, 1)
	require.Equal(t, note.Amount.String(), result.Notes[0].Note.Amount.String())
	require.Equal(t, int64(20), result.Wallet.LastHeight)
	require.Equal(t, ^uint64(0), result.Wallet.LastSequence)
}

func TestSyncNotesForceRescanIgnoresMismatchedViewTag(t *testing.T) {
	rootSeed := []byte("scan-service-force-rescan-view-tag-seed")
	note, scanEvent := newScanServiceTransferScanEventWithMismatchedViewTag(t, rootSeed, big.NewInt(12), "uclair", 15, 6)
	txSource := &stubPrivacyScanEventSource{
		latestBlockHeight: 20,
		responses: []*privacytypes.QueryScanEventsResponse{
			{
				Events:            []*privacytypes.QueryScanEvent{scanEvent},
				NextHeight:        15,
				NextSequence:      6,
				Limit:             1,
				HasMore:           false,
				ScanFormatVersion: privacytypes.ScanFormatVersion,
				ViewTagVersion:    privacytypes.ViewTagVersion,
			},
		},
	}
	nullifierChecker := &stubBatchNullifierUsageChecker{}

	result, err := SyncNotes(
		context.Background(),
		txSource,
		nullifierChecker,
		nil,
		SyncInput{
			UserAddress: "clair1scanforceviewtag",
			RootSeed:    rootSeed,
			ForceRescan: true,
			PageLimit:   1,
			Network:     &testScanNetwork,
			Wallet: &LocalWalletData{
				Network:      testScanNetwork.Identity,
				LastHeight:   20,
				LastSequence: ^uint64(0),
				Notes:        []SecretFoundNote{},
			},
		},
	)

	require.NoError(t, err)
	require.Len(t, result.Notes, 1)
	require.Equal(t, note.Amount.String(), result.Notes[0].Note.Amount.String())
	require.True(t, result.Diagnostics.ForcedRescan)
	require.Equal(t, int64(20), result.Wallet.LastHeight)
	require.Equal(t, ^uint64(0), result.Wallet.LastSequence)
}

func TestProcessTxIgnoresMissingAndFailedResults(t *testing.T) {
	rootSeed := []byte("scan-tx-result-status")
	_, result := newScanServiceDepositTx(t, rootSeed, big.NewInt(15), "uclair", 18)
	require.Len(t, ProcessTx(result, rootSeed, nil, nil), 1)
	result.TxResult.Code = 7
	require.Empty(t, ProcessTx(result, rootSeed, nil, nil))
	require.Empty(t, ProcessTx(nil, rootSeed, nil, nil))
}

func TestSyncNotesFallsBackToTxSearchWhenScanEventsUnavailable(t *testing.T) {
	rootSeed := []byte("scan-service-unavailable-seed")
	txNote, txRes := newScanServiceDepositTx(t, rootSeed, big.NewInt(15), "uclair", 18)
	foundNote := BuildFoundNote(txNote, txRes)
	txSource := &stubPrivacyScanEventSource{
		latestBlockHeight: 18,
		scanErr:           status.Error(codes.Unimplemented, "method ScanEvents not implemented"),
		searchResults: map[int][]*cmttypes.ResultTx{
			1: {txRes},
		},
	}
	nullifierChecker := &stubBatchNullifierUsageChecker{
		batchUsed: map[string]bool{
			foundNote.Nullifier: false,
		},
	}

	result, err := SyncNotes(
		context.Background(),
		txSource,
		nullifierChecker,
		nil,
		SyncInput{
			UserAddress: "clair1scanfallback",
			RootSeed:    rootSeed,
			Network:     &testScanNetwork,
			Wallet: &LocalWalletData{
				Network:      testScanNetwork.Identity,
				LastHeight:   3,
				LastSequence: 5,
				Notes:        []SecretFoundNote{},
			},
		},
	)

	require.NoError(t, err)
	require.Len(t, txSource.scanRequests, 1)
	require.Equal(t, []int{1}, txSource.searchPages)
	require.Equal(t, int64(18), result.Wallet.LastHeight)
	require.Equal(t, ^uint64(0), result.Wallet.LastSequence)
	require.Len(t, result.Notes, 1)
	require.Equal(t, privacyamount.FromUint64(15), result.Notes[0].Note.Amount)
	require.False(t, result.Notes[0].IsSpent)
}

func TestSyncNotesFallsBackToTxSearchWhenScanEventVersionUnsupported(t *testing.T) {
	rootSeed := []byte("scan-service-version-fallback-seed")
	txNote, txRes := newScanServiceDepositTx(t, rootSeed, big.NewInt(16), "uclair", 19)
	foundNote := BuildFoundNote(txNote, txRes)
	txSource := &stubPrivacyScanEventSource{
		latestBlockHeight: 19,
		responses: []*privacytypes.QueryScanEventsResponse{
			{
				ScanFormatVersion: privacytypes.ScanFormatVersion + 1,
				ViewTagVersion:    privacytypes.ViewTagVersion,
			},
		},
		searchResults: map[int][]*cmttypes.ResultTx{
			1: {txRes},
		},
	}
	nullifierChecker := &stubBatchNullifierUsageChecker{
		batchUsed: map[string]bool{
			foundNote.Nullifier: false,
		},
	}

	result, err := SyncNotes(
		context.Background(),
		txSource,
		nullifierChecker,
		nil,
		SyncInput{
			UserAddress: "clair1scanversionfallback",
			RootSeed:    rootSeed,
			Network:     &testScanNetwork,
			Wallet: &LocalWalletData{
				Network:      testScanNetwork.Identity,
				LastHeight:   3,
				LastSequence: 5,
				Notes:        []SecretFoundNote{},
			},
		},
	)

	require.NoError(t, err)
	require.Len(t, txSource.scanRequests, 1)
	require.Equal(t, []int{1}, txSource.searchPages)
	require.Equal(t, int64(19), result.Wallet.LastHeight)
	require.Equal(t, ^uint64(0), result.Wallet.LastSequence)
	require.Len(t, result.Notes, 1)
	require.Equal(t, txNote.Amount.String(), result.Notes[0].Note.Amount.String())
}

func TestSyncNotesFallsBackWhenBatchNullifierResponseIsIncomplete(t *testing.T) {
	rootSeed := []byte("scan-service-incomplete-batch-seed")
	note, scanEvent := newScanServiceDepositScanEvent(t, rootSeed, big.NewInt(13), "uclair", 12, 10)
	foundNote := BuildFoundNoteFromScanEvent(note, scanEvent)
	txSource := &stubPrivacyScanEventSource{
		latestBlockHeight: 12,
		responses: []*privacytypes.QueryScanEventsResponse{
			{
				Events:            []*privacytypes.QueryScanEvent{scanEvent},
				NextHeight:        12,
				NextSequence:      10,
				HasMore:           false,
				ScanFormatVersion: privacytypes.ScanFormatVersion,
				ViewTagVersion:    privacytypes.ViewTagVersion,
			},
		},
	}
	nullifierChecker := &stubBatchNullifierUsageChecker{
		stubNullifierUsageChecker: stubNullifierUsageChecker{
			used: map[string]bool{
				foundNote.Nullifier: true,
			},
		},
		batchUsed: map[string]bool{},
	}

	result, err := SyncNotes(
		context.Background(),
		txSource,
		nullifierChecker,
		nil,
		SyncInput{
			UserAddress: "clair1scanbatchfallback",
			RootSeed:    rootSeed,
			Wallet:      &LocalWalletData{},
		},
	)

	require.NoError(t, err)
	require.Len(t, result.Notes, 1)
	require.True(t, result.Notes[0].IsSpent)
	require.Equal(t, [][]string{{foundNote.Nullifier}}, nullifierChecker.batchRequests)
	require.Equal(t, []string{foundNote.Nullifier}, nullifierChecker.singleRequests)
}

func TestSyncNotesUnconfirmedSpendStatusPreservesWallet(t *testing.T) {
	rpcErr := errors.New("nullifier state unavailable")
	for _, tc := range []struct {
		name     string
		batchErr error
	}{
		{name: "partial batch"},
		{name: "failed batch", batchErr: rpcErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wallet := LocalWalletData{Network: testScanNetwork.Identity, LastHeight: 12, Notes: []SecretFoundNote{
				{Nullifier: "aa"}, {Nullifier: "bb", IsSpent: true},
			}}
			checker := &stubBatchNullifierUsageChecker{
				stubNullifierUsageChecker: stubNullifierUsageChecker{failures: map[string]error{"bb": rpcErr}},
				batchUsed:                 map[string]bool{"aa": true}, batchErr: tc.batchErr,
			}
			input := SyncInput{UserAddress: "clair1test", RootSeed: []byte("wallet-test-seed"), Network: &testScanNetwork, Wallet: &wallet}
			result, err := SyncNotes(context.Background(), stubPrivacyTxSource{latestBlockHeight: 12}, checker, nil, input)
			require.ErrorIs(t, err, rpcErr)
			require.Nil(t, result)
			require.Equal(t, []string{"aa", "bb"}, checker.singleRequests)
			require.False(t, wallet.Notes[0].IsSpent)
			require.True(t, wallet.Notes[1].IsSpent)
		})
	}
}

func TestSyncNotesPersistsConfirmedSpendStatusWithoutNewBlocks(t *testing.T) {
	wallet := &LocalWalletData{Network: testScanNetwork.Identity, LastHeight: 12, Notes: []SecretFoundNote{{Nullifier: "aa"}}}
	input := SyncInput{UserAddress: "clair1test", RootSeed: []byte("wallet-test-seed"), Network: &testScanNetwork, Wallet: wallet}
	result, err := SyncNotes(context.Background(), stubPrivacyTxSource{latestBlockHeight: 12},
		&stubNullifierUsageChecker{used: map[string]bool{"aa": true}}, nil, input)
	require.NoError(t, err)
	require.True(t, result.WalletChanged)
	require.True(t, result.Notes[0].IsSpent)
	require.True(t, wallet.Notes[0].IsSpent)

	stale := &stubNullifierUsageChecker{}
	result, err = SyncNotes(context.Background(), stubPrivacyTxSource{latestBlockHeight: 12}, stale, nil, input)
	require.NoError(t, err)
	require.Equal(t, []string{"aa"}, stale.singleRequests)
	require.False(t, result.WalletChanged)
	require.True(t, result.Notes[0].IsSpent)
	require.True(t, wallet.Notes[0].IsSpent)
}

func TestSyncNotesRejectsUnidentifiedCacheWithoutChangingIt(t *testing.T) {
	for _, wallet := range []LocalWalletData{
		{LastHeight: 12}, {LastSequence: 1}, {LastOutputIndex: 1},
		{Notes: []SecretFoundNote{{Nullifier: "aa"}}}, {Network: testScanNetwork.Identity},
	} {
		before := wallet
		checker := &stubNullifierUsageChecker{}
		input := SyncInput{UserAddress: "clair1test", RootSeed: []byte("wallet-test-seed"), Wallet: &wallet}
		result, err := SyncNotes(context.Background(), stubPrivacyTxSource{latestBlockHeight: 12}, checker, nil, input)
		require.ErrorContains(t, err, "verified network is required")
		require.Nil(t, result)
		require.Empty(t, checker.singleRequests)
		require.Equal(t, before, wallet)
	}
}

func TestNetworkWalletPromotionPreservesLegacyAndRecoversMatchingSeed(t *testing.T) {
	ctx := context.Background()
	rootSeed := []byte("wallet-promotion-root-seed")
	home := t.TempDir()
	address := "clair1test"
	note, tx := newScanServiceDepositTx(t, rootSeed, big.NewInt(7), "uclair", 12)
	onChain := mustSecretFoundNoteFromLegacy(t, BuildFoundNote(note, tx))
	otherNote, otherTx := newScanServiceDepositTx(t, rootSeed, big.NewInt(8), "uclair", 12)
	other := mustSecretFoundNoteFromLegacy(t, BuildFoundNote(otherNote, otherTx))
	seed := onChain
	seed.Height, seed.TxHash, seed.Nullifier = 0, "LOCALNET-SEED-000001", "legacy-metadata"
	commitment, err := seed.Note.CommitmentV1()
	require.NoError(t, err)
	network := testScanNetwork
	network.GenesisCommitments = map[[32]byte]struct{}{commitment.Bytes(): {}}
	oldPath := WalletFilePath(home, address)
	require.NoError(t, SaveLocalWalletFile(oldPath, &LocalWalletData{
		LastHeight: 12, LastSequence: 17, Notes: []SecretFoundNote{seed, other},
	}))
	original, err := os.ReadFile(oldPath)
	require.NoError(t, err)
	loaded, err := LoadNetworkWalletFile(home, address, network.Identity)
	require.NoError(t, err)
	require.NotEqual(t, oldPath, loaded.Path)
	checker := &stubNullifierUsageChecker{used: map[string]bool{onChain.Nullifier: true}}
	input := SyncInput{UserAddress: address, RootSeed: rootSeed, Wallet: loaded.Wallet, Network: &network}
	failed := &typedPrivacyScanSource{latest: 12, errors: []error{errors.New("scan unavailable")}}
	_, err = SyncNotes(ctx, failed, checker, nil, input)
	require.ErrorContains(t, err, "scan unavailable")
	require.NoFileExists(t, loaded.Path)
	require.Equal(t, int64(12), loaded.Wallet.LastHeight)

	result, err := SyncNotes(ctx, stubPrivacyTxSource{latestBlockHeight: 12}, checker, nil, input)
	require.NoError(t, err)
	require.Equal(t, int64(1), result.Diagnostics.ScannedFromHeight)
	require.Len(t, result.Notes, 1)
	require.Equal(t, seed.Note, result.Notes[0].Note)
	require.True(t, result.Notes[0].IsSpent)
	require.Equal(t, []string{onChain.Nullifier}, checker.singleRequests)
	require.NoError(t, SaveLocalWalletFile(loaded.Path, result.Wallet))
	legacy, err := os.ReadFile(oldPath)
	require.NoError(t, err)
	require.Equal(t, original, legacy)

	checker.used = nil
	for _, force := range []bool{true, false} {
		restored, err := LoadNetworkWalletFile(home, address, network.Identity)
		require.NoError(t, err)
		require.Equal(t, network.Identity, restored.Wallet.Network)
		input.Wallet, input.ForceRescan = restored.Wallet, force
		checker.singleRequests = nil
		result, err := SyncNotes(ctx, stubPrivacyTxSource{latestBlockHeight: 11}, checker, nil, input)
		require.NoError(t, err)
		require.Equal(t, force, result.Diagnostics.ForcedRescan)
		require.Equal(t, !force, result.Diagnostics.RollbackReset)
		require.Len(t, result.Notes, 1)
		require.Equal(t, seed.Note, result.Notes[0].Note)
		require.True(t, result.Notes[0].IsSpent)
		require.Equal(t, []string{onChain.Nullifier}, checker.singleRequests)
	}

	for _, identity := range []NetworkIdentity{
		{ChainID: network.Identity.ChainID, GenesisHash: strings.Repeat("b", 64)},
		{ChainID: "different-chain", GenesisHash: network.Identity.GenesisHash},
	} {
		require.NotEqual(t, loaded.Path, NetworkWalletFilePath(home, address, identity))
		restored, err := LoadNetworkWalletFile(home, address, network.Identity)
		require.NoError(t, err)
		input.Wallet, input.ForceRescan = restored.Wallet, false
		input.Network = &WalletNetwork{Identity: identity, GenesisCommitments: map[[32]byte]struct{}{}}
		checker.singleRequests = nil
		result, err := SyncNotes(ctx, stubPrivacyTxSource{latestBlockHeight: 12}, checker, nil, input)
		require.NoError(t, err)
		require.Equal(t, int64(1), result.Diagnostics.ScannedFromHeight)
		require.Empty(t, result.Notes)
		require.Empty(t, checker.singleRequests)
		require.Equal(t, network.Identity, restored.Wallet.Network)
		require.Len(t, restored.Wallet.Notes, 1)
	}

	// An exported genesis can contain the same commitment with different spend state.
	targetNetwork := network
	targetNetwork.Identity.GenesisHash = strings.Repeat("b", 64)
	restored, err := LoadNetworkWalletFile(home, address, network.Identity)
	require.NoError(t, err)
	input.Wallet, input.Network = restored.Wallet, &targetNetwork
	checker.singleRequests = nil
	result, err = SyncNotes(ctx, stubPrivacyTxSource{latestBlockHeight: 12}, checker, nil, input)
	require.NoError(t, err)
	require.Equal(t, int64(1), result.Diagnostics.ScannedFromHeight)
	require.Len(t, result.Notes, 1)
	require.False(t, result.Notes[0].IsSpent)
	require.True(t, restored.Wallet.Notes[0].IsSpent)
	require.Equal(t, []string{onChain.Nullifier}, checker.singleRequests)

	require.NoError(t, os.WriteFile(loaded.Path, []byte("{invalid"), 0o600))
	corrupt, err := LoadNetworkWalletFile(home, address, network.Identity)
	require.NoError(t, err)
	require.FileExists(t, corrupt.CorruptBackupPath)
	input.Wallet, input.Network = corrupt.Wallet, &network
	result, err = SyncNotes(ctx, stubPrivacyTxSource{latestBlockHeight: 12}, checker, nil, input)
	require.NoError(t, err)
	require.Len(t, result.Notes, 1)
	require.Equal(t, seed.Note, result.Notes[0].Note)

}

func TestSyncNotesRequiresUserAddress(t *testing.T) {
	_, err := SyncNotes(
		context.Background(),
		stubPrivacyTxSource{},
		&stubNullifierUsageChecker{},
		nil,
		SyncInput{RootSeed: []byte("seed")},
	)

	require.ErrorContains(t, err, "a transparent --from account is required to scan shielded notes")
}

type stubPrivacyTxSource struct {
	latestBlockHeight int64
	searchResults     map[int][]*cmttypes.ResultTx
}

func (s stubPrivacyTxSource) LatestBlockHeight(context.Context) (int64, error) {
	return s.latestBlockHeight, nil
}

func (s stubPrivacyTxSource) SearchPrivacyTxs(_ context.Context, _ int64, page, _ int) ([]*cmttypes.ResultTx, error) {
	if s.searchResults == nil {
		return nil, nil
	}

	return s.searchResults[page], nil
}

type scanRequest struct {
	afterHeight   int64
	afterSequence uint64
	limit         int
}

type stubPrivacyScanEventSource struct {
	latestBlockHeight int64
	responses         []*privacytypes.QueryScanEventsResponse
	scanErr           error
	scanRequests      []scanRequest
	searchResults     map[int][]*cmttypes.ResultTx
	searchPages       []int
}

func (s *stubPrivacyScanEventSource) LatestBlockHeight(context.Context) (int64, error) {
	return s.latestBlockHeight, nil
}

func (s *stubPrivacyScanEventSource) SearchPrivacyTxs(_ context.Context, _ int64, page, _ int) ([]*cmttypes.ResultTx, error) {
	s.searchPages = append(s.searchPages, page)
	if s.searchResults == nil {
		return nil, nil
	}
	return s.searchResults[page], nil
}

func (s *stubPrivacyScanEventSource) ScanPrivacyEvents(_ context.Context, afterHeight int64, afterSequence uint64, limit int) (*privacytypes.QueryScanEventsResponse, error) {
	s.scanRequests = append(s.scanRequests, scanRequest{afterHeight: afterHeight, afterSequence: afterSequence, limit: limit})
	if s.scanErr != nil {
		return nil, s.scanErr
	}
	if len(s.responses) == 0 {
		return &privacytypes.QueryScanEventsResponse{}, nil
	}
	response := s.responses[0]
	s.responses = s.responses[1:]
	return response, nil
}

type stubNullifierUsageChecker struct {
	used           map[string]bool
	failures       map[string]error
	singleRequests []string
}

func (s *stubNullifierUsageChecker) CheckNullifierUsed(_ context.Context, nullifierHex string) (bool, error) {
	s.singleRequests = append(s.singleRequests, nullifierHex)
	return s.used[nullifierHex], s.failures[nullifierHex]
}

type stubBatchNullifierUsageChecker struct {
	stubNullifierUsageChecker
	batchUsed     map[string]bool
	batchErr      error
	batchRequests [][]string
}

func (s *stubBatchNullifierUsageChecker) CheckNullifiersUsed(_ context.Context, nullifierHexes []string) (map[string]bool, error) {
	s.batchRequests = append(s.batchRequests, append([]string(nil), nullifierHexes...))
	return s.batchUsed, s.batchErr
}

type noteFoundEvent struct {
	txHash string
	count  int
}

type stubSyncObserver struct {
	syncRanges      [][2]int64
	rollbackResets  [][2]int64
	notesFound      []noteFoundEvent
	forcedRescanHit bool
}

func (s *stubSyncObserver) OnForcedRescan() {
	s.forcedRescanHit = true
}

func (s *stubSyncObserver) OnRollbackReset(cachedHeight, currentHeight int64) {
	s.rollbackResets = append(s.rollbackResets, [2]int64{cachedHeight, currentHeight})
}

func (s *stubSyncObserver) OnSyncRange(fromHeight, toHeight int64) {
	s.syncRanges = append(s.syncRanges, [2]int64{fromHeight, toHeight})
}

func (s *stubSyncObserver) OnNotesFound(txHash string, count int) {
	s.notesFound = append(s.notesFound, noteFoundEvent{txHash: txHash, count: count})
}

func newScanServiceDepositTx(t *testing.T, rootSeed []byte, amount *big.Int, denom string, height int64) (*privacytypes.Note, *cmttypes.ResultTx) {
	t.Helper()

	_, spendPubKey, _, _ := privacyidentity.DeriveSpendKeys(rootSeed)
	_, viewPubKey, _, _ := privacyidentity.DeriveViewKeys(rootSeed)

	note, err := privacytypes.NewNote(
		pointBigInt(&spendPubKey.X),
		pointBigInt(&spendPubKey.Y),
		pointBigInt(&viewPubKey.X),
		pointBigInt(&viewPubKey.Y),
		amount,
		denom,
		"scan-service",
	)
	require.NoError(t, err)

	cipherBytes, err := privacycrypto.Encrypt(mustNoteBytes(t, note), rootSeed)
	require.NoError(t, err)
	cipherBytes = wrapDepositNoteCipherText(t, cipherBytes)
	commitmentHex, err := privacyfield.CanonicalHexFromBigInt(note.ComputeCommitment())
	require.NoError(t, err)

	return note, &cmttypes.ResultTx{
		Hash:   []byte{0xAA, 0xBB},
		Height: height,
		TxResult: abci.ExecTxResult{
			Events: []abci.Event{
				{
					Type: "deposit",
					Attributes: []abci.EventAttribute{
						{
							Key:   privacytypes.AttributeKeyCommitment,
							Value: commitmentHex,
						},
						{
							Key:   "encrypted_note",
							Value: hex.EncodeToString(cipherBytes),
						},
					},
				},
			},
		},
	}
}

func newScanServiceDepositScanEvent(t *testing.T, rootSeed []byte, amount *big.Int, denom string, height int64, sequence uint64) (*privacytypes.Note, *privacytypes.QueryScanEvent) {
	t.Helper()

	_, spendPubKey, _, _ := privacyidentity.DeriveSpendKeys(rootSeed)
	_, viewPubKey, _, _ := privacyidentity.DeriveViewKeys(rootSeed)

	note, err := privacytypes.NewNote(
		pointBigInt(&spendPubKey.X),
		pointBigInt(&spendPubKey.Y),
		pointBigInt(&viewPubKey.X),
		pointBigInt(&viewPubKey.Y),
		amount,
		denom,
		"scan-service",
	)
	require.NoError(t, err)

	cipherBytes, err := privacycrypto.Encrypt(mustNoteBytes(t, note), rootSeed)
	require.NoError(t, err)
	cipherBytes = wrapDepositNoteCipherText(t, cipherBytes)
	commitmentHex, err := privacyfield.CanonicalHexFromBigInt(note.ComputeCommitment())
	require.NoError(t, err)

	return note, &privacytypes.QueryScanEvent{
		Sequence:  sequence,
		Height:    height,
		TxHashHex: "CCDD",
		EventType: privacytypes.EventTypeDeposit,
		Outputs: []*privacytypes.QueryScanOutput{
			{
				OutputIndex:      0,
				CommitmentHex:    commitmentHex,
				EncryptedNoteHex: hex.EncodeToString(cipherBytes),
			},
		},
	}
}

func newScanServiceTransferScanEventWithMismatchedViewTag(t *testing.T, rootSeed []byte, amount *big.Int, denom string, height int64, sequence uint64) (*privacytypes.Note, *privacytypes.QueryScanEvent) {
	t.Helper()

	_, spendPubKey, _, _ := privacyidentity.DeriveSpendKeys(rootSeed)
	_, viewPubKey, _, _ := privacyidentity.DeriveViewKeys(rootSeed)

	note, err := privacytypes.NewNote(
		pointBigInt(&spendPubKey.X),
		pointBigInt(&spendPubKey.Y),
		pointBigInt(&viewPubKey.X),
		pointBigInt(&viewPubKey.Y),
		amount,
		denom,
		"scan-service-transfer",
	)
	require.NoError(t, err)

	commitmentBytes, err := privacyfield.CanonicalBytesFromBigInt(note.ComputeCommitment())
	require.NoError(t, err)
	cipherText, viewTag, err := privacycrypto.AsymEncryptWithViewTag(mustNoteBytes(t, note), *viewPubKey, commitmentBytes, 0)
	require.NoError(t, err)
	cipherText = wrapTransferNoteCipherText(t, cipherText)
	viewTag[0] ^= 0xff

	return note, &privacytypes.QueryScanEvent{
		Sequence:  sequence,
		Height:    height,
		TxHashHex: "DDEE",
		EventType: privacytypes.EventTypeShieldedTransfer,
		Outputs: []*privacytypes.QueryScanOutput{
			{
				OutputIndex:    0,
				CommitmentHex:  hex.EncodeToString(commitmentBytes),
				CipherTextHex:  hex.EncodeToString(cipherText),
				ViewTagHex:     hex.EncodeToString(viewTag),
				LeafIndexFound: true,
			},
		},
	}
}
