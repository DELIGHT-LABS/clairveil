package keeper

import (
	"bytes"
	"context"
	"errors"
	"math"
	"testing"

	corestore "cosmossdk.io/core/store"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var errTestStoreFault = errors.New("injected store fault")

type testFaultStoreService struct {
	parent        corestore.KVStoreService
	readKey       []byte
	writeKey      []byte
	iteratorStart []byte
}

func (s testFaultStoreService) OpenKVStore(ctx context.Context) corestore.KVStore {
	return testFaultStore{KVStore: s.parent.OpenKVStore(ctx), fault: s}
}

type testFaultStore struct {
	corestore.KVStore
	fault testFaultStoreService
}

func (s testFaultStore) Get(key []byte) ([]byte, error) {
	if s.fault.readKey != nil && bytes.Equal(key, s.fault.readKey) {
		return nil, errTestStoreFault
	}
	return s.KVStore.Get(key)
}

func (s testFaultStore) Has(key []byte) (bool, error) {
	if s.fault.readKey != nil && bytes.Equal(key, s.fault.readKey) {
		return false, errTestStoreFault
	}
	return s.KVStore.Has(key)
}

func (s testFaultStore) Set(key, value []byte) error {
	if s.fault.writeKey != nil && bytes.Equal(key, s.fault.writeKey) {
		return errTestStoreFault
	}
	return s.KVStore.Set(key, value)
}

func (s testFaultStore) Iterator(start, end []byte) (corestore.Iterator, error) {
	if s.fault.iteratorStart != nil && bytes.Equal(start, s.fault.iteratorStart) {
		return nil, errTestStoreFault
	}
	return s.KVStore.Iterator(start, end)
}

func TestLeafCountReadErrorsReachTreeQueriesAndExports(t *testing.T) {
	k, ctx, _ := setupMsgServerKeeper()
	key := []byte("LeafCount")
	store := k.storeService.OpenKVStore(ctx)
	assertRejected := func(want string) {
		t.Helper()
		_, err := k.TreeState(ctx, &privacytypes.QueryTreeStateRequest{})
		require.Equal(t, codes.Internal, status.Code(err))
		require.ErrorContains(t, err, want)
		_, err = k.ExportGenesisCommitments(ctx)
		require.ErrorContains(t, err, want)
		_, err = k.ExportGenesisMerkleRootSnapshotsV1(ctx)
		require.ErrorContains(t, err, want)
	}
	for _, raw := range [][]byte{{}, {1}, make([]byte, 9)} {
		require.NoError(t, store.Set(key, raw))
		assertRejected("invalid merkle leaf count encoding")
	}
	k.storeService = testFaultStoreService{parent: k.storeService, readKey: key}
	assertRejected(errTestStoreFault.Error())
}

func TestLegacySpendReturnsNullifierReadError(t *testing.T) {
	k, ctx, bank := setupRegisteredMsgServerKeeper(t)
	root, nullifier := fixedFieldBytes(20), fixedFieldBytes(21)
	require.NoError(t, k.SetHistoricalRoot(ctx, root))
	k.storeService = testFaultStoreService{parent: k.storeService, readKey: privacytypes.GetNullifierKey(nullifier)}
	msg := privacytypes.NewMsgWithdraw(testAddress(0x55), []byte{1}, root, nullifier, "1uclair", testAddress(0x66), msgServerTestChainID, msgServerTestExpiry)

	_, err := NewMsgServerImpl(*k).Withdraw(ctx, msg)
	require.ErrorIs(t, err, errTestStoreFault)
	require.Zero(t, bank.fromModuleToAccountCalls)

	auditPubKey := testKeeperDisclosurePubKey()
	k.SetAuditMasterPubkey(ctx, auditPubKey)
	err = (msgServer{Keeper: *k}).executeShieldedTransfer(ctx, shieldedTransferRequest{
		expiresAtUnix:               msgServerTestExpiry,
		root:                        root,
		nullifiers:                  [][]byte{nullifier, fixedFieldBytes(22)},
		newCommitments:              [][]byte{fixedFieldBytes(23), fixedFieldBytes(24)},
		cipherTexts:                 [][]byte{{1}, {1}},
		viewTags:                    [][]byte{{0, 1}, {0, 1}},
		auditDisclosureTargetPubKey: auditPubKey,
	})
	require.ErrorIs(t, err, errTestStoreFault)
	require.Zero(t, k.GetLeafCount(ctx))
}

func TestAuditGenesisExportRejectsNonCanonicalStoredFields(t *testing.T) {
	k, ctx, _ := setupMsgServerKeeper()
	require.NoError(t, k.SetLeafCount(ctx, 1))
	require.NoError(t, k.setLeaf(ctx, 0, []byte{7}))
	store := k.storeService.OpenKVStore(ctx)
	require.NoError(t, store.Set(privacytypes.GetNullifierKey([]byte{8}), []byte{1}))
	commitments, err := k.ExportGenesisCommitments(ctx)
	require.NoError(t, err)
	require.Equal(t, [][]byte{fixedFieldBytes(7)}, commitments)
	nullifiers, err := k.ExportGenesisNullifiers(ctx)
	require.NoError(t, err)
	require.Equal(t, [][]byte{fixedFieldBytes(8)}, nullifiers)

	k.audit = &auditRuntime{}
	_, err = k.ExportGenesisCommitments(ctx)
	require.ErrorContains(t, err, "must be exactly 32 bytes")
	_, err = k.ExportGenesisNullifiers(ctx)
	require.ErrorContains(t, err, "must be exactly 32 bytes")
}

func TestLegacyEventQueryIntegerBoundariesAndDirectCursor(t *testing.T) {
	k, ctx, _ := setupMsgServerKeeper()
	store := k.storeService.OpenKVStore(ctx)
	require.NoError(t, store.Set(privacytypes.GetPrivacyEventKey(2, 1), []byte{0xff}))
	event := &privacytypes.QueryPrivacyEvent{Height: 2, Sequence: 2, EventType: privacytypes.EventTypeWithdraw}
	require.NoError(t, store.Set(privacytypes.GetPrivacyEventKey(event.Height, event.Sequence), k.cdc.MustMarshal(event)))
	for _, req := range []*privacytypes.QueryPrivacyEventsRequest{
		{AfterHeight: math.MaxInt64},
		{Page: math.MaxUint64/2 + 2, Limit: 2},
	} {
		resp, err := k.PrivacyEvents(ctx, req)
		require.NoError(t, err)
		require.Empty(t, resp.Events)
		require.False(t, resp.HasMore)
	}

	// The query starts after its cursor, including within a single height.
	resp, err := k.ScanEvents(ctx, &privacytypes.QueryScanEventsRequest{
		AfterHeight: 2, AfterSequence: 1, EventTypes: []string{privacytypes.EventTypeWithdraw},
	})
	require.NoError(t, err)
	require.Len(t, resp.Events, 1)
	require.EqualValues(t, 2, resp.NextSequence)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = k.PrivacyEvents(cancelled, &privacytypes.QueryPrivacyEventsRequest{})
	require.Equal(t, codes.Canceled, status.Code(err))
}

func TestStorePrivacyScanV2DiscardsPartialWriteAndCanRetry(t *testing.T) {
	k, ctx, _ := setupMsgServerKeeper()
	summary := &privacytypes.PrivacyScanSummaryV2{
		GlobalSequence:    7,
		Height:            1,
		EventType:         privacytypes.EventTypeWithdraw,
		Nullifiers:        [][]byte{fixedFieldBytes(30)},
		CircuitSetId:      privacytypes.ActiveCircuitSetID,
		PayloadVersion:    privacytypes.FixedPayloadVersionV1,
		ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2,
	}
	parent := k.storeService
	k.storeService = testFaultStoreService{parent: parent, writeKey: privacytypes.GetPrivacyScanSequenceKey(summary.GlobalSequence)}
	require.ErrorIs(t, k.StorePrivacyScanV2(ctx, summary, nil), errTestStoreFault)
	stored, err := parent.OpenKVStore(ctx).Has(privacytypes.GetPrivacyScanSummaryKey(summary.Height, summary.GlobalSequence))
	require.NoError(t, err)
	require.False(t, stored)
	k.storeService = parent
	require.NoError(t, k.StorePrivacyScanV2(ctx, summary, nil))
}

func TestRebuildMerkleSnapshotsDiscardsPartialWriteAndCanRetry(t *testing.T) {
	k, ctx := setupTreeKeeper()
	ctx = ctx.WithBlockHeight(4)
	require.NoError(t, k.AppendCommitment(ctx, fixedFieldBytes(13)))
	first := k.GetMerkleNode(ctx, uint8(MerkleDepth), 0)
	require.NoError(t, k.AppendCommitment(ctx, fixedFieldBytes(14)))
	second := k.GetMerkleNode(ctx, uint8(MerkleDepth), 0)
	store := k.storeService.OpenKVStore(ctx)
	require.NoError(t, store.Delete(privacytypes.GetMerkleRootSnapshotKey(first)))
	require.NoError(t, store.Delete(privacytypes.GetMerkleRootSnapshotKey(second)))
	require.NoError(t, store.Set(privacytypes.GetHistoricalRootKey(second), []byte{1}))

	require.ErrorContains(t, k.RebuildMerkleRootSnapshotIndexV1(ctx), "invalid height")
	exists, err := store.Has(privacytypes.GetMerkleRootSnapshotKey(first))
	require.NoError(t, err)
	require.False(t, exists)
	require.NoError(t, store.Set(privacytypes.GetHistoricalRootKey(second), sdk.Uint64ToBigEndian(4)))
	require.NoError(t, k.RebuildMerkleRootSnapshotIndexV1(ctx))
	_, found, err := k.GetMerkleRootSnapshotV1(ctx, first)
	require.NoError(t, err)
	require.True(t, found)
}

func TestLegacyPrivacyEventsBudgetCountsFilteredRows(t *testing.T) {
	k, ctx, _ := setupMsgServerKeeper()
	store := k.storeService.OpenKVStore(ctx)
	for seq := uint64(1); seq <= 2; seq++ {
		event := &privacytypes.QueryPrivacyEvent{Height: 2, Sequence: seq, EventType: privacytypes.EventTypeWithdraw}
		require.NoError(t, store.Set(privacytypes.GetPrivacyEventKey(event.Height, seq), k.cdc.MustMarshal(event)))
	}
	events, more, err := k.getPrivacyEvents(ctx, 0, 1, 1, []string{privacytypes.EventTypeDeposit}, 1)
	require.ErrorIs(t, err, errPrivacyEventVisitLimit)
	require.Equal(t, codes.ResourceExhausted, status.Code(privacyEventQueryError(err)))
	require.Empty(t, events)
	require.False(t, more)
}
