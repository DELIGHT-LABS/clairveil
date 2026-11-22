package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math/big"
	"testing"

	cmttypes "github.com/cometbft/cometbft/rpc/core/types"
	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	sdkkeyring "github.com/cosmos/cosmos-sdk/crypto/keyring"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func TestPrintTransferCommandSummary(t *testing.T) {
	cmd, out := newOutputTestCommand()

	printTransferCommandSummary(cmd, "clairs1recipient", "10uclair", "amount-to", "public", true, true, "clairveil-test-1", 2_000_000_000)

	require.Equal(
		t,
		"Shielded transfer\n- recipient: clairs1recipient\n- amount: 10uclair\n- user disclosure: amount-to / public\n- audit disclosure: enabled (chain-configured key)\n- sender self-view: true\n- auto dummy: true\n- chain id: clairveil-test-1\n- owner intent expires at unix: 2000000000\n",
		out.String(),
	)
}

func TestPrintWithdrawCommandSummary(t *testing.T) {
	cmd, out := newOutputTestCommand()

	printWithdrawCommandSummary(cmd, "Shielded withdraw", "clair1recipient", "7uclair", true, false, "clairveil-test-1", 2_000_000_000)

	require.Equal(
		t,
		"Shielded withdraw\n- recipient: clair1recipient\n- amount: 7uclair\n- auto plan: true\n- auto dummy: false\n- chain id: clairveil-test-1\n- spend intent expires at unix: 2000000000\n",
		out.String(),
	)
}

func TestPrintAutoDummyPreparationSummary(t *testing.T) {
	cmd, out := newOutputTestCommand()

	printAutoDummyPreparationSummary(cmd, "uclair")

	require.Equal(
		t,
		"Auto dummy note\n- denom: uclair\n- zero deposit: 0uclair to self\n- why: the current two-input transfer path needs a same-denom zero note to split one larger note\n",
		out.String(),
	)
}

func TestPrintPlannerSelfTransferSummary(t *testing.T) {
	cmd, out := newOutputTestCommand()

	printPlannerSelfTransferSummary(cmd, "7uclair", "clairs1self")

	require.Equal(
		t,
		"Planner self-transfer\n- amount: 7uclair\n- recipient: clairs1self\n- purpose: create one exact-match note for withdraw\n- mode: all-private self-transfer\n",
		out.String(),
	)
}

func TestTransferProgressOutputHelpers(t *testing.T) {
	cmd, out := newOutputTestCommand()

	printTransferScanStep(cmd, 2)
	printTransferBroadcastFinal(cmd, 2)
	printTransferBroadcastSelfMerge(cmd, 2, big.NewInt(15))
	printTransferComplete(cmd, 3, "tx-hash")
	printTransferWaitForBlock(cmd, 1, "tx-wait")

	require.Equal(
		t,
		"Step 2: scanning shielded wallet notes.\nStep 2: broadcasting the final transfer.\nStep 2: broadcasting a planner self-transfer for 15.\nStep 3: final transfer accepted (tx: tx-hash)\nStep 1: waiting for transaction confirmation of tx tx-wait\n",
		out.String(),
	)
}

func TestPrintCommandJSONWritesIndentedJSON(t *testing.T) {
	cmd, out := newOutputTestCommand()

	err := printCommandJSON(cmd, map[string]string{"hello": "world"})

	require.NoError(t, err)
	require.Equal(t, "{\n  \"hello\": \"world\"\n}\n", out.String())
}

func TestScanNotesWithOptionsRequiresFromAccount(t *testing.T) {
	_, err := scanNotesWithOptions(context.Background(), client.Context{}, nil, scanNotesOptions{})

	require.ErrorContains(t, err, "a transparent --from account is required to scan shielded notes")
}

func TestScanNotesSourcesPropagateCancellation(t *testing.T) {
	for _, load := range []func(client.Context, context.Context) ([]FoundNote, error){
		func(clientCtx client.Context, ctx context.Context) ([]FoundNote, error) {
			return (&withdrawExactMatchNoteSource{clientCtx: clientCtx}).LoadFoundNotes(ctx)
		},
		func(clientCtx client.Context, ctx context.Context) ([]FoundNote, error) {
			return (&transferRecursiveNoteSource{clientCtx: clientCtx}).LoadFoundNotes(ctx)
		},
	} {
		ctx, cancel := context.WithCancel(context.Background())
		rpc := &cancelingWalletRPC{cancel: cancel}
		clientCtx := client.Context{}.WithFromAddress(sdk.AccAddress{1}).WithClient(rpc)
		notes, err := load(clientCtx, ctx)
		cancel()
		require.ErrorIs(t, err, context.Canceled)
		require.Nil(t, notes)
		require.Same(t, ctx, rpc.received)
	}
}

type cancelingWalletRPC struct {
	client.CometRPC
	cancel   context.CancelFunc
	received context.Context
}

func (r *cancelingWalletRPC) Status(ctx context.Context) (*cmttypes.ResultStatus, error) {
	r.received = ctx
	r.cancel()
	return nil, ctx.Err()
}

func (r *cancelingWalletRPC) Genesis(context.Context) (*cmttypes.ResultGenesis, error) {
	panic("unexpected genesis query after canceled status")
}

func TestShowShieldedAddressOutputModes(t *testing.T) {
	clientCtx, fromAddress := newRootSeedQualificationClientContext(t, sdkkeyring.BackendTest)
	expectedShieldedAddress := deriveQualifiedShieldedAddress(t, clientCtx)

	t.Run("json", func(t *testing.T) {
		stdout, stderr := executeOutputCommand(t, CmdShowShieldedAddress(), clientCtx, nil)

		var summary shieldedAddressSummary
		require.NoError(t, json.Unmarshal([]byte(stdout), &summary))
		require.Equal(t, fromAddress, summary.FromAddress)
		require.Equal(t, expectedShieldedAddress, summary.Address)
		require.Equal(t, "transparent-keyring-root", summary.DerivedFrom)
		require.Contains(t, summary.Usage, "share this full shielded address")
		require.Empty(t, stderr)
	})

	t.Run("text", func(t *testing.T) {
		stdout, stderr := executeOutputCommand(t, CmdShowShieldedAddress(), clientCtx, []string{"--output", "text"})

		require.Contains(t, stdout, "Shielded address")
		require.Contains(t, stdout, "- address: "+expectedShieldedAddress)
		require.Empty(t, stderr)
	})
}

func TestShowViewingKeyOutputModes(t *testing.T) {
	clientCtx, fromAddress := newRootSeedQualificationClientContext(t, sdkkeyring.BackendTest)
	rootSeed, _, err := derivePrivacyRootSeed(clientCtx)
	require.NoError(t, err)

	viewScalar, viewPubKey, _, deriveErr := deriveViewKeys(rootSeed)

	require.NoError(t, deriveErr)
	expectedIncomingViewKeyHex := scalarToFixedHex(viewScalar)
	expectedViewPublicKeyHex := encodePointHex(viewPubKey)

	t.Run("json", func(t *testing.T) {
		stdout, stderr := executeOutputCommand(t, CmdShowViewingKey(), clientCtx, nil)

		var summary viewingKeySummary
		require.NoError(t, json.Unmarshal([]byte(stdout), &summary))
		require.Equal(t, fromAddress, summary.FromAddress)
		require.Equal(t, expectedIncomingViewKeyHex, summary.IncomingViewKeyHex)
		require.Equal(t, expectedViewPublicKeyHex, summary.ViewPublicKeyHex)
		require.Equal(t, "transparent-keyring-root", summary.DerivedFrom)
		require.Empty(t, stderr)
	})

	t.Run("text", func(t *testing.T) {
		stdout, stderr := executeOutputCommand(t, CmdShowViewingKey(), clientCtx, []string{"--output", "text"})

		require.Contains(t, stdout, "Viewing keys")
		require.Contains(t, stdout, "- incoming viewing key (hex): "+expectedIncomingViewKeyHex)
		require.Contains(t, stdout, "- view public key (hex): "+expectedViewPublicKeyHex)
		require.Empty(t, stderr)
	})
}

func TestShowDisclosurePubKeyOutputModes(t *testing.T) {
	clientCtx, fromAddress := newRootSeedQualificationClientContext(t, sdkkeyring.BackendTest)
	expectedPubKeyHex := deriveQualifiedDisclosurePubKey(t, clientCtx)

	t.Run("json-default", func(t *testing.T) {
		stdout, stderr := executeOutputCommand(t, CmdShowDisclosurePubKey(), clientCtx, nil)

		var summary disclosurePublicKeySummary
		require.NoError(t, json.Unmarshal([]byte(stdout), &summary))
		require.Equal(t, fromAddress, summary.FromAddress)
		require.Equal(t, expectedPubKeyHex, summary.PublicKeyHex)
		require.Equal(t, "transparent-keyring-root", summary.DerivedFrom)
		require.Empty(t, stderr)
	})

	t.Run("json-flag", func(t *testing.T) {
		stdout, stderr := executeOutputCommand(t, CmdShowDisclosurePubKey(), clientCtx, []string{"--output", "text", "--json"})

		var summary disclosurePublicKeySummary
		require.NoError(t, json.Unmarshal([]byte(stdout), &summary))
		require.Equal(t, expectedPubKeyHex, summary.PublicKeyHex)
		require.Empty(t, stderr)
	})

	t.Run("text", func(t *testing.T) {
		stdout, stderr := executeOutputCommand(t, CmdShowDisclosurePubKey(), clientCtx, []string{"--output", "text"})

		require.Contains(t, stdout, "Disclosure public key")
		require.Contains(t, stdout, "- public key (hex): "+expectedPubKeyHex)
		require.Contains(t, stdout, "- transparent account: "+fromAddress)
		require.Empty(t, stderr)
	})
}

func newOutputTestCommand() (*cobra.Command, *bytes.Buffer) {
	out := new(bytes.Buffer)
	cmd := &cobra.Command{}
	cmd.SetOut(out)
	cmd.SetErr(out)
	return cmd, out
}

func executeOutputCommand(t *testing.T, cmd *cobra.Command, clientCtx client.Context, args []string) (string, string) {
	t.Helper()

	stdout := new(bytes.Buffer)
	stderr := new(bytes.Buffer)
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	cmd.SetContext(context.Background())

	require.NoError(t, client.SetCmdClientContext(cmd, clientCtx))
	if args == nil {
		args = []string{"--output", "json"}
	}
	cmd.SetArgs(args)

	err := cmd.Execute()
	require.NoError(t, err)

	return stdout.String(), stderr.String()
}

func TestPrintCommandJSONPropagatesOutputFailure(t *testing.T) {
	cmd, _ := newOutputTestCommand()
	cmd.SetOut(closedOutputWriter{})
	value := map[string]string{"status": "test"}
	require.ErrorIs(t, printCommandJSON(cmd, value), io.ErrClosedPipe)
	err := printSubmittedCommandJSON(cmd, "ABCD", value)
	require.ErrorIs(t, err, io.ErrClosedPipe)
	require.ErrorContains(t, err, "tx ABCD was submitted")
}

type closedOutputWriter struct{}

func (closedOutputWriter) Write([]byte) (int, error) {
	return 0, io.ErrClosedPipe
}

func TestPrintBatchTransferSubmissionReportsCheckTxStatus(t *testing.T) {
	for _, mode := range []string{flags.BroadcastSync, flags.BroadcastAsync} {
		t.Run(mode, func(t *testing.T) {
			cmd := CmdBroadcastBatchTransfer()
			var stdout bytes.Buffer
			cmd.SetOut(&stdout)
			require.NoError(t, cmd.ParseFlags([]string{"--output=json"}))
			output := batchTransferCommandOutput{InputCount: 2, OutputCount: 3}
			rejected := &sdk.TxResponse{TxHash: "ABCD", Code: 7, RawLog: "check rejected"}
			err := printBatchTransferSubmission(cmd, mode, rejected, output)
			require.ErrorContains(t, err, "ABCD rejected with code 7: check rejected")
			var rejectedOutput batchTransferCommandOutput
			require.NoError(t, json.Unmarshal(stdout.Bytes(), &rejectedOutput))
			require.Equal(t, uint32(7), rejectedOutput.Code)
			require.Equal(t, "rejected", rejectedOutput.Status)
			stdout.Reset()

			require.NoError(t, printBatchTransferSubmission(cmd, mode, &sdk.TxResponse{TxHash: "ABCD"}, output))
			require.NoError(t, json.Unmarshal(stdout.Bytes(), &output))
			require.Zero(t, output.Height)
			require.Equal(t, "ABCD", output.TxHash)
			if mode == flags.BroadcastSync {
				require.Equal(t, "check_tx_accepted", output.Status)
			} else {
				require.Equal(t, "submitted_async", output.Status)
			}
		})
	}
}
