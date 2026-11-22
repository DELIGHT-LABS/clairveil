package keeper

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"
	"testing"

	"github.com/DELIGHT-LABS/clairveil/internal/auditinit"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/auditfield"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/zk"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/stretchr/testify/require"
)

func TestAuditGenesisExportImportRetainsKeyManagementAndPrivacyState(t *testing.T) {
	k, ctx, _ := setupMsgServerKeeper()
	ctx = ctx.WithChainID("audit-genesis-roundtrip-1").WithBlockHeight(10)
	identity := auditGenesisTestIdentity(t)
	k.audit = &auditRuntime{identity: identity, initialHeight: 1}
	anchor := [32]byte{9}

	assets := types.DefaultGenesis(identity).AssetRegistry
	for _, denom := range []string{"uother", "uunused"} {
		assets = append(assets, &types.AssetRegistryEntryV1{CanonicalDenom: denom, AssetId: types.ComputeAssetIDV1(denom).FillBytes(make([]byte, 32))})
	}
	keys := make([]*auditKeyRecord, 0, 4)
	for epoch, scalar := range []int64{31, 37, 41, 43} {
		activation, registered := uint64(0), uint64(0)
		origin := auditOrigin{Kind: 3, Anchor: anchor}
		if epoch > 0 {
			activation = []uint64{5, 12, 20}[epoch-1]
			// Registration may follow activation or cancellation in the same block.
			registered = []uint64{3, 5, 6}[epoch-1]
			origin = auditOrigin{Kind: 1, Anchor: [32]byte{byte(epoch)}, Height: registered}
		}
		keys = append(keys, auditGenesisTestKey(t, k, ctx, scalar, uint64(epoch+1), activation, registered, origin))
	}

	require.NoError(t, auditinit.Run(ctx, func(init sdk.Context) error {
		if err := k.SetCircuitSetIdentity(init, identity); err != nil {
			return err
		}
		if err := k.InitGenesisAssetRegistryV1(init, assets); err != nil {
			return err
		}
		if err := k.InitGenesisNullifiers(init, [][]byte{fixedFieldBytes(7)}); err != nil {
			return err
		}
		if err := k.InitGenesisReserveBalancesV1(init, []*types.ReserveBalanceV1{
			{CanonicalDenom: "uclair", TotalDeposited: "9", TotalWithdrawn: "0"},
			{CanonicalDenom: "uother", TotalDeposited: "7", TotalWithdrawn: "2"},
		}); err != nil {
			return err
		}
		summary := &types.PrivacyScanSummaryV2{GlobalSequence: 1, Height: 9, EventType: types.EventTypeWithdraw, Nullifiers: [][]byte{fixedFieldBytes(7)}, AuditKeyId: hex.EncodeToString(keys[1].KeyID[:]), AuditKeyEpoch: 2, AuditTargetPubkey: keys[1].PK, EffectId: make([]byte, 32), CircuitSetId: types.AuditFieldCircuitSetID, PayloadVersion: types.FixedPayloadVersionV1, ScanSchemaVersion: types.PrivacyScanSchemaVersionV2}
		return k.InitGenesisPrivacyIndexV2(init, 1, nil, []*types.PrivacyScanSummaryV2{summary}, nil)
	}))

	network, err := k.auditNetwork(ctx)
	require.NoError(t, err)
	store := k.storeService.OpenKVStore(ctx)
	require.NoError(t, store.Set([]byte{0x1b}, anchor[:]))
	for _, key := range keys {
		raw, err := encodeAuditKey(key, network, 1)
		require.NoError(t, err)
		require.NoError(t, store.Set(auditEpochKey(auditEpochPrefix, key.Epoch), raw))
	}
	active := make([]byte, 18)
	binary.BigEndian.PutUint16(active, 1)
	binary.BigEndian.PutUint64(active[2:], 2)
	binary.BigEndian.PutUint64(active[10:], 5)
	require.NoError(t, store.Set([]byte{auditActivePrefix}, active))
	pending := make([]byte, 8)
	binary.BigEndian.PutUint64(pending, 4)
	require.NoError(t, store.Set(auditEpochKey(auditActivationPrefix, 20), pending))
	cancelOrigin := auditOrigin{Kind: 1, Anchor: [32]byte{3}, Height: 6}
	cancel, err := encodeAuditCancellation(cancelOrigin, 6)
	require.NoError(t, err)
	require.NoError(t, store.Set(auditEpochKey(auditCancellationPrefix, 3), cancel))
	require.NoError(t, store.Set([]byte{auditHaltPrefix}, []byte{1}))

	metadata, err := k.ExportAuditGenesisMetadata(ctx)
	require.NoError(t, err)
	t.Run("fresh halt flag", func(t *testing.T) {
		fresh := types.GenesisStateV4{
			FormatVersion: 4, Mode: "FRESH", TreeCapacity: 1 << 32,
			NetworkNonce: metadata.NetworkNonce, InitialHeight: metadata.InitialHeight,
			InitialAuditKey: metadata.InitialAuditKey, CircuitSetIdentity: identity, AssetRegistry: metadata.AssetRegistry,
		}
		for _, halted := range []bool{false, true} {
			fresh.PrivacyHalted = halted
			r, c, _ := setupMsgServerKeeper()
			c = c.WithChainID(ctx.ChainID()).WithBlockHeight(1)
			r.audit = &auditRuntime{identity: identity, initialHeight: 1, initialKey: metadata.InitialAuditKey}
			require.NoError(t, auditinit.Run(c, func(init sdk.Context) error { return r.InitializeFreshAudit(init, fresh, anchor) }))
			require.NoError(t, r.ValidateFreshAudit(c, fresh, anchor))
			exported, err := r.ExportAuditGenesisMetadata(c)
			require.NoError(t, err)
			require.Equal(t, halted, exported.PrivacyHalted)
		}
	})
	state := types.DefaultGenesis(identity)
	state.Nullifiers, err = k.ExportGenesisNullifiers(ctx)
	require.NoError(t, err)
	state.AssetRegistry, err = k.ExportGenesisAssetRegistryV1(ctx)
	require.NoError(t, err)
	state.ReserveBalances, err = k.ExportGenesisReserveBalancesV1(ctx)
	require.NoError(t, err)
	state.PrivacyEvents, err = k.ExportGenesisPrivacyEventsV1(ctx)
	require.NoError(t, err)
	state.PrivacyScanSummaries, state.PrivacyScanOutputs, err = k.ExportGenesisPrivacyScanV2(ctx)
	require.NoError(t, err)
	state.PrivacyGlobalSequence, err = k.GetPrivacyGlobalSequence(ctx)
	require.NoError(t, err)
	metadata.State, metadata.AssetRegistry = state, state.AssetRegistry
	require.Equal(t, uint64(11), metadata.RestartHeight)
	require.NoError(t, metadata.Validate())
	require.Equal(t, []*types.ReserveBalanceV1{
		{CanonicalDenom: "uclair", TotalDeposited: "9", TotalWithdrawn: "0"},
		{CanonicalDenom: "uother", TotalDeposited: "7", TotalWithdrawn: "2"},
		{CanonicalDenom: "uunused", TotalDeposited: "0", TotalWithdrawn: "0"},
	}, state.ReserveBalances)
	require.NoError(t, metadata.ValidateReserveRestore(ctx.ChainID(), nil))
	t.Run("direct fresh API rejects an export", func(t *testing.T) {
		r, c, _ := setupMsgServerKeeper()
		r.audit = &auditRuntime{identity: identity, initialHeight: 1, initialKey: metadata.InitialAuditKey}
		require.ErrorContains(t, auditinit.Run(c, func(init sdk.Context) error {
			return r.InitializeFreshAudit(init, metadata, anchor)
		}), "requires genesis without exported state")
	})
	t.Run("legacy sparse backup requires independently trusted reserves", func(t *testing.T) {
		legacy := metadata
		sparse := *state
		sparse.ReserveBalances = sparse.ReserveBalances[:2]
		legacy.State = &sparse
		checkpoint, err := legacy.ReserveRestoreCheckpoint(ctx.ChainID())
		require.NoError(t, err)
		r, c, _ := setupMsgServerKeeper()
		c = c.WithChainID(ctx.ChainID()).WithBlockHeight(int64(metadata.RestartHeight))
		r.audit = &auditRuntime{identity: identity, initialHeight: 1, initialKey: metadata.InitialAuditKey}
		require.NoError(t, auditinit.Run(c, func(init sdk.Context) error {
			return r.SetCircuitSetIdentity(init, identity)
		}))
		restore := func(candidate types.GenesisStateV4) error {
			return auditinit.Run(c, func(init sdk.Context) error {
				return r.InitializeAuditMetadata(init, candidate, anchor)
			})
		}
		require.ErrorContains(t, restore(legacy), "requires a trusted reserve restore checkpoint")
		r.audit.restoreReserveCheckpoint = checkpoint[:]

		missing := sparse
		missing.ReserveBalances = missing.ReserveBalances[:1]
		candidate := legacy
		candidate.State = &missing
		require.NoError(t, candidate.Validate())
		require.ErrorContains(t, restore(candidate), "checkpoint does not match")
		// A matching registry deletion makes the shape plausible without a pin.
		missing.AssetRegistry = assets[:1]
		candidate.AssetRegistry = missing.AssetRegistry
		require.NoError(t, candidate.Validate())
		require.NoError(t, candidate.ValidateReserveRestore(ctx.ChainID(), nil))
		require.ErrorContains(t, restore(candidate), "checkpoint does not match")

		changed := sparse
		changed.ReserveBalances = append([]*types.ReserveBalanceV1(nil), sparse.ReserveBalances...)
		changed.ReserveBalances[1] = &types.ReserveBalanceV1{CanonicalDenom: "uother", TotalDeposited: "8", TotalWithdrawn: "3"}
		candidate = legacy
		candidate.State = &changed
		require.NoError(t, candidate.Validate())
		require.ErrorContains(t, restore(candidate), "checkpoint does not match")
		require.NoError(t, restore(legacy))
	})
	t.Run("withdraw history requires a reserve row", func(t *testing.T) {
		candidate := *state
		candidate.ReserveBalances = nil
		require.ErrorContains(t, candidate.ValidateAuditV4(), "reserve_balances missing")
	})

	t.Run("scan key across rotations", func(t *testing.T) {
		candidate := metadata
		candidate.RestartHeight, candidate.ActiveAuditEpoch, candidate.PendingAuditKey = 21, 4, nil
		scan := *state.PrivacyScanSummaries[0]
		projection := *state
		projection.PrivacyScanSummaries = []*types.PrivacyScanSummaryV2{&scan}
		candidate.State = &projection
		for _, tc := range []struct{ height, epoch int }{{4, 1}, {5, 2}, {12, 2}, {20, 4}} {
			key := keys[tc.epoch-1]
			scan.Height, scan.AuditKeyEpoch = int64(tc.height), key.Epoch
			scan.AuditKeyId, scan.AuditTargetPubkey = hex.EncodeToString(key.KeyID[:]), key.PK
			require.NoError(t, candidate.Validate())
		}
		scan.Height = 19 // The same valid key was still pending one block earlier.
		require.ErrorContains(t, candidate.Validate(), "active epoch 2")
		scan.Height = 20
		scan.AuditTargetPubkey = keys[0].PK
		require.ErrorContains(t, candidate.Validate(), "active epoch 4")
	})

	cancelledPending := metadata
	cancelledPending.RestartHeight = 12
	cancelledPending.PendingAuditKey = &types.AuditKeyActivationV4{Epoch: 3, ActivationHeight: 12}
	require.ErrorContains(t, cancelledPending.Validate(), "pending audit key epoch 3 is already cancelled")

	// Epoch 3 was cancelled, but its key ID is still reserved.
	nextKey := metadata.AuditKeyHistory[3]
	originalID := nextKey.KeyID
	nextKey.KeyID = metadata.AuditKeyHistory[2].KeyID
	require.ErrorContains(t, metadata.Validate(), "audit key ID cannot be reused")
	nextKey.KeyID = originalID

	wrongActive := metadata
	wrongActive.RestartHeight = 13 // The scheduled height of the cancelled epoch has passed.
	for _, epoch := range []uint64{1, 3} {
		wrongActive.ActiveAuditEpoch = epoch
		require.ErrorContains(t, wrongActive.Validate(), "does not match history (expected 2)")
	}
	missingPending := metadata
	missingPending.PendingAuditKey = nil
	require.ErrorContains(t, missingPending.Validate(), "missing pending audit activation")

	// Export at activation-1 must restore pending activation at the first
	// BeginBlock; only an already missed activation is rejected.
	for _, restart := range []uint64{19, 20, 21} {
		t.Run(fmt.Sprint(restart), func(t *testing.T) {
			candidate := metadata
			candidate.RestartHeight = restart
			r, c, _ := setupMsgServerKeeper()
			c = c.WithChainID(ctx.ChainID()).WithBlockHeight(int64(restart))
			r.audit = &auditRuntime{identity: identity, initialHeight: 1, initialKey: metadata.InitialAuditKey}
			err := auditinit.Run(c, func(init sdk.Context) error {
				if err := r.SetCircuitSetIdentity(init, identity); err != nil {
					return err
				}
				return r.InitializeAuditMetadata(init, candidate, anchor)
			})
			if restart > 20 {
				require.ErrorContains(t, err, "pending audit activation")
				return
			}
			require.NoError(t, err)
			require.NoError(t, r.BeginAuditBlock(c))
			active, err := r.activeAuditKey(c)
			require.NoError(t, err)
			if restart == 20 {
				require.EqualValues(t, 4, active.Epoch)
				require.Len(t, c.EventManager().Events(), 1)
				require.NoError(t, r.BeginAuditBlock(c))
				require.Len(t, c.EventManager().Events(), 1)
			} else {
				require.EqualValues(t, 2, active.Epoch)
			}
		})
	}

	restored, restoredCtx, _ := setupMsgServerKeeper()
	restoredCtx = restoredCtx.WithChainID(ctx.ChainID()).WithBlockHeight(int64(metadata.RestartHeight))
	restored.audit = &auditRuntime{identity: identity, initialHeight: 1, initialKey: metadata.InitialAuditKey}
	require.NoError(t, auditinit.Run(restoredCtx, func(init sdk.Context) error {
		if err := restored.SetCircuitSetIdentity(init, identity); err != nil {
			return err
		}
		if err := restored.InitializeAuditMetadata(init, metadata, anchor); err != nil {
			return err
		}
		if err := restored.InitGenesisAssetRegistryV1(init, state.AssetRegistry); err != nil {
			return err
		}
		if err := restored.InitGenesisNullifiers(init, state.Nullifiers); err != nil {
			return err
		}
		if err := restored.InitGenesisReserveBalancesV1(init, state.ReserveBalances); err != nil {
			return err
		}
		return restored.InitGenesisPrivacyIndexV2(init, state.PrivacyGlobalSequence, state.PrivacyEvents, state.PrivacyScanSummaries, state.PrivacyScanOutputs)
	}))

	require.NoError(t, restored.validateAuditKeyIndex(restoredCtx, metadata.AuditKeyHistory))
	recoveredStore := restored.storeService.OpenKVStore(restoredCtx)
	require.NoError(t, recoveredStore.Delete(auditKeyIDIndexKey(keys[2].KeyID[:])))
	require.ErrorContains(t, restored.validateAuditKeyIndex(restoredCtx, metadata.AuditKeyHistory), "incomplete")
	require.NoError(t, recoveredStore.Set(auditKeyIDIndexKey(keys[2].KeyID[:]), sdk.Uint64ToBigEndian(3)))

	for epoch := uint64(1); epoch <= 4; epoch++ {
		_, _, err := restored.getAuditKey(restoredCtx, epoch)
		require.NoError(t, err)
	}
	activeKey, err := restored.activeAuditKey(restoredCtx)
	require.NoError(t, err)
	require.Equal(t, uint64(2), activeKey.Epoch)
	pendingEpoch, pendingHeight, err := restored.pendingAuditEpoch(restoredCtx)
	require.NoError(t, err)
	require.Equal(t, uint64(4), pendingEpoch)
	require.Equal(t, uint64(20), pendingHeight)
	halted, err := restored.auditHalted(restoredCtx)
	require.NoError(t, err)
	require.True(t, halted)
	reserve, err := restored.GetReserveSnapshot(restoredCtx, "uclair")
	require.NoError(t, err)
	require.Equal(t, "9", reserve.TotalDeposited.String())
	summaries, _, err := restored.ExportGenesisPrivacyScanV2(restoredCtx)
	require.NoError(t, err)
	require.Len(t, summaries, 1)
	spent, err := restored.CheckNullifier(restoredCtx, &types.QueryCheckNullifierRequest{
		Nullifier: hex.EncodeToString(state.Nullifiers[0]),
	})
	require.NoError(t, err)
	require.True(t, spent.Used)
}

func auditGenesisTestIdentity(t *testing.T) *types.CircuitSetIdentity {
	t.Helper()
	identity := &types.CircuitSetIdentity{SchemaVersion: types.CircuitSetIdentitySchemaVersion, CircuitSetId: types.AuditFieldCircuitSetID, Curve: types.CircuitCurveBN254}
	for _, id := range types.RequiredAuditCircuitIdentityOrder {
		schemaHash, err := zk.PublicInputSchemaSHA256(id)
		require.NoError(t, err)
		identity.Circuits = append(identity.Circuits, &types.CircuitIdentity{
			CircuitId:               id,
			VerifyingKeySha256:      strings.Repeat("a", 64),
			PublicInputSchemaSha256: schemaHash,
		})
	}
	return identity
}

func auditGenesisTestKey(t *testing.T, k *Keeper, ctx sdk.Context, scalar int64, epoch, activation, registered uint64, origin auditOrigin) *auditKeyRecord {
	t.Helper()
	secret, err := privacycrypto.ImportAuditSecretKeyBE32(big.NewInt(scalar).FillBytes(make([]byte, 32)))
	require.NoError(t, err)
	key, err := privacycrypto.AuditKeyFromSecret(secret)
	require.NoError(t, err)
	network, err := k.auditNetwork(ctx)
	require.NoError(t, err)
	pop, err := privacycrypto.CreateAuditPoP96(secret, network, epoch, activation)
	require.NoError(t, err)
	popBytes, err := pop.Bytes()
	require.NoError(t, err)
	point := key.Point()
	pointBytes := point.Bytes()
	return &auditKeyRecord{Epoch: epoch, KeyID: key.ID(), Suite: auditfield.AuditSuite, PK: pointBytes, PoP: popBytes, ActivationHeight: activation, RegisteredHeight: registered, Origin: origin}
}

func TestValidateLoadedAuditIdentityPinsInitialKey(t *testing.T) {
	k, ctx, _ := setupMsgServerKeeper()
	ctx = ctx.WithChainID("loaded-identity-1").WithBlockHeight(10)
	identity := auditGenesisTestIdentity(t)
	k.audit = &auditRuntime{identity: identity, initialHeight: 1}
	key := auditGenesisTestKey(t, k, ctx, 31, 1, 0, 0, auditOrigin{Kind: 3})
	k.audit.initialKey = types.InitialAuditKeyV4{Epoch: 1, Suite: auditfield.AuditSuite, KeyID: append([]byte(nil), key.KeyID[:]...), PublicKey: append([]byte(nil), key.PK...)}
	network, err := k.auditNetwork(ctx)
	require.NoError(t, err)
	raw, err := encodeAuditKey(key, network, 1)
	require.NoError(t, err)
	require.NoError(t, auditinit.Run(ctx, func(init sdk.Context) error { return k.SetCircuitSetIdentity(init, identity) }))
	store := k.storeService.OpenKVStore(ctx)
	require.NoError(t, store.Set(auditEpochKey(auditEpochPrefix, 1), raw))
	require.NoError(t, k.ValidateLoadedAuditIdentity(ctx))
	require.Error(t, k.ValidateLoadedAuditIdentity(ctx.WithChainID("another-chain")))
	k.audit.nonce[0] = 1
	require.Error(t, k.ValidateLoadedAuditIdentity(ctx))
	k.audit.nonce[0] = 0
	k.audit.initialHeight = 2
	require.Error(t, k.ValidateLoadedAuditIdentity(ctx))
	k.audit.initialHeight = 1
	k.audit.initialKey.PublicKey[0] ^= 1
	require.ErrorContains(t, k.ValidateLoadedAuditIdentity(ctx), "initial audit key mismatch")
	k.audit.initialKey.PublicKey[0] ^= 1
	k.audit.identity = types.CloneCircuitSetIdentity(identity)
	k.audit.identity.Circuits[0].VerifyingKeySha256 = strings.Repeat("c", 64)
	require.ErrorContains(t, k.ValidateLoadedAuditIdentity(ctx), "circuit identity mismatch")
	k.audit.identity = identity
	require.NoError(t, store.Delete(auditEpochKey(auditEpochPrefix, 1)))
	require.Error(t, k.ValidateLoadedAuditIdentity(ctx))
}

func TestAuditRuntimeRequiresExpectedInitialKey(t *testing.T) {
	k, _, bank := setupCacheAwareDepositKeeper(t)
	err := k.ConfigureAuditRuntime(AuditRuntimeConfig{PrincipalAdapter: auditApplyTestPrincipal{bank: bank}, InitialHeight: 1, Authority: authtypes.NewModuleAddress("gov").String()})
	require.ErrorContains(t, err, "expected initial audit key is required")
	require.False(t, k.AuditRuntimeEnabled())
}

func TestAuditRuntimeRejectsPreviousSuite(t *testing.T) {
	k, _, bank := setupCacheAwareDepositKeeper(t)
	err := k.ConfigureAuditRuntime(AuditRuntimeConfig{PrincipalAdapter: auditApplyTestPrincipal{bank: bank}, InitialHeight: 1, Authority: authtypes.NewModuleAddress("gov").String(), ExpectedInitialAuditKey: types.InitialAuditKeyV4{Epoch: 1, Suite: 2, KeyID: make([]byte, 32), PublicKey: make([]byte, 64)}})
	require.ErrorContains(t, err, "suite 3")
	require.False(t, k.AuditRuntimeEnabled())
}
