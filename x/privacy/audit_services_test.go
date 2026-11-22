package privacy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/codec"
	cdctypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/runtime"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	paramtypes "github.com/cosmos/cosmos-sdk/x/params/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/auditfield"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/keeper"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	v2 "github.com/DELIGHT-LABS/clairveil/x/privacy/types/v2"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/zk"
)

func TestAuditAppModuleServices(t *testing.T) {
	for _, path := range []string{"configure", "restore"} {
		t.Run(path, func(t *testing.T) { testAuditServicePublication(t, path) })
	}
}

func testAuditServicePublication(t *testing.T, path string) {
	keys := storetypes.NewKVStoreKeys(types.StoreKey, types.AuditRuntimeStoreKey)
	service := runtime.NewKVStoreService(keys[types.StoreKey])
	ctx := testutil.DefaultContextWithKeys(keys, nil, nil).WithChainID("audit-services-1").WithBlockHeight(7).WithTxBytes([]byte("halt"))
	host := keeper.NewKeeper(types.ModuleCdc, service, paramtypes.Subspace{}, nil)
	registry := cdctypes.NewInterfaceRegistry()
	cdc := codec.NewProtoCodec(registry)
	am := NewAuditAppModule(cdc, host)
	am.RegisterInterfaces(registry)
	msgs := baseapp.NewMsgServiceRouter()
	msgs.SetInterfaceRegistry(registry)
	queries := baseapp.NewQueryServerTestHelper(ctx, registry)
	am.RegisterServices(module.NewConfigurator(cdc, msgs, queries))

	halt := &v2.MsgSetPrivacyHalt{Authority: authtypes.NewModuleAddress("gov").String(), Halted: true}
	handle := msgs.Handler(halt)
	require.NotNil(t, handle)
	require.Nil(t, msgs.Handler(&types.MsgDeposit{}))
	_, err := handle(ctx, halt)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	legacy := types.NewQueryClient(queries)
	_, err = legacy.CircuitConfig(ctx, &types.QueryCircuitConfigRequest{})
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
	hybrid := queries.HybridHandlerByRequestName("clairveil.privacy.v2.QueryAuditConfigurationRequest")
	require.Len(t, hybrid, 1)
	var config v2.QueryAuditConfigurationResponse
	err = hybrid[0](ctx, &v2.QueryAuditConfigurationRequest{}, &config)
	require.Equal(t, codes.FailedPrecondition, status.Code(err))

	t.Run("publication", func(t *testing.T) {
		dir := os.Getenv("CLAIRVEIL_P3_ARTIFACT_DIR")
		if dir == "" {
			t.Skip("set CLAIRVEIL_P3_ARTIFACT_DIR to the development bundle")
		}
		manifest, err := zk.LoadAuditFieldArtifactManifest(filepath.Join(dir, zk.ArtifactManifestFile))
		require.NoError(t, err)
		nonce := [32]byte{1}
		initialHeight := uint64(ctx.BlockHeight())
		network, err := auditfield.NetworkDigest(ctx.ChainID(), nonce)
		require.NoError(t, err)
		secret, err := privacycrypto.ImportAuditSecretKeyBE32(fixedFieldBytesFromUint64(23))
		require.NoError(t, err)
		key, err := privacycrypto.AuditKeyFromSecret(secret)
		require.NoError(t, err)
		pop, err := privacycrypto.CreateAuditPoP96(secret, network, 1, initialHeight-1)
		require.NoError(t, err)
		proof, err := pop.Bytes()
		require.NoError(t, err)
		initialKey := types.InitialAuditKeyV4{Epoch: 1, Suite: auditfield.AuditSuite, KeyID: key.IDBytes(), PublicKey: key.Point().Bytes(), PoP: proof}
		identity := manifest.CircuitSetIdentity
		cfg := keeper.AuditRuntimeConfig{
			RuntimeStore:     runtime.NewKVStoreService(keys[types.AuditRuntimeStoreKey]),
			PrincipalAdapter: struct{ keeper.AuditPrincipalAdapter }{}, ArtifactDir: dir, ExpectedIdentity: identity,
			ExpectedInitialAuditKey: initialKey, NetworkNonce: nonce, InitialHeight: initialHeight, Authority: halt.Authority,
		}
		// Seed the stores before racing readers against either host entry point.
		genesisKeeper := keeper.NewKeeper(types.ModuleCdc, service, paramtypes.Subspace{}, nil)
		require.NoError(t, genesisKeeper.ConfigureAuditRuntime(cfg))
		anchor, err := ComputeAuditGenesisAnchor(ctx.ChainID(), nonce[:], initialHeight)
		require.NoError(t, err)
		require.NoError(t, RunAuditGenesis(ctx, func(init sdk.Context) error {
			return genesisKeeper.InitializeFreshAudit(init, types.GenesisStateV4{
				FormatVersion: 4, Mode: "FRESH", NetworkNonce: nonce[:], InitialHeight: initialHeight, InitialAuditKey: initialKey,
				CircuitSetIdentity: identity, AssetRegistry: types.DefaultGenesis(identity).AssetRegistry, TreeCapacity: 1 << 32,
			}, anchor)
		}))

		failed := make(chan error, 1)
		go func() {
			var err error
			if path == "restore" {
				cfg.NetworkNonce, cfg.InitialHeight = [32]byte{}, 0
				err = host.RestoreAuditRuntime(ctx, cfg)
			} else {
				err = host.ConfigureAuditRuntime(cfg)
			}
			if err != nil {
				failed <- err
			}
		}()
		// The first successful query must observe publication through the keeper
		// alone. A completion channel on the success path would mask a race.
		timeout := time.NewTimer(10 * time.Second)
		defer timeout.Stop()
		for {
			var response v2.QueryAuditConfigurationResponse
			// Maroo marks EthCall/EstimateGas before checking precompile readiness.
			simulation := host.WithAuditAssetSimulation(ctx)
			err := hybrid[0](simulation, &v2.QueryAuditConfigurationRequest{}, &response)
			if err == nil {
				require.Equal(t, nonce[:], response.NetworkNonce)
				require.Equal(t, initialHeight, response.InitialHeight)
				break
			}
			require.Equal(t, codes.FailedPrecondition, status.Code(err))
			require.Equal(t, "privacy audit runtime is not initialized", status.Convert(err).Message())
			select {
			case err := <-failed:
				t.Fatal(err)
			case <-timeout.C:
				t.Fatal("audit runtime was not published")
			default:
			}
		}
		require.True(t, host.AuditRuntimeEnabled())
		_, err = handle(ctx, halt)
		require.NoError(t, err)
		circuits, err := legacy.CircuitConfig(ctx, &types.QueryCircuitConfigRequest{})
		require.NoError(t, err)
		require.Equal(t, identity, circuits.CircuitSetIdentity)
		require.NoError(t, hybrid[0](ctx, &v2.QueryAuditConfigurationRequest{}, &config))
		require.Equal(t, nonce[:], config.NetworkNonce)
		require.Equal(t, initialHeight, config.InitialHeight)
		var exported types.GenesisStateV4
		require.NoError(t, json.Unmarshal(am.ExportGenesis(ctx, cdc), &exported))
		require.Equal(t, nonce[:], exported.NetworkNonce)
		require.Equal(t, initialHeight, exported.InitialHeight)
		require.True(t, exported.PrivacyHalted)
	})
}
