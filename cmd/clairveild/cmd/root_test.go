package cmd

import (
	"cosmossdk.io/log/v2"
	"encoding/json"
	privacymodule "github.com/DELIGHT-LABS/clairveil/x/privacy"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/auditfield"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	privacyzk "github.com/DELIGHT-LABS/clairveil/x/privacy/zk"
	tmproto "github.com/cometbft/cometbft/proto/tendermint/types"
	dbm "github.com/cosmos/cosmos-db"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/spf13/viper"
	"math/big"
	"os"
	"path/filepath"
	"strings"

	"testing"

	"github.com/stretchr/testify/require"

	clairveiltypes "github.com/DELIGHT-LABS/clairveil/types"
)

func TestMain(m *testing.M) {
	clairveiltypes.SetConfig()
	os.Exit(m.Run())
}

func TestRootCommandIncludesReferenceChainCommands(t *testing.T) {
	rootCmd := NewRootCmd()

	for _, path := range [][]string{
		{"init"},
		{"keys"},
		{"start"},
		{"tx", "privacy"},
		{"tx", "gov", "vote"},
		{"tx", "upgrade", "software-upgrade"},
		{"tx", "upgrade", "cancel-software-upgrade"},
		{"tx", "vesting", "create-vesting-account"},
		{"query", "privacy"},
		{"query", "bank", "balances"},
		{"add-genesis-account"},
		{"gentx"},
		{"collect-gentxs"},
		{"validate"},
	} {
		_, _, err := rootCmd.Find(path)
		require.NoError(t, err, path)
	}
}

// Uses only external validator artifacts; no setup or proving runs here.
func TestNewPrivacyAppValidatesLoadedState(t *testing.T) {
	dir := os.Getenv("CLAIRVEIL_P3_ARTIFACT_DIR")
	if dir == "" {
		t.Skip("set CLAIRVEIL_P3_ARTIFACT_DIR to a current development bundle")
	}
	registry, err := privacyzk.NewArtifactRegistry(privacyzk.ArtifactRegistryConfig{ArtifactDir: dir, CircuitSetID: privacyzk.AuditFieldCircuitSetID, RuntimeEnvironment: privacyzk.ZKRuntimeEnvironmentDevelopment})
	require.NoError(t, err)
	identity, err := registry.LocalCircuitSetIdentity()
	require.NoError(t, err)
	const chainID = "audit-root-load-1"
	nonce := [32]byte{9}
	network, err := auditfield.NetworkDigest(chainID, nonce)
	require.NoError(t, err)
	initialKey := func(scalar int64) privacytypes.InitialAuditKeyV4 {
		secret, err := privacycrypto.ImportAuditSecretKeyBE32(big.NewInt(scalar).FillBytes(make([]byte, 32)))
		require.NoError(t, err)
		key, err := privacycrypto.AuditKeyFromSecret(secret)
		require.NoError(t, err)
		pop, err := privacycrypto.CreateAuditPoP96(secret, network, 1, 0)
		require.NoError(t, err)
		proof, err := pop.Bytes()
		require.NoError(t, err)
		id := key.ID()
		return privacytypes.InitialAuditKeyV4{Epoch: 1, Suite: auditfield.AuditSuite, KeyID: id[:], PublicKey: key.Point().Bytes(), PoP: proof}
	}
	config := auditNodeConfig{ChainID: chainID, NetworkNonce: nonce[:], InitialHeight: 1, InitialAuditKey: initialKey(23), CircuitSetIdentity: identity}
	options := func(c auditNodeConfig) *viper.Viper {
		path := filepath.Join(t.TempDir(), "audit-config.json")
		raw, err := json.Marshal(c)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, raw, 0600))
		opts := viper.New()
		opts.Set(auditConfigFlag, path)
		opts.Set(auditArtifactsFlag, dir)
		return opts
	}
	opts := options(config)
	for _, height := range []int64{-1, 0} {
		a, err := newPrivacyApp(log.NewNopLogger(), dbm.NewMemDB(), opts, height)
		require.NoError(t, err)
		require.NoError(t, a.Close())
	}
	for _, scenario := range []string{"valid", "different PoP", "identity", "key", "network", "missing metadata", "committed empty"} {
		t.Run(scenario, func(t *testing.T) {
			db := dbm.NewMemDB()
			original, err := newPrivacyApp(log.NewNopLogger(), db, opts, -1)
			require.NoError(t, err)
			ctx := original.NewUncachedContext(false, tmproto.Header{ChainID: chainID, Height: 1})
			genesis := privacytypes.GenesisStateV4{FormatVersion: 4, Mode: "FRESH", InitialHeight: 1, NetworkNonce: nonce[:], InitialAuditKey: config.InitialAuditKey, CircuitSetIdentity: identity, AssetRegistry: defaultAuditGenesisAssets(), TreeCapacity: 1 << 32}
			anchor, err := privacymodule.ComputeAuditGenesisAnchor(chainID, nonce[:], 1)
			require.NoError(t, err)
			require.NoError(t, privacymodule.RunAuditGenesis(ctx, func(init sdk.Context) error {
				switch scenario {
				case "identity":
					other := privacytypes.CloneCircuitSetIdentity(identity)
					other.Circuits[0].VerifyingKeySha256 = strings.Repeat("a", 64)
					return original.PrivacyKeeper.SetCircuitSetIdentity(init, other)
				case "missing metadata":
					return original.PrivacyKeeper.SetCircuitSetIdentity(init, identity)
				case "committed empty":
					return nil
				default:
					return original.PrivacyKeeper.InitializeFreshAudit(init, genesis, anchor)
				}
			}))
			if scenario != "committed empty" {
				require.Error(t, original.ValidateLoadedAuditState(), "version zero with partial or initialized state must not be fresh")
			}
			original.CommitMultiStore().Commit()
			reloadConfig := config
			if scenario == "different PoP" {
				reloadConfig.InitialAuditKey = initialKey(23)
			}
			if scenario == "key" {
				reloadConfig.InitialAuditKey = initialKey(29)
			}
			if scenario == "network" {
				reloadConfig.ChainID = "another-chain"
			}
			reloadOpts := options(reloadConfig)
			for _, height := range []int64{-1, 1} {
				restored, err := newPrivacyApp(log.NewNopLogger(), db, reloadOpts, height)
				if scenario == "valid" || scenario == "different PoP" {
					require.NoError(t, err)
					require.NotNil(t, restored)
				} else {
					require.Error(t, err)
					require.Nil(t, restored)
				}
			}
			require.NoError(t, original.Close())
		})
	}
}
