package keeper

import (
	"bytes"
	"fmt"
	"math/big"
	"strings"
	"testing"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/auditfield"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
)

func indexTestDepositV2(t *testing.T, k *Keeper, ctx sdk.Context, commitment []byte, marker byte) {
	t.Helper()
	require.NoError(t, k.AppendCommitment(ctx, commitment))
	require.NoError(t, k.indexPrivacyEvent(ctx, privacytypes.EventTypeDeposit, indexedTxHashHex(marker), []sdk.Attribute{
		sdk.NewAttribute(privacytypes.AttributeKeyCommitment, fmt.Sprintf("%x", commitment)),
		sdk.NewAttribute(privacytypes.AttributeKeyEncryptedNote, fmt.Sprintf("%x", testKeeperEnvelope(t, privacytypes.EnvelopeDepositNoteV1))),
	}))
}

func indexTestTransferV2(t *testing.T, k *Keeper, ctx sdk.Context, first, second []byte, marker byte) {
	t.Helper()
	require.NoError(t, k.AppendCommitment(ctx, first))
	require.NoError(t, k.AppendCommitment(ctx, second))
	require.NoError(t, k.indexPrivacyEvent(ctx, privacytypes.EventTypeShieldedTransfer, indexedTxHashHex(marker), []sdk.Attribute{
		sdk.NewAttribute(privacytypes.AttributeKeyNullifier1, fmt.Sprintf("%x", fixedFieldBytes(241))),
		sdk.NewAttribute(privacytypes.AttributeKeyNullifier2, fmt.Sprintf("%x", fixedFieldBytes(242))),
		sdk.NewAttribute(privacytypes.AttributeKeyCommitment1, fmt.Sprintf("%x", first)),
		sdk.NewAttribute(privacytypes.AttributeKeyCommitment2, fmt.Sprintf("%x", second)),
		sdk.NewAttribute(privacytypes.AttributeKeyCipherText1, fmt.Sprintf("%x", testKeeperEnvelope(t, privacytypes.EnvelopeTransferNoteV1))),
		sdk.NewAttribute(privacytypes.AttributeKeyCipherText2, fmt.Sprintf("%x", testKeeperEnvelope(t, privacytypes.EnvelopeTransferNoteV1))),
		sdk.NewAttribute(privacytypes.AttributeKeyViewTag1, "0102"),
		sdk.NewAttribute(privacytypes.AttributeKeyViewTag2, "0304"),
		sdk.NewAttribute(privacytypes.AttributeKeyUserPrivacyPolicy, "0"),
		sdk.NewAttribute(privacytypes.AttributeKeyUserDisclosureMode, privacytypes.UserDisclosureMode_USER_DISCLOSURE_MODE_NONE.String()),
		sdk.NewAttribute(privacytypes.AttributeKeyAuditDisclosureDigest, fmt.Sprintf("%x", fixedFieldBytes(243))),
		sdk.NewAttribute(privacytypes.AttributeKeyAuditDisclosureTargetPubKey, fmt.Sprintf("%x", testKeeperDisclosurePubKey())),
		sdk.NewAttribute(privacytypes.AttributeKeyAuditDisclosurePayload, fmt.Sprintf("%x", testKeeperEnvelope(t, privacytypes.EnvelopeAuditDisclosureV1))),
	}))
}

func TestPrivacyScanV2CursorResumesInsideMultiOutputEvent(t *testing.T) {
	k, ctx, _ := setupMsgServerKeeper()
	ctx = ctx.WithBlockHeight(40)
	indexTestDepositV2(t, k, ctx, fixedFieldBytes(231), 0xaa)
	ctx = ctx.WithBlockHeight(41)
	indexTestTransferV2(t, k, ctx, fixedFieldBytes(232), fixedFieldBytes(233), 0xbb)

	first, err := k.PrivacyScan(sdk.WrapSDKContext(ctx), &privacytypes.QueryPrivacyScanRequest{OutputLimit: 1, EventLimit: 1})
	require.NoError(t, err)
	require.Len(t, first.Outputs, 1)
	require.True(t, first.HasMore)
	require.Equal(t, &privacytypes.PrivacyScanCursorV1{Height: 40, GlobalSequence: 1, OutputIndex: 0}, first.NextCursor)
	require.Equal(t, privacytypes.PrivacyScanSchemaVersionV2, first.ScanSchemaVersion)

	second, err := k.PrivacyScan(sdk.WrapSDKContext(ctx), &privacytypes.QueryPrivacyScanRequest{
		After:       first.NextCursor,
		OutputLimit: 1,
		EventLimit:  1,
	})
	require.NoError(t, err)
	require.Len(t, second.Outputs, 1)
	require.Len(t, second.Summaries, 1)
	require.Equal(t, uint32(2), second.Summaries[0].OutputCount)
	require.Equal(t, uint32(0), second.Outputs[0].OutputIndex)
	// A page can transport a prefix, but output_count + has_more makes it
	// impossible for a consumer to report the batch as a complete item yet.
	require.Less(t, len(second.Outputs), int(second.Summaries[0].OutputCount))
	require.True(t, second.HasMore)
	require.Equal(t, &privacytypes.PrivacyScanCursorV1{Height: 41, GlobalSequence: 2, OutputIndex: 0}, second.NextCursor)

	third, err := k.PrivacyScan(sdk.WrapSDKContext(ctx), &privacytypes.QueryPrivacyScanRequest{
		After:       second.NextCursor,
		OutputLimit: 1,
		EventLimit:  1,
	})
	require.NoError(t, err)
	require.Len(t, third.Outputs, 1)
	require.Equal(t, uint32(1), third.Outputs[0].OutputIndex)
	require.False(t, third.HasMore)
	require.Equal(t, &privacytypes.PrivacyScanCursorV1{Height: 41, GlobalSequence: 2, OutputIndex: 1}, third.NextCursor)
}

func TestPrivacyScanV2ReturnsZeroOutputWithdrawSummary(t *testing.T) {
	k, ctx, _ := setupMsgServerKeeper()
	ctx = ctx.WithBlockHeight(45)
	require.NoError(t, k.indexPrivacyEvent(ctx, privacytypes.EventTypeWithdraw, indexedTxHashHex(0xbc), []sdk.Attribute{
		sdk.NewAttribute(privacytypes.AttributeKeyNullifier, fmt.Sprintf("%x", fixedFieldBytes(245))),
	}))

	page, err := k.PrivacyScan(sdk.WrapSDKContext(ctx), &privacytypes.QueryPrivacyScanRequest{})
	require.NoError(t, err)
	require.Len(t, page.Summaries, 1)
	require.Empty(t, page.Outputs)
	require.Equal(t, privacytypes.EventTypeWithdraw, page.Summaries[0].EventType)
	require.Zero(t, page.Summaries[0].OutputCount)
	require.Equal(t, &privacytypes.PrivacyScanCursorV1{Height: 45, GlobalSequence: 1, OutputIndex: 0}, page.NextCursor)

	next, err := k.PrivacyScan(sdk.WrapSDKContext(ctx), &privacytypes.QueryPrivacyScanRequest{After: page.NextCursor})
	require.NoError(t, err)
	require.Empty(t, next.Summaries)
	require.Empty(t, next.Outputs)
}

func TestPrivacyScanV2DoesNotAdvanceOutputPagePastFilteredTail(t *testing.T) {
	k, ctx, _ := setupMsgServerKeeper()
	ctx = ctx.WithBlockHeight(46)
	indexTestDepositV2(t, k, ctx, fixedFieldBytes(246), 0xbd)
	require.NoError(t, k.indexPrivacyEvent(ctx, privacytypes.EventTypeWithdraw, indexedTxHashHex(0xbe), []sdk.Attribute{
		sdk.NewAttribute(privacytypes.AttributeKeyNullifier, fmt.Sprintf("%x", fixedFieldBytes(247))),
	}))

	filter := []string{privacytypes.EventTypeDeposit}
	first, err := k.PrivacyScan(sdk.WrapSDKContext(ctx), &privacytypes.QueryPrivacyScanRequest{EventTypes: filter})
	require.NoError(t, err)
	require.Len(t, first.Outputs, 1)
	require.True(t, first.HasMore)
	require.Equal(t, &privacytypes.PrivacyScanCursorV1{Height: 46, GlobalSequence: 1, OutputIndex: 0}, first.NextCursor)

	second, err := k.PrivacyScan(sdk.WrapSDKContext(ctx), &privacytypes.QueryPrivacyScanRequest{After: first.NextCursor, EventTypes: filter})
	require.NoError(t, err)
	require.Empty(t, second.Summaries)
	require.Empty(t, second.Outputs)
	require.False(t, second.HasMore)
	require.Equal(t, &privacytypes.PrivacyScanCursorV1{Height: 46, GlobalSequence: 2, OutputIndex: 0}, second.NextCursor)
}

func TestPrivacyScanV2ByteLimitAfterWithdraw(t *testing.T) {
	k, ctx, _ := setupMsgServerKeeper()
	ctx = ctx.WithBlockHeight(47)
	require.NoError(t, k.indexPrivacyEvent(ctx, privacytypes.EventTypeWithdraw, indexedTxHashHex(0xbe), []sdk.Attribute{
		sdk.NewAttribute(privacytypes.AttributeKeyNullifier, fmt.Sprintf("%x", fixedFieldBytes(247))),
	}))
	indexTestDepositV2(t, k, ctx, fixedFieldBytes(248), 0xbf)

	full, err := k.GetPrivacyScanPageV2(ctx, nil, 0, 0, 0, nil)
	require.NoError(t, err)
	require.Len(t, full.Summaries, 2)
	require.Len(t, full.Outputs, 1)
	withdrawCursor := &privacytypes.PrivacyScanCursorV1{Height: 47, GlobalSequence: 1}
	depositBytes := uint64(full.Summaries[1].Size() + full.Outputs[0].Size())

	first, err := k.GetPrivacyScanPageV2(ctx, nil, 0, 0, depositBytes, nil)
	require.NoError(t, err)
	require.Equal(t, full.Summaries, first.Summaries)
	require.Empty(t, first.Outputs)
	require.Equal(t, uint64(full.Summaries[0].Size()+full.Summaries[1].Size()), first.EncodedBytes)
	require.Equal(t, withdrawCursor, first.NextCursor)
	require.True(t, first.HasMore)

	next, err := k.GetPrivacyScanPageV2(ctx, first.NextCursor, 0, 0, depositBytes, nil)
	require.NoError(t, err)
	require.Equal(t, full.Summaries[1:], next.Summaries)
	require.Equal(t, full.Outputs, next.Outputs)
	require.Equal(t, depositBytes, next.EncodedBytes)
	require.Equal(t, scanOutputCursor(full.Outputs[0]), next.NextCursor)
	require.False(t, next.HasMore)

	// Filtering the withdrawal advances the cursor without consuming response bytes.
	filter := []string{privacytypes.EventTypeDeposit}
	for _, limit := range []uint64{1, depositBytes - 1} {
		page, err := k.GetPrivacyScanPageV2(ctx, nil, 0, 0, limit, filter)
		require.NoError(t, err)
		require.Equal(t, withdrawCursor, page.NextCursor)
		require.True(t, page.HasMore)
		require.Empty(t, page.Outputs)
		if limit == 1 {
			require.Empty(t, page.Summaries)
			require.Zero(t, page.EncodedBytes)
		} else {
			require.Equal(t, full.Summaries[1:], page.Summaries)
			require.Equal(t, uint64(full.Summaries[1].Size()), page.EncodedBytes)
		}
		_, err = k.GetPrivacyScanPageV2(ctx, page.NextCursor, 0, 0, limit, filter)
		require.ErrorIs(t, err, errPrivacyScanRecordExceedsBudget)
	}
}

func TestPrivacyScanV2EnforcesRecordEventAndByteBounds(t *testing.T) {
	k, ctx, _ := setupMsgServerKeeper()
	ctx = ctx.WithBlockHeight(50)
	indexTestDepositV2(t, k, ctx, fixedFieldBytes(251), 0xcc)

	_, err := k.PrivacyScan(sdk.WrapSDKContext(ctx), &privacytypes.QueryPrivacyScanRequest{MaxEncodedBytes: 1})
	require.Equal(t, codes.ResourceExhausted, status.Code(err))
	_, err = k.PrivacyScan(sdk.WrapSDKContext(ctx), &privacytypes.QueryPrivacyScanRequest{OutputLimit: MaxPrivacyScanOutputLimit + 1})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = k.PrivacyScan(sdk.WrapSDKContext(ctx), &privacytypes.QueryPrivacyScanRequest{EventLimit: MaxPrivacyScanEventLimit + 1})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	_, err = k.PrivacyScan(sdk.WrapSDKContext(ctx), &privacytypes.QueryPrivacyScanRequest{MaxEncodedBytes: MaxPrivacyScanByteLimit + 1})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestPrivacyScanV2CorruptTypedRecordFailsClosed(t *testing.T) {
	k, ctx, _ := setupMsgServerKeeper()
	ctx = ctx.WithBlockHeight(60)
	indexTestDepositV2(t, k, ctx, fixedFieldBytes(261), 0xdd)
	require.NoError(t, k.storeService.OpenKVStore(ctx).Set(privacytypes.GetPrivacyScanOutputKey(60, 1, 0), []byte{0xff, 0xff}))

	response, err := k.PrivacyScan(sdk.WrapSDKContext(ctx), &privacytypes.QueryPrivacyScanRequest{})
	require.Nil(t, response)
	require.Equal(t, codes.Internal, status.Code(err))
}

func TestPrivacyScanV2RejectsCorruptExactOutputContracts(t *testing.T) {
	t.Run("wrong fixed envelope", func(t *testing.T) {
		k, ctx, _ := setupMsgServerKeeper()
		ctx = ctx.WithBlockHeight(61)
		indexTestDepositV2(t, k, ctx, fixedFieldBytes(262), 0xde)
		store := k.storeService.OpenKVStore(ctx)
		key := privacytypes.GetPrivacyScanOutputKey(61, 1, 0)
		encoded, err := store.Get(key)
		require.NoError(t, err)
		var output privacytypes.PrivacyScanOutputV2
		require.NoError(t, output.Unmarshal(encoded))
		output.EncryptedNote[0] ^= 0xff
		encoded, err = output.Marshal()
		require.NoError(t, err)
		require.NoError(t, store.Set(key, encoded))

		response, err := k.PrivacyScan(sdk.WrapSDKContext(ctx), &privacytypes.QueryPrivacyScanRequest{})
		require.Nil(t, response)
		require.Equal(t, codes.Internal, status.Code(err))
	})

	t.Run("stray non-adjacent output", func(t *testing.T) {
		k, ctx, _ := setupMsgServerKeeper()
		ctx = ctx.WithBlockHeight(62)
		indexTestDepositV2(t, k, ctx, fixedFieldBytes(263), 0xdf)
		store := k.storeService.OpenKVStore(ctx)
		encoded, err := store.Get(privacytypes.GetPrivacyScanOutputKey(62, 1, 0))
		require.NoError(t, err)
		var output privacytypes.PrivacyScanOutputV2
		require.NoError(t, output.Unmarshal(encoded))
		output.OutputIndex = 2
		encoded, err = output.Marshal()
		require.NoError(t, err)
		require.NoError(t, store.Set(privacytypes.GetPrivacyScanOutputKey(62, 1, 2), encoded))

		response, err := k.PrivacyScan(sdk.WrapSDKContext(ctx), &privacytypes.QueryPrivacyScanRequest{})
		require.Nil(t, response)
		require.Equal(t, codes.Internal, status.Code(err))
	})

	t.Run("invalid audit point and digest", func(t *testing.T) {
		k, ctx, _ := setupMsgServerKeeper()
		ctx = ctx.WithBlockHeight(63)
		indexTestTransferV2(t, k, ctx, fixedFieldBytes(264), fixedFieldBytes(265), 0xe0)
		store := k.storeService.OpenKVStore(ctx)
		summaryKey := privacytypes.GetPrivacyScanSummaryKey(63, 1)
		encoded, err := store.Get(summaryKey)
		require.NoError(t, err)
		var summary privacytypes.PrivacyScanSummaryV2
		require.NoError(t, summary.Unmarshal(encoded))
		summary.AuditTargetPubkey = make([]byte, 32)
		encoded, err = summary.Marshal()
		require.NoError(t, err)
		require.NoError(t, store.Set(summaryKey, encoded))

		response, err := k.PrivacyScan(sdk.WrapSDKContext(ctx), &privacytypes.QueryPrivacyScanRequest{})
		require.Nil(t, response)
		require.Equal(t, codes.Internal, status.Code(err))

		summary.AuditTargetPubkey = testKeeperDisclosurePubKey()
		encoded, err = summary.Marshal()
		require.NoError(t, err)
		require.NoError(t, store.Set(summaryKey, encoded))
		outputKey := privacytypes.GetPrivacyScanOutputKey(63, 1, 0)
		encoded, err = store.Get(outputKey)
		require.NoError(t, err)
		var output privacytypes.PrivacyScanOutputV2
		require.NoError(t, output.Unmarshal(encoded))
		output.FullDisclosureDigest = make([]byte, 32)
		encoded, err = output.Marshal()
		require.NoError(t, err)
		require.NoError(t, store.Set(outputKey, encoded))

		response, err = k.PrivacyScan(sdk.WrapSDKContext(ctx), &privacytypes.QueryPrivacyScanRequest{})
		require.Nil(t, response)
		require.Equal(t, codes.Internal, status.Code(err))
	})
}

func TestPrivacyGlobalSequenceCorruptionAndOverflowFailClosed(t *testing.T) {
	k, ctx, _ := setupMsgServerKeeper()
	store := k.storeService.OpenKVStore(ctx)
	require.NoError(t, store.Set(privacytypes.GetPrivacyGlobalSequenceKey(), []byte{1}))
	_, err := k.AllocatePrivacyGlobalSequence(ctx)
	require.ErrorContains(t, err, "corrupt")

	max := make([]byte, 8)
	for i := range max {
		max[i] = 0xff
	}
	require.NoError(t, store.Set(privacytypes.GetPrivacyGlobalSequenceKey(), max))
	_, err = k.AllocatePrivacyGlobalSequence(ctx)
	require.ErrorContains(t, err, "exhausted")
}

func TestPrivacyScanV2RejectsGlobalSequenceReuseAcrossHeights(t *testing.T) {
	k, ctx, _ := setupMsgServerKeeper()
	newSummary := func(height int64) *privacytypes.PrivacyScanSummaryV2 {
		return &privacytypes.PrivacyScanSummaryV2{
			GlobalSequence:    7,
			Height:            height,
			EventType:         privacytypes.EventTypeWithdraw,
			Nullifiers:        [][]byte{fixedFieldBytes(uint64(300 + height))},
			CircuitSetId:      privacytypes.ActiveCircuitSetID,
			PayloadVersion:    privacytypes.FixedPayloadVersionV1,
			ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2,
		}
	}
	require.NoError(t, k.StorePrivacyScanV2(ctx, newSummary(1), nil))
	err := k.StorePrivacyScanV2(ctx, newSummary(2), nil)
	require.ErrorContains(t, err, "global sequence is already indexed")
}

func TestPrivacyScanV2AcceptsExactBatchPublicDisclosureContract(t *testing.T) {
	k, ctx, _ := setupMsgServerKeeper()
	ctx = ctx.WithBlockHeight(80)
	commitment := fixedFieldBytes(401)
	require.NoError(t, k.AppendCommitment(ctx, commitment))

	senderSpendX, senderSpendY := testKeeperPointBigInts(testKeeperScalarMulBase(big.NewInt(17)))
	senderViewX, senderViewY := testKeeperPointBigInts(testKeeperScalarMulBase(big.NewInt(19)))
	recipientSpendX, recipientSpendY := testKeeperPointBigInts(testKeeperScalarMulBase(big.NewInt(23)))
	recipientViewX, recipientViewY := testKeeperPointBigInts(testKeeperScalarMulBase(big.NewInt(29)))
	policy := privacytypes.TransferPrivacyPolicyDiscloseAmountToFrom
	plaintext := &privacytypes.DisclosurePlaintextV1{
		Plane: privacytypes.DisclosurePlaneUserV1, OutputIndex: 0,
		Policy: policy, DisclosedFieldBitmap: policy,
		Commitment: new(big.Int).SetBytes(commitment), Amount: big.NewInt(7), AssetID: privacytypes.ComputeAssetIDV1("uclair"),
		SenderSpendKeyX: senderSpendX, SenderSpendKeyY: senderSpendY,
		SenderViewKeyX: senderViewX, SenderViewKeyY: senderViewY,
		RecipientSpendKeyX: recipientSpendX, RecipientSpendKeyY: recipientSpendY,
		RecipientViewKeyX: recipientViewX, RecipientViewKeyY: recipientViewY,
		DisclosureBlinding: big.NewInt(43),
	}
	publicPayload, err := privacytypes.MarshalDisclosurePlaintextV1(plaintext)
	require.NoError(t, err)
	userDigest, err := privacytypes.ComputeBatchUserDisclosureDigestV1(privacytypes.BatchUserDisclosureV1Input{
		OutputIndex: 0, Commitment: plaintext.Commitment, Policy: policy, DisclosedFieldBitmap: policy,
		SelectedAmount: plaintext.Amount, AssetID: plaintext.AssetID,
		SelectedFromSpendKeyX: senderSpendX, SelectedFromSpendKeyY: senderSpendY,
		SelectedFromViewKeyX: senderViewX, SelectedFromViewKeyY: senderViewY,
		SelectedToSpendKeyX: recipientSpendX, SelectedToSpendKeyY: recipientSpendY,
		SelectedToViewKeyX: recipientViewX, SelectedToViewKeyY: recipientViewY,
		UserDisclosureBlinding: plaintext.DisclosureBlinding,
	})
	require.NoError(t, err)

	auditID := strings.Repeat("a", privacytypes.AuditKeyIDV1MaxBytes)
	auditTarget := testKeeperDisclosurePubKey()
	effectID := bytes.Repeat([]byte{0x91}, 32)
	summary := &privacytypes.PrivacyScanSummaryV2{
		GlobalSequence: 1, Height: 80, EventType: privacytypes.EventTypeBatchTransferV1,
		Nullifiers: [][]byte{fixedFieldBytes(402)}, OutputCount: 1,
		CircuitSetId: privacytypes.ActiveCircuitSetID, PayloadVersion: privacytypes.FixedPayloadVersionV1,
		ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2,
		AuditKeyId:        auditID, AuditKeyEpoch: 1, AuditTargetPubkey: auditTarget, EffectId: effectID,
	}
	output := &privacytypes.PrivacyScanOutputV2{
		GlobalSequence: 1, Height: 80, OutputIndex: 0, EffectId: effectID,
		Commitment: commitment, Ciphertext: testKeeperEnvelope(t, privacytypes.EnvelopeTransferNoteV1),
		ViewTag: []byte{1, 2}, LeafIndex: 0, LeafIndexFound: true,
		UserPrivacyPolicy: policy, UserDisclosureMode: privacytypes.UserDisclosureMode_USER_DISCLOSURE_MODE_PUBLIC.String(),
		UserDisclosureDigest: userDigest.FillBytes(make([]byte, 32)), UserDisclosurePayload: publicPayload,
		FullDisclosureDigest: fixedFieldBytes(403), AuditDisclosurePayload: testKeeperEnvelope(t, privacytypes.EnvelopeAuditDisclosureV1),
		CircuitSetId: summary.CircuitSetId, PayloadVersion: summary.PayloadVersion, ScanSchemaVersion: summary.ScanSchemaVersion,
		AuditKeyId: auditID, AuditKeyEpoch: 1, AuditTargetPubkey: auditTarget,
		EventType: summary.EventType,
	}
	require.NoError(t, k.StorePrivacyScanV2(ctx, summary, []*privacytypes.PrivacyScanOutputV2{output}))

	page, err := k.GetPrivacyScanPageV2(ctx, nil, 0, 0, 0, nil)
	require.NoError(t, err)
	require.Len(t, page.Summaries, 1)
	require.Len(t, page.Outputs, 1)
	require.Equal(t, auditID, page.Summaries[0].AuditKeyId)
}

func TestMeteredAuditScanValidatesWholeIncludedBatch(t *testing.T) {
	f := newAuditApplyBoundaryFixture(t, auditfield.KindBatch16x32)
	k, ctx := f.k, f.ctx
	summary, outputs := auditScanProjection(1, ctx.BlockHeight(), f.record, f.validated.Outputs(), [32]byte{})
	second := *outputs[0]
	second.OutputIndex, second.LeafIndex = 1, 1
	second.Commitment = fixedFieldBytes(833)
	second.UserPrivacyPolicy = privacytypes.TransferPrivacyPolicyDiscloseAmount
	second.UserDisclosureMode = privacytypes.UserDisclosureMode_USER_DISCLOSURE_MODE_RECIPIENT_ENCRYPTED.String()
	second.UserDisclosureTargetPubkey = testKeeperDisclosurePubKey()
	second.UserDisclosureDigest = fixedFieldBytes(834)
	second.UserDisclosurePayload = testKeeperEnvelope(t, privacytypes.EnvelopeUserDisclosureV1)
	outputs = append(outputs, &second)
	summary.OutputCount = uint32(len(outputs))
	for _, output := range outputs {
		require.NoError(t, k.appendCommitment(ctx, output.Commitment))
	}
	require.NoError(t, k.storePrivacyScan(ctx, summary, outputs))

	// A one-output page must charge for the encrypted target on the second output.
	included := newRecordingGasMeter()
	got, err := k.GetMeteredAuditScanPageV2(ctx.WithGasMeter(included), nil, 1, 0, 0, nil)
	require.NoError(t, err)
	want, err := k.GetPrivacyScanPageV2(ctx, nil, 1, 0, 0, nil)
	require.NoError(t, err)
	require.Equal(t, want, got)
	filter := []string{privacytypes.EventTypeWithdraw}
	excluded := newRecordingGasMeter()
	_, err = k.GetMeteredAuditScanPageV2(ctx.WithGasMeter(excluded), nil, 1, 0, 0, filter)
	require.NoError(t, err)
	require.Equal(t, privacyScanAuditKeyGas, included.consumed["privacy scan audit key validation"])
	require.Equal(t, privacyScanPointGas, included.consumed["privacy scan encrypted disclosure target"])
	require.Zero(t, excluded.consumed["privacy scan audit key validation"])
	require.Zero(t, excluded.consumed["privacy scan encrypted disclosure target"])

	store := k.storeService.OpenKVStore(ctx)
	writeSecond := func() {
		raw, err := second.Marshal()
		require.NoError(t, err)
		require.NoError(t, store.Set(privacytypes.GetPrivacyScanOutputKey(summary.Height, 1, 1), raw))
	}
	second.UserDisclosureTargetPubkey = bytes.Repeat([]byte{0xff}, 32)
	writeSecond()
	corrupt := newRecordingGasMeter()
	_, err = k.GetMeteredAuditScanPageV2(ctx.WithGasMeter(corrupt), nil, 1, 0, 0, nil)
	_, targetErr := privacycrypto.DecodeCanonicalPoint(second.UserDisclosureTargetPubkey)
	require.Error(t, targetErr)
	require.EqualError(t, err, "privacy scan output 1 does not match summary/state: "+targetErr.Error())
	limited := storetypes.NewGasMeter(corrupt.GasConsumed() - 1)
	require.PanicsWithValue(t, storetypes.ErrorOutOfGas{Descriptor: "privacy scan encrypted disclosure target"}, func() {
		_, _ = k.GetMeteredAuditScanPageV2(ctx.WithGasMeter(limited), nil, 1, 0, 0, nil)
	})
	_, err = k.GetMeteredAuditScanPageV2(ctx, nil, 1, 0, 0, filter)
	require.NoError(t, err)
	_, err = k.GetPrivacyScanPageV2(ctx, nil, 1, 0, 0, filter)
	require.Error(t, err)
	second.LeafIndex++
	writeSecond()
	_, err = k.GetMeteredAuditScanPageV2(ctx, nil, 1, 0, 0, filter)
	require.ErrorContains(t, err, "leaf index")

	second.UserDisclosureMode = privacytypes.UserDisclosureMode_USER_DISCLOSURE_MODE_PUBLIC.String()
	second.UserDisclosureTargetPubkey = nil
	second.UserDisclosurePayload = make([]byte, privacytypes.DisclosurePlaintextV1Size)
	writeSecond()
	const publicErr = "privacy scan output 1 does not match summary/state: privacy scan public user disclosure is not canonical: "
	_, err = k.GetMeteredAuditScanPageV2(ctx, nil, 1, 0, 0, filter)
	require.EqualError(t, err, publicErr+"invalid privacy scan disclosure plaintext header")
	_, err = k.GetPrivacyScanPageV2(ctx, nil, 1, 0, 0, filter)
	require.EqualError(t, err, publicErr+"invalid DisclosurePlaintextV1 domain tag")
}

func TestMeteredAuditScanSummaryByteLimit(t *testing.T) {
	f := newAuditApplyBoundaryFixture(t, auditfield.KindBatch16x32)
	k, ctx := f.k, f.ctx
	first, firstOutputs := auditScanProjection(1, ctx.BlockHeight(), f.record, f.validated.Outputs(), [32]byte{})
	require.NoError(t, k.appendCommitment(ctx, firstOutputs[0].Commitment))
	require.NoError(t, k.storePrivacyScan(ctx, first, firstOutputs))

	second, outputs := auditScanProjection(2, ctx.BlockHeight(), f.record, f.validated.Outputs(), [32]byte{})
	output := outputs[0]
	output.Commitment, output.LeafIndex = fixedFieldBytes(833), 1
	output.UserPrivacyPolicy = privacytypes.TransferPrivacyPolicyDiscloseAmount
	output.UserDisclosureMode = privacytypes.UserDisclosureMode_USER_DISCLOSURE_MODE_RECIPIENT_ENCRYPTED.String()
	output.UserDisclosureTargetPubkey = testKeeperDisclosurePubKey()
	output.UserDisclosureDigest = fixedFieldBytes(834)
	output.UserDisclosurePayload = testKeeperEnvelope(t, privacytypes.EnvelopeUserDisclosureV1)
	require.NoError(t, k.appendCommitment(ctx, output.Commitment))
	require.NoError(t, k.storePrivacyScan(ctx, second, outputs))

	// One byte decides whether the second summary and its output incur crypto gas.
	exact := uint64(first.Size() + firstOutputs[0].Size() + second.Size())
	for _, limit := range []uint64{exact - 1, exact} {
		meter := newRecordingGasMeter()
		got, err := k.GetMeteredAuditScanPageV2(ctx.WithGasMeter(meter), nil, 0, 0, limit, nil)
		require.NoError(t, err)
		want, err := k.GetPrivacyScanPageV2(ctx, nil, 0, 0, limit, nil)
		require.NoError(t, err)
		require.Equal(t, want, got)
		require.True(t, got.HasMore)
		require.Equal(t, scanOutputCursor(firstOutputs[0]), got.NextCursor)
		require.Len(t, got.Outputs, 1)
		if limit == exact {
			require.Len(t, got.Summaries, 2)
			require.Equal(t, privacyScanPointGas, meter.consumed["privacy scan encrypted disclosure target"])
		} else {
			require.Len(t, got.Summaries, 1)
			require.Zero(t, meter.consumed["privacy scan encrypted disclosure target"])
		}
		require.Equal(t, uint64(len(got.Summaries))*privacyScanAuditKeyGas, meter.consumed["privacy scan audit key validation"])
	}

	require.NoError(t, k.storeService.OpenKVStore(ctx).Delete(privacytypes.GetPrivacyScanOutputKey(second.Height, second.GlobalSequence, 0)))
	_, err := k.GetMeteredAuditScanPageV2(ctx, nil, 0, 0, exact-1, nil)
	require.ErrorContains(t, err, "incomplete output records")
}
