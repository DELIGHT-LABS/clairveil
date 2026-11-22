package cmd

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cosmossdk.io/log/v2"
	privacymodule "github.com/DELIGHT-LABS/clairveil/x/privacy"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/auditfield"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	privacyzk "github.com/DELIGHT-LABS/clairveil/x/privacy/zk"
	tmproto "github.com/cometbft/cometbft/proto/tendermint/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/server"
	svrcmd "github.com/cosmos/cosmos-sdk/server/cmd"
	serverconfig "github.com/cosmos/cosmos-sdk/server/config"
	"github.com/cosmos/cosmos-sdk/store/v2/rootmulti"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	genutiltypes "github.com/cosmos/cosmos-sdk/x/genutil/types"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"

	"github.com/DELIGHT-LABS/clairveil/app"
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

func TestStartMinGasPricesPrecedence(t *testing.T) {
	executable, err := os.Executable()
	require.NoError(t, err)
	envKey := strings.NewReplacer(".", "_", "-", "_").Replace(strings.ToUpper(filepath.Base(executable)) + "_MINIMUM_GAS_PRICES")
	for _, tc := range []struct {
		name, config, env, cli, want string
		cliSet, wantErr              bool
	}{
		{name: "generated defaults", want: "0uclair"},
		{name: "existing empty config", config: "empty", want: "0uclair"},
		{name: "config", config: "0.01uclair", want: "0.01uclair"},
		{name: "env over config", config: "0.01uclair", env: "0.02uclair", want: "0.02uclair"},
		{name: "cli over env and config", config: "0.01uclair", env: "0.02uclair", cli: "0.03uclair", want: "0.03uclair"},
		{name: "explicit zero", config: "0.01uclair", env: "0.02uclair", cli: "0uclair", want: "0uclair"},
		{name: "explicit empty", config: "0.01uclair", env: "0.02uclair", cliSet: true, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(envKey, tc.env)
			home := t.TempDir()
			if tc.config != "" {
				require.NoError(t, os.MkdirAll(filepath.Join(home, "config"), 0700))
				config := serverconfig.DefaultConfig()
				if tc.config != "empty" {
					config.MinGasPrices = tc.config
				}
				serverconfig.WriteConfigFile(filepath.Join(home, "config", "app.toml"), config)
			}
			root := NewRootCmd()
			root.SilenceUsage = true
			root.SilenceErrors = true
			start, _, err := root.Find([]string{"start"})
			require.NoError(t, err)
			require.False(t, start.Flags().Changed(server.FlagMinGasPrices))
			require.Equal(t, "0uclair", start.Flags().Lookup(server.FlagMinGasPrices).DefValue)
			// Keep the real pre-run/config merge, stopping before node startup.
			start.RunE = func(cmd *cobra.Command, _ []string) error {
				config, err := serverconfig.GetConfig(server.GetServerContextFromCmd(cmd).Viper)
				require.NoError(t, err)
				require.Equal(t, tc.want, config.MinGasPrices)
				return config.ValidateBasic()
			}
			args := []string{"start", "--home", home}
			if tc.cliSet || tc.cli != "" {
				args = append(args, "--"+server.FlagMinGasPrices, tc.cli)
			}
			root.SetArgs(args)
			err = root.ExecuteContext(svrcmd.CreateExecuteContext(context.Background()))
			if tc.wantErr {
				require.ErrorContains(t, err, "set min gas price in app.toml or flag or env variable")
			} else {
				require.NoError(t, err)
			}
		})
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
	t.Run("CLI init writes the CLAIR display metadata", func(t *testing.T) {
		home := t.TempDir()
		root := NewRootCmd()
		root.SetOut(io.Discard)
		root.SetErr(io.Discard)
		root.SetArgs([]string{"init", "reference", "--home", home, "--audit-config", opts.Get(auditConfigFlag).(string)})
		require.NoError(t, root.ExecuteContext(svrcmd.CreateExecuteContext(context.Background())))
		genesis, err := genutiltypes.AppGenesisFromFile(filepath.Join(home, "config", "genesis.json"))
		require.NoError(t, err)
		var state app.GenesisState
		require.NoError(t, json.Unmarshal(genesis.AppState, &state))
		var bank banktypes.GenesisState
		require.NoError(t, app.NewClientCodec().AppCodec.UnmarshalJSON(state[banktypes.ModuleName], &bank))
		require.Len(t, bank.DenomMetadata, 1)
		metadata := bank.DenomMetadata[0]
		require.Equal(t, clairveiltypes.DefaultDenom, metadata.Base)
		require.Equal(t, "clair", metadata.Display)
		require.Equal(t, "CLAIR", metadata.Symbol)
		require.Len(t, metadata.DenomUnits, 2)
		require.EqualValues(t, clairveiltypes.DefaultDenomPrecision, metadata.DenomUnits[1].Exponent)

		t.Run("CLI verifies the reserve checkpoint for a legacy sparse export", func(t *testing.T) {
			privacy, err := privacytypes.ParseFreshGenesisV4(state[privacytypes.ModuleName])
			require.NoError(t, err)
			privacy.State = privacytypes.DefaultGenesis(privacy.CircuitSetIdentity)
			privacy.RestartHeight, privacy.ActiveAuditEpoch = 2, 1
			anchor, err := privacymodule.ComputeAuditGenesisAnchor(chainID, privacy.NetworkNonce, 1)
			require.NoError(t, err)
			privacy.AuditKeyHistory = []*privacytypes.AuditKeyHistoryV4{{
				Epoch: 1, KeyID: config.InitialAuditKey.KeyID,
				Suite: config.InitialAuditKey.Suite, PublicKey: config.InitialAuditKey.PublicKey,
				PoP: config.InitialAuditKey.PoP, Origin: &privacytypes.AuditOriginV4{Kind: 3, Anchor: anchor[:]},
			}}
			require.NoError(t, privacy.Validate())
			state[privacytypes.ModuleName], err = json.Marshal(privacy)
			require.NoError(t, err)
			genesis.AppState, err = json.Marshal(state)
			require.NoError(t, err)
			genesis.InitialHeight = 2
			path := filepath.Join(home, "sparse-export.json")
			require.NoError(t, genesis.SaveAs(path))

			run := func(flags ...string) (string, error) {
				command := NewRootCmd()
				var output bytes.Buffer
				command.SetOut(&output)
				command.SetErr(io.Discard)
				command.SilenceUsage, command.SilenceErrors = true, true
				command.SetArgs(append([]string{"validate", path}, flags...))
				err := svrcmd.Execute(command, "CLAIRVEIL_TEST", home)
				return output.String(), err
			}
			_, err = run()
			require.ErrorContains(t, err, "requires a trusted reserve restore checkpoint")
			checkpoint, err := privacy.ReserveRestoreCheckpoint(chainID)
			require.NoError(t, err)
			pin := hex.EncodeToString(checkpoint[:])
			output, err := run("--print-reserve-checkpoint")
			require.NoError(t, err)
			require.True(t, strings.HasSuffix(strings.TrimSpace(output), pin))
			_, err = run("--trusted-reserve-checkpoint", pin)
			require.NoError(t, err)
		})
	})
	for _, height := range []int64{-1, 0} {
		a, err := newPrivacyApp(log.NewNopLogger(), dbm.NewMemDB(), opts, height)
		require.NoError(t, err)
		require.NoError(t, a.Close())
	}
	for _, tc := range []struct {
		name    string
		value   any
		wantErr bool
	}{
		{name: "unset"},
		{name: "empty", value: ""},
		{name: "whitespace only", value: " \t ", wantErr: true},
		{name: "zero", value: "0uclair"},
		{name: "positive", value: "0.025uclair"},
		{name: "invalid string", value: "invalid", wantErr: true},
		{name: "invalid type", value: 7, wantErr: true},
	} {
		t.Run("minimum gas prices/"+tc.name, func(t *testing.T) {
			gasOpts := options(config)
			if tc.value != nil {
				gasOpts.Set(server.FlagMinGasPrices, tc.value)
			}
			a, err := newPrivacyApp(log.NewNopLogger(), dbm.NewMemDB(), gasOpts, -1)
			if tc.wantErr {
				require.ErrorContains(t, err, "minimum gas prices")
				require.Nil(t, a)
				return
			}
			require.NoError(t, err)
			defer a.Close()
			value, _ := tc.value.(string)
			want, err := sdk.ParseDecCoins(value)
			require.NoError(t, err)
			ctx := a.GetContextForCheckTx(nil)
			require.True(t, ctx.IsCheckTx())
			require.Equal(t, want, ctx.MinGasPrices())
		})
	}
	for _, scenario := range []string{"valid", "different PoP", "identity", "key", "network", "missing metadata", "committed empty", "missing active", "invalid schedule"} {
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
			store := original.CommitMultiStore().(*rootmulti.Store).GetStoreByName(privacytypes.StoreKey).(storetypes.KVStore)
			switch scenario {
			case "missing active":
				store.Delete([]byte{0x18})
			case "invalid schedule":
				// An already active key cannot also have a future activation.
				store.Set(binary.BigEndian.AppendUint64([]byte{0x17}, 2), binary.BigEndian.AppendUint64(nil, 1))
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
