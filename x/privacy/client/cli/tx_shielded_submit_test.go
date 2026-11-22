package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	cmtbytes "github.com/cometbft/cometbft/libs/bytes"
	"github.com/cometbft/cometbft/p2p"
	rpcclient "github.com/cometbft/cometbft/rpc/client"
	coretypes "github.com/cometbft/cometbft/rpc/core/types"
	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/consensys/gnark-crypto/ecc"
	"github.com/consensys/gnark/backend/groth16"
	"github.com/consensys/gnark/frontend"
	"github.com/consensys/gnark/frontend/cs/r1cs"
	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/crypto/hd"
	sdkkeyring "github.com/cosmos/cosmos-sdk/crypto/keyring"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	moduletestutil "github.com/cosmos/cosmos-sdk/types/module/testutil"
	txtypes "github.com/cosmos/cosmos-sdk/types/tx"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	"github.com/cosmos/gogoproto/proto"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"

	privacyprovider "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/provider"
	privacyscan "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/scan"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	privacyv2 "github.com/DELIGHT-LABS/clairveil/x/privacy/types/v2"
	privacyzk "github.com/DELIGHT-LABS/clairveil/x/privacy/zk"
)

func TestShieldedTransferStepSigningAndSubmission(t *testing.T) {
	for _, tc := range []struct {
		name        string
		args        []string
		input       string
		signs       int
		broadcasts  int
		simulations int
	}{
		{name: "generate", args: []string{"--generate-only"}},
		{name: "simulate", args: []string{"--dry-run"}, simulations: 1},
		{name: "cancel", input: "n\n"},
		{name: "confirm", input: "y\n", signs: 1, broadcasts: 1},
		{name: "yes", args: []string{"--yes"}, signs: 1, broadcasts: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, rpc, signer := newShieldedSubmissionTestContext(t)
			ctx = ctx.WithInput(strings.NewReader(tc.input))
			cmd := CmdTransfer()
			var stdout, stderr bytes.Buffer
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			cmd.SilenceUsage = true
			cmd.SetContext(context.Background())
			require.NoError(t, client.SetCmdClientContext(cmd, ctx))
			args := append([]string{"--gas", "200000", "--fees", "3uclair"}, tc.args...)
			if tc.name == "simulate" {
				args = append(args, "--from", ctx.GetFromAddress().String())
			}
			require.NoError(t, cmd.ParseFlags(args))
			clientCtx, err := getShieldedTxContext(cmd)
			require.NoError(t, err)

			msg := &privacyv2.MsgTransfer{Creator: ctx.GetFromAddress().String(), ExpiresAtUnix: time.Now().Add(time.Hour).Unix()}
			executor := &auditTransferStepExecutor{cmd: cmd, clientCtx: clientCtx}
			_, err = executor.submitTransferStep("shielded transfer", msg, true)
			if tc.name == "cancel" {
				require.ErrorIs(t, err, errShieldedTxCanceled)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tc.signs, signer.txSigns)
			require.Len(t, rpc.broadcasts, tc.broadcasts)
			require.Equal(t, tc.simulations, rpc.simulations)
			switch tc.name {
			case "generate":
				tx, err := ctx.TxConfig.TxJSONDecoder()(stdout.Bytes())
				require.NoError(t, err)
				require.Equal(t, []sdk.Msg{msg}, tx.GetMsgs())
				require.Empty(t, rpc.broadcasts)
			case "cancel", "confirm":
				lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
				require.GreaterOrEqual(t, len(lines), 2)
				require.Equal(t, "shielded transfer", lines[0])
				require.Contains(t, lines[1], `"gas_limit":"200000"`)
				require.Contains(t, lines[1], `"amount":"3"`)
			}
			if tc.broadcasts > 0 {
				tx, err := ctx.TxConfig.TxDecoder()(rpc.broadcasts[0])
				require.NoError(t, err)
				require.Equal(t, []sdk.Msg{msg}, tx.GetMsgs())
			}
		})
	}
}

func TestShieldedTransferStepRetainsUnknownSubmissionHash(t *testing.T) {
	ctx, rpc, signer := newShieldedSubmissionTestContext(t)
	rpc.broadcastErr = context.DeadlineExceeded
	ctx = ctx.WithSkipConfirmation(true)
	cmd := CmdTransfer()
	cmd.SetContext(context.Background())
	require.NoError(t, cmd.ParseFlags([]string{"--gas=200000"}))
	executor := &auditTransferStepExecutor{cmd: cmd, clientCtx: ctx, preparation: &shieldedPreparation{}}
	msg := &privacyv2.MsgTransfer{Creator: ctx.GetFromAddress().String()}

	_, err := executor.submitTransferStep("planner self-merge", msg, false)
	var unknown *privacyprovider.CosmosBroadcastOutcomeUnknownError
	require.ErrorAs(t, err, &unknown)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Equal(t, 1, signer.txSigns)
	require.Len(t, rpc.broadcasts, 1)
	require.Equal(t, fmt.Sprintf("%X", rpc.broadcasts[0].Hash()), unknown.TxHash)
	require.ErrorContains(t, err, "planner self-merge: broadcast outcome unknown for tx "+unknown.TxHash)
	require.Nil(t, executor.lastResponse)
}

func TestShieldedDryRunRestoresLocalKeyForProof(t *testing.T) {
	ctx, _, _ := newShieldedSubmissionTestContext(t)
	ctx = ctx.WithKeyringDir(t.TempDir())
	local, err := client.NewKeyringFromBackend(ctx, sdkkeyring.BackendTest)
	require.NoError(t, err)
	record, err := local.NewAccount(rootSeedQualificationKeyName, rootSeedQualificationMnemonic, "", sdk.FullFundraiserPath, hd.Secp256k1)
	require.NoError(t, err)
	from, err := record.GetAddress()
	require.NoError(t, err)

	cmd := CmdTransfer()
	cmd.SetContext(context.Background())
	require.NoError(t, client.SetCmdClientContext(cmd, ctx))
	require.NoError(t, cmd.ParseFlags([]string{"--dry-run", "--from", from.String(), "--keyring-backend=test"}))
	clientCtx, err := getShieldedTxContext(cmd)
	require.NoError(t, err)
	require.True(t, clientCtx.Simulate)
	require.Equal(t, from, clientCtx.GetFromAddress())
	require.Equal(t, record.Name, clientCtx.GetFromName())
	_, _, _, err = getExplicitKeys(clientCtx)
	require.NoError(t, err)
}

func TestShieldedPreparationConfirmationStopsSubsequentSubmission(t *testing.T) {
	for _, tc := range []struct {
		name         string
		in           string
		submissions  int
		preparations int
		wantErr      error
		withdraw     bool
		rpcFailure   bool
	}{
		{name: "reject first preparation", in: "n\ny\ny\n"},
		{name: "reject following merge", in: "y\nn\ny\n", submissions: 1, preparations: 1, wantErr: errShieldedTxCanceled},
		{name: "reject final transfer", in: "y\ny\nn\n", submissions: 2, preparations: 2, wantErr: errShieldedTxCanceled},
		{name: "final transfer RPC failure", in: "y\ny\ny\n", submissions: 3, preparations: 2, wantErr: context.DeadlineExceeded, rpcFailure: true},
		{name: "confirm all", in: "y\ny\ny\n", submissions: 3, preparations: 2},
		{name: "reject final withdraw after exact match", in: "y\nn\n", submissions: 1, preparations: 1, wantErr: errShieldedTxCanceled, withdraw: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, rpc, signer := newShieldedSubmissionTestContext(t)
			ctx = ctx.WithInput(strings.NewReader(tc.in))
			cmd := CmdTransfer()
			args := []string{"--gas=200000", "--output=json", "unused-recipient", "1uclair"}
			from := ctx.GetFromAddress().String()
			messages := []sdk.Msg{
				&privacyv2.MsgDeposit{Creator: from, Amount: "0uclair"},
				&privacyv2.MsgTransfer{Creator: from, Root: []byte{1}},
				&privacyv2.MsgTransfer{Creator: from, Root: []byte{2}},
			}
			if tc.withdraw {
				cmd = CmdWithdraw()
				args = []string{"--gas=200000", "--output=json", "1uclair"}
				messages = []sdk.Msg{
					&privacyv2.MsgTransfer{Creator: from, Root: []byte{1}},
					&privacyv2.MsgWithdraw{Creator: from, Amount: "1uclair"},
				}
			}

			var stdout, stderr bytes.Buffer
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			cmd.SilenceUsage = true
			cmd.SetArgs(args)
			var preparation shieldedPreparation
			executor := &auditTransferStepExecutor{
				cmd: cmd, clientCtx: ctx, preparation: &preparation, finalIsPreparation: tc.withdraw,
			}
			// Exercise the submission path with messages supplied at the proof boundary.
			cmd.RunE = func(cmd *cobra.Command, _ []string) error {
				for i, msg := range messages {
					final := i == len(messages)-1
					if final && tc.rpcFailure {
						rpc.broadcastErr = context.DeadlineExceeded
					}

					var err error
					switch {
					case !tc.withdraw && i == 0:
						_, err = broadcastShieldedTx(cmd, ctx, "dummy deposit", msg, true, &preparation)
					case tc.withdraw && final:
						_, err = broadcastConfirmedShieldedTx(cmd, ctx, "final withdraw", msg, false)
					default:
						_, err = executor.submitTransferStep("transfer step", msg, final || tc.withdraw)
					}
					if err != nil {
						return preparation.reportIncomplete(cmd, "final transaction", err)
					}
				}
				return nil
			}

			err := cmd.Execute()
			require.Equal(t, tc.submissions, signer.txSigns)
			require.Len(t, rpc.broadcasts, tc.submissions)
			require.Len(t, preparation.txHashes, tc.preparations)
			if tc.wantErr == nil {
				require.NoError(t, err)
				if tc.submissions == 0 {
					require.Contains(t, stderr.String(), errShieldedTxCanceled.Error())
				}
			} else {
				require.ErrorIs(t, err, tc.wantErr)
				require.ErrorContains(t, err, "final transaction incomplete")
				hashes := strings.Join(preparation.txHashes, ", ")
				require.ErrorContains(t, err, hashes)
				require.Contains(t, stderr.String(), hashes)
				if tc.rpcFailure {
					require.ErrorContains(t, err, fmt.Sprintf("%X", rpc.broadcasts[2].Hash()))
				}
			}
			require.Empty(t, stdout.String())
			const warning = "This confirmation applies only to the one transaction shown.\n" +
				"A single planner run can submit up to 12 transactions, one per step. For the transfer command, that includes the final transfer.\n" +
				"For an automatic withdrawal, the limit covers preparation only. The final withdrawal is a separate transaction.\n" +
				"Each later transaction requires separate confirmation. Each transaction may incur its own fee."
			require.Contains(t, stderr.String(), warning+"\n{")
			require.Equal(t, 1, strings.Count(stderr.String(), warning))
			for i, hash := range preparation.txHashes {
				require.Equal(t, fmt.Sprintf("%X", rpc.broadcasts[i].Hash()), hash)
			}
			for i, raw := range rpc.broadcasts {
				tx, err := ctx.TxConfig.TxDecoder()(raw)
				require.NoError(t, err)
				require.Equal(t, []sdk.Msg{messages[i]}, tx.GetMsgs())
			}
		})
	}
}

func TestShieldedCommandsRoutePreparationBeforeSubmission(t *testing.T) {
	dir := t.TempDir()
	// A small fixture VK lets the real CLI read a valid registry. The tests
	// stop before asking the prover to use the transaction circuits.
	r1cs, err := frontend.Compile(ecc.BN254.ScalarField(), r1cs.NewBuilder, &shieldedTestCircuit{})
	require.NoError(t, err)
	_, vk, err := groth16.Setup(r1cs)
	require.NoError(t, err)
	var vkBytes bytes.Buffer
	_, err = vk.WriteTo(&vkBytes)
	require.NoError(t, err)
	checksums := make(map[string]string)
	for _, descriptor := range privacyzk.AuditFieldArtifactDescriptors() {
		checksums[descriptor.ChecksumEnv] = strings.Repeat("a", 64)
		if descriptor.ArtifactType == "verifying_key" {
			require.NoError(t, os.WriteFile(filepath.Join(dir, descriptor.Filename), vkBytes.Bytes(), 0o600))
			checksums[descriptor.ChecksumEnv] = fmt.Sprintf("%x", sha256.Sum256(vkBytes.Bytes()))
		}
	}
	manifest, err := privacyzk.AuditFieldManifestFromChecksums(dir, "", checksums)
	require.NoError(t, err)
	raw, err := json.Marshal(manifest)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, privacyzk.ArtifactManifestFile), raw, 0o600))
	t.Setenv(privacyzk.ZKArtifactDirEnv, dir)

	for _, tc := range []struct {
		name       string
		command    string
		flags      []string
		amounts    []int64
		wantError  string
		auditReads int
	}{
		{name: "generate needs dummy", command: "transfer", flags: []string{"--generate-only"}, amounts: []int64{15}, wantError: "automatic dummy deposit"},
		{name: "simulate needs merge", command: "transfer", flags: []string{"--dry-run"}, amounts: []int64{2, 3, 9}, wantError: "planner self-merge"},
		{name: "generate withdraw needs exact note", command: "withdraw", flags: []string{"--generate-only"}, amounts: []int64{9, 5}, wantError: "withdraw auto-planning requires a separate on-chain transaction"},
		{name: "simulate prepare-withdraw needs exact note", command: "prepare-withdraw", flags: []string{"--dry-run"}, amounts: []int64{9, 5}, wantError: "withdraw auto-planning requires a separate on-chain transaction"},
		{name: "ordinary withdraw plans with caller expiry", command: "withdraw", amounts: []int64{9, 5}, wantError: "reached preparation audit query", auditReads: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, rpc, signer := newShieldedSubmissionTestContext(t)
			ctx = ctx.WithHomeDir(t.TempDir())
			identity, err := resolveTransferExecutionIdentity(ctx)
			require.NoError(t, err)
			recipient := deriveQualifiedShieldedAddress(t, ctx)
			addr := ctx.GetFromAddress().String()
			provider := privacyprovider.NewScanQueryProvider(rpc, privacytypes.NewQueryClient(ctx))
			network, err := provider.WalletNetwork(context.Background(), ctx.ChainID)
			require.NoError(t, err)
			rpc.scanTip = &privacytypes.PrivacyScanCursorV1{
				Height: shieldedTestBlockHeight, GlobalSequence: uint64(len(tc.amounts)),
			}
			wallet := &privacyscan.LocalWalletData{
				Network: network.Identity, LastHeight: rpc.scanTip.Height, LastSequence: rpc.scanTip.GlobalSequence,
			}
			for i, amount := range tc.amounts {
				note := testSecretNoteFixture(privacytypes.Note{
					ReceiverSpendPubKeyX: identity.spendPubKey.X.BigInt(new(big.Int)),
					ReceiverSpendPubKeyY: identity.spendPubKey.Y.BigInt(new(big.Int)),
					ReceiverViewPubKeyX:  identity.viewPubKey.X.BigInt(new(big.Int)),
					ReceiverViewPubKeyY:  identity.viewPubKey.Y.BigInt(new(big.Int)),
					Amount:               big.NewInt(amount),
					AssetID:              privacytypes.ComputeAssetIDV1("uclair"),
					Randomness:           big.NewInt(int64(i) + 1),
				})
				txHash := sha256.Sum256(fmt.Appendf(nil, "shielded-wallet-note-%d", i))
				found, err := privacyscan.BuildSecretFoundNote(&note, &coretypes.ResultTx{Hash: txHash[:], Height: wallet.LastHeight})
				require.NoError(t, err)
				found.GlobalSequence = uint64(i) + 1
				wallet.Notes = append(wallet.Notes, found)
			}
			walletPath := privacyscan.NetworkWalletFilePath(ctx.HomeDir, addr, network.Identity)
			require.NoError(t, privacyscan.SaveLocalWalletFile(walletPath, wallet))

			cmd := CmdTransfer()
			args := []string{recipient, "13uclair"}
			switch tc.command {
			case "withdraw":
				cmd = CmdWithdraw()
				args = []string{"10uclair"}
			case "prepare-withdraw":
				cmd = CmdPrepareWithdraw()
				args = []string{"10uclair"}
			}
			if len(tc.flags) != 0 && tc.flags[0] == "--dry-run" {
				args = append(args, "--from", addr)
			}
			var stdout, stderr bytes.Buffer
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			cmd.SilenceUsage = true
			cmd.SetContext(context.Background())
			require.NoError(t, client.SetCmdClientContext(cmd, ctx))
			cmd.SetArgs(append(args, tc.flags...))
			require.ErrorContains(t, cmd.Execute(), tc.wantError)
			require.Equal(t, tc.auditReads, rpc.auditReads)
			require.Zero(t, signer.txSigns)
			require.Empty(t, rpc.broadcasts)
			require.Zero(t, rpc.simulations)
			if tc.auditReads != 0 {
				require.Contains(t, stderr.String(), "Planner self-transfer")
				require.Contains(t, stderr.String(), "- amount: 10uclair")
			}
		})
	}
}

type shieldedTestCircuit struct {
	Public [23]frontend.Variable `gnark:",public"`
	Secret frontend.Variable
}

func (c *shieldedTestCircuit) Define(api frontend.API) error {
	for _, public := range c.Public {
		api.AssertIsEqual(api.Mul(c.Secret, c.Secret), public)
	}
	return nil
}

func newShieldedSubmissionTestContext(t *testing.T) (client.Context, *shieldedTestRPC, *shieldedTestKeyring) {
	t.Helper()
	enc := moduletestutil.MakeTestEncodingConfig()
	privacyv2.RegisterInterfaces(enc.InterfaceRegistry)
	ctx, address := newRootSeedQualificationClientContext(t, sdkkeyring.BackendMemory)
	from, err := sdk.AccAddressFromBech32(address)
	require.NoError(t, err)
	signer := &shieldedTestKeyring{Keyring: ctx.Keyring}
	genesis := &cmttypes.GenesisDoc{
		ChainID: "shielded-test", GenesisTime: time.Unix(1, 0).UTC(), AppState: json.RawMessage(`{}`),
	}
	require.NoError(t, genesis.ValidateAndComplete())
	rpc := &shieldedTestRPC{genesis: genesis}
	return ctx.WithFromAddress(from).WithKeyring(signer).WithClient(rpc).
		WithAccountRetriever(client.MockAccountRetriever{ReturnAccNum: 7, ReturnAccSeq: 8}).
		WithChainID(genesis.ChainID).WithBroadcastMode(flags.BroadcastSync).
		WithTxConfig(enc.TxConfig).WithCodec(enc.Codec).WithInterfaceRegistry(enc.InterfaceRegistry), rpc, signer
}

type shieldedTestKeyring struct {
	sdkkeyring.Keyring
	txSigns int
}

func (k *shieldedTestKeyring) Sign(name string, msg []byte, mode signing.SignMode) ([]byte, cryptotypes.PubKey, error) {
	k.txSigns++
	return k.Keyring.Sign(name, msg, mode)
}

const shieldedTestBlockHeight = 10

type shieldedTestRPC struct {
	client.CometRPC
	genesis      *cmttypes.GenesisDoc
	scanTip      *privacytypes.PrivacyScanCursorV1
	broadcasts   []cmttypes.Tx
	broadcastErr error
	simulations  int
	auditReads   int
}

func (r *shieldedTestRPC) BroadcastTxSync(_ context.Context, tx cmttypes.Tx) (*coretypes.ResultBroadcastTx, error) {
	r.broadcasts = append(r.broadcasts, tx)
	if r.broadcastErr != nil {
		return nil, r.broadcastErr
	}
	return &coretypes.ResultBroadcastTx{Hash: tx.Hash()}, nil
}

func (r *shieldedTestRPC) Status(context.Context) (*coretypes.ResultStatus, error) {
	return &coretypes.ResultStatus{
		NodeInfo: p2p.DefaultNodeInfo{Network: r.genesis.ChainID},
		SyncInfo: coretypes.SyncInfo{LatestBlockHeight: shieldedTestBlockHeight},
	}, nil
}

func (r *shieldedTestRPC) Genesis(context.Context) (*coretypes.ResultGenesis, error) {
	return &coretypes.ResultGenesis{Genesis: r.genesis}, nil
}

func (r *shieldedTestRPC) ABCIQueryWithOptions(_ context.Context, path string, data cmtbytes.HexBytes, _ rpcclient.ABCIQueryOptions) (*coretypes.ResultABCIQuery, error) {
	var response proto.Message
	switch {
	case path == "/cosmos.tx.v1beta1.Service/Simulate":
		r.simulations++
		response = &txtypes.SimulateResponse{GasInfo: &sdk.GasInfo{GasUsed: 100}}
	case strings.HasSuffix(path, "/PrivacyScan"):
		var request privacytypes.QueryPrivacyScanRequest
		if err := proto.Unmarshal(data, &request); err != nil {
			return nil, err
		}
		if r.scanTip == nil || !proto.Equal(request.After, r.scanTip) {
			return nil, fmt.Errorf("unexpected wallet scan cursor %v", request.After)
		}
		response = &privacytypes.QueryPrivacyScanResponse{NextCursor: r.scanTip, ScanSchemaVersion: privacytypes.PrivacyScanSchemaVersionV2}
	case strings.HasSuffix(path, "/CheckNullifiers"):
		var request privacytypes.QueryCheckNullifiersRequest
		if err := proto.Unmarshal(data, &request); err != nil {
			return nil, err
		}
		nullifiers := &privacytypes.QueryCheckNullifiersResponse{}
		for _, nullifier := range request.Nullifiers {
			nullifiers.Statuses = append(nullifiers.Statuses, &privacytypes.QueryNullifierStatus{Nullifier: nullifier})
		}
		response = nullifiers
	case strings.HasSuffix(path, "/AuditConfiguration"):
		r.auditReads++
		return nil, errors.New("reached preparation audit query")
	default:
		return nil, errors.New("unexpected query " + path)
	}
	raw, err := proto.Marshal(response)
	return &coretypes.ResultABCIQuery{Response: abci.ResponseQuery{Value: raw}}, err
}
