package keeper

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/DELIGHT-LABS/clairveil/internal/auditinit"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/zk"
	"github.com/cosmos/cosmos-sdk/runtime"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	paramtypes "github.com/cosmos/cosmos-sdk/x/params/types"
	"github.com/stretchr/testify/require"
)

func TestRestoreAuditRuntimeFromMarooStore(t *testing.T) {
	keys := storetypes.NewKVStoreKeys(types.StoreKey, types.AuditRuntimeStoreKey)
	ctx := testutil.DefaultContextWithKeys(keys, nil, nil).WithChainID("restore-test").WithBlockHeight(15)
	newKeeper := func() *Keeper {
		return NewKeeper(types.ModuleCdc, runtime.NewKVStoreService(keys[types.StoreKey]), paramtypes.Subspace{}, nil)
	}
	k, freshKeeper := newKeeper(), newKeeper()
	config := AuditRuntimeConfig{RuntimeStore: runtime.NewKVStoreService(keys[types.AuditRuntimeStoreKey]),
		PrincipalAdapter: auditApplyTestPrincipal{}, Authority: authtypes.NewModuleAddress("gov").String()}
	require.ErrorIs(t, k.RestoreAuditRuntime(ctx, config), ErrAuditRuntimeMetadataMissing)
	store := ctx.KVStore(keys[types.AuditRuntimeStoreKey])
	store.Set([]byte{1}, []byte{1})
	require.ErrorContains(t, k.RestoreAuditRuntime(ctx, config), "invalid audit runtime metadata")
	store.Delete([]byte{1})

	t.Run("suite 3 genesis and committed state", func(t *testing.T) {
		config.ArtifactDir = os.Getenv("CLAIRVEIL_P3_ARTIFACT_DIR")
		if config.ArtifactDir == "" {
			t.Skip("set CLAIRVEIL_P3_ARTIFACT_DIR to a current development bundle")
		}
		manifest, err := zk.LoadAuditFieldArtifactManifest(filepath.Join(config.ArtifactDir, zk.ArtifactManifestFile))
		require.NoError(t, err)
		config.ExpectedIdentity = manifest.CircuitSetIdentity
		config.NetworkNonce, config.InitialHeight = [32]byte{17}, 10
		anchor, err := auditinit.GenesisAnchor(ctx.ChainID(), config.NetworkNonce[:], config.InitialHeight)
		require.NoError(t, err)
		signer := Keeper{audit: &auditRuntime{nonce: config.NetworkNonce, initialHeight: config.InitialHeight}}
		key := auditGenesisTestKey(t, &signer, ctx, 23, 1, 9, 9, auditOrigin{Kind: 3, Height: 9, Anchor: anchor})
		config.ExpectedInitialAuditKey = types.InitialAuditKeyV4{Epoch: 1, KeyID: key.KeyID[:], Suite: key.Suite, PublicKey: key.PK, PoP: key.PoP}
		require.NoError(t, k.ConfigureAuditRuntime(config))
		genesis := types.GenesisStateV4{FormatVersion: 4, Mode: "FRESH", InitialHeight: config.InitialHeight,
			NetworkNonce: config.NetworkNonce[:], InitialAuditKey: config.ExpectedInitialAuditKey, CircuitSetIdentity: config.ExpectedIdentity,
			TreeCapacity: 1 << 32, AssetRegistry: types.DefaultGenesis(config.ExpectedIdentity).AssetRegistry}
		other := auditGenesisTestKey(t, &signer, ctx, 29, 1, 9, 9, auditOrigin{Kind: 3, Height: 9, Anchor: anchor})
		wrong := genesis
		wrong.InitialAuditKey = types.InitialAuditKeyV4{Epoch: 1, KeyID: other.KeyID[:], Suite: other.Suite, PublicKey: other.PK, PoP: other.PoP}
		require.ErrorContains(t, auditinit.Run(ctx, func(init sdk.Context) error { return k.InitializeFreshAudit(init, wrong, anchor) }), "initial audit key mismatch")
		require.Nil(t, store.Get([]byte{1}))
		cache, publish := ctx.CacheContext()
		require.NoError(t, auditinit.Run(cache, func(init sdk.Context) error { return k.InitializeFreshAudit(init, genesis, anchor) }))
		require.Nil(t, store.Get([]byte{1}))
		publish()
		// Maroo writes version 1, the 32 nonce bytes and the original big-endian height.
		record := append([]byte{1}, config.NetworkNonce[:]...)
		record = binary.BigEndian.AppendUint64(record, config.InitialHeight)
		require.Equal(t, record, store.Get([]byte{1}))
		config.NetworkNonce, config.InitialHeight = [32]byte{}, 0

		badPin := config
		badPin.ExpectedInitialAuditKey.PublicKey = make([]byte, 64)
		require.ErrorContains(t, freshKeeper.RestoreAuditRuntime(ctx, badPin), "initial audit key mismatch")
		require.False(t, freshKeeper.AuditRuntimeEnabled())
		// A future activation for the already active key contradicts V4 history.
		invalid, _ := ctx.CacheContext()
		invalid.KVStore(keys[types.StoreKey]).Set(auditEpochKey(auditActivationPrefix, 20), binary.BigEndian.AppendUint64(nil, 1))
		require.Error(t, freshKeeper.RestoreAuditRuntime(invalid, config))
		require.False(t, freshKeeper.AuditRuntimeEnabled())
		require.NoError(t, freshKeeper.RestoreAuditRuntime(ctx, config))
		require.Equal(t, uint64(10), freshKeeper.AuditInitialHeight())
		require.Equal(t, record, store.Get([]byte{1}))
	})
}
