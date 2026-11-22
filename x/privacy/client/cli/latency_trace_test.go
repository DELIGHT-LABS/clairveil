//go:build unix

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	privacyprovider "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/provider"
	abci "github.com/cometbft/cometbft/abci/types"
	cmtbytes "github.com/cometbft/cometbft/libs/bytes"
	rpcclient "github.com/cometbft/cometbft/rpc/client"
	coretypes "github.com/cometbft/cometbft/rpc/core/types"
	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	sdkkeyring "github.com/cosmos/cosmos-sdk/crypto/keyring"
	sdk "github.com/cosmos/cosmos-sdk/types"
	moduletestutil "github.com/cosmos/cosmos-sdk/types/module/testutil"
	txtypes "github.com/cosmos/cosmos-sdk/types/tx"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func TestPrivacyLatencyFlowNoopsWithoutTraceFile(t *testing.T) {
	t.Setenv(privacyLatencyTraceFileEnv, "")

	flow, err := newPrivacyLatencyFlow("transfer_all_private")
	require.NoError(t, err)
	if flow != nil {
		t.Fatalf("expected nil latency flow when %s is unset", privacyLatencyTraceFileEnv)
	}
}

func TestPrivacyLatencyFlowWritesJSONLine(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Chmod(dir, 0o700))
	tracePath := filepath.Join(dir, "trace.jsonl")
	t.Setenv(privacyLatencyTraceFileEnv, tracePath)
	t.Setenv(privacyLatencyFlowIDEnv, "flow-1")
	t.Setenv(privacyLatencyModeEnv, "native")
	t.Setenv(privacyLatencyColdWarmEnv, "warm")

	flow, err := newPrivacyLatencyFlow("transfer_all_private")
	require.NoError(t, err)
	if flow == nil {
		t.Fatal("expected latency flow")
	}
	startedAt := time.Now().Add(-10 * time.Millisecond)
	flow.recordSubmit(startedAt, "ABC", nil)

	bz, err := os.ReadFile(tracePath)
	if err != nil {
		t.Fatalf("read trace: %v", err)
	}
	var event privacyLatencyTraceEvent
	if err := json.Unmarshal(bz, &event); err != nil {
		t.Fatalf("decode trace event: %v", err)
	}
	if event.FlowID != "flow-1" || event.FlowProfile != "transfer_all_private" || event.Phase != "submit" || event.TxHash != "ABC" {
		t.Fatalf("unexpected trace event: %+v", event)
	}
	if event.DurationMS <= 0 {
		t.Fatalf("expected positive duration, got %.3f", event.DurationMS)
	}
}

func TestPrivacyLatencyTraceFailurePropagation(t *testing.T) {
	t.Run("preflight", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.Chmod(dir, 0o755))
		t.Setenv(privacyLatencyTraceFileEnv, filepath.Join(dir, "trace.jsonl"))
		_, err := newPrivacyLatencyFlow("transfer")
		require.ErrorContains(t, err, "preflight")
	})
	t.Run("preflight rejects a directory path", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "logs")
		require.NoError(t, os.Mkdir(dir, 0o700))
		require.NoError(t, os.Chmod(dir, 0o700))
		t.Setenv(privacyLatencyTraceFileEnv, dir+string(os.PathSeparator))
		flow, err := newPrivacyLatencyFlow("transfer")
		require.ErrorContains(t, err, "preflight")
		require.ErrorContains(t, err, "directory separator")
		require.Nil(t, flow)
		require.NoFileExists(t, filepath.Join(dir, "logs"))
	})
	t.Run("first append error persists", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.Chmod(dir, 0o700))
		path := filepath.Join(dir, "trace.jsonl")
		t.Setenv(privacyLatencyTraceFileEnv, path)
		flow, err := newPrivacyLatencyFlow("transfer")
		require.NoError(t, err)
		require.NoError(t, os.Chmod(dir, 0o755))
		flow.recordSubmit(time.Now(), "", nil)
		firstErr := flow.appendErr
		require.ErrorContains(t, firstErr, "0700")

		// Recovering the directory must not erase the first failure or resume writes.
		require.NoError(t, os.Chmod(dir, 0o700))
		flow.recordPhase("later", time.Now(), nil)
		require.ErrorIs(t, flow.finish(nil), firstErr)
		require.ErrorIs(t, flow.finish(nil), firstErr)
		raw, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Empty(t, raw)
	})
}

// These RPC responses exercise the real SDK generation/confirmation flow;
// no network or chain execution is involved.
type latencyTestRPC struct {
	client.CometRPC
	broadcasts int
}

func (c *latencyTestRPC) BroadcastTxSync(context.Context, cmttypes.Tx) (*coretypes.ResultBroadcastTx, error) {
	c.broadcasts++
	return &coretypes.ResultBroadcastTx{Hash: []byte{0xAB}}, nil
}
func (c *latencyTestRPC) BroadcastTxAsync(ctx context.Context, tx cmttypes.Tx) (*coretypes.ResultBroadcastTx, error) {
	return c.BroadcastTxSync(ctx, tx)
}
func (c *latencyTestRPC) ABCIQueryWithOptions(_ context.Context, _ string, _ cmtbytes.HexBytes, _ rpcclient.ABCIQueryOptions) (*coretypes.ResultABCIQuery, error) {
	response := &txtypes.SimulateResponse{GasInfo: &sdk.GasInfo{GasUsed: 1}}
	raw, err := response.Marshal()
	return &coretypes.ResultABCIQuery{Response: abci.ResponseQuery{Value: raw}}, err
}

func TestPrivacyLatencyUsesActualSDKSubmission(t *testing.T) {
	for _, mode := range []string{"generate", "simulate", "aux", "cancel", "sync", "async", "prepare"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.Chmod(dir, 0o700))
			t.Setenv(privacyLatencyTraceFileEnv, filepath.Join(dir, "trace.jsonl"))
			flow, err := newPrivacyLatencyFlow("test")
			require.NoError(t, err)
			enc := moduletestutil.MakeTestEncodingConfig()
			banktypes.RegisterInterfaces(enc.InterfaceRegistry)
			ctx, address := newRootSeedQualificationClientContext(t, sdkkeyring.BackendMemory)
			from, err := sdk.AccAddressFromBech32(address)
			require.NoError(t, err)
			rpc := &latencyTestRPC{}
			var stdout, stderr bytes.Buffer
			ctx = ctx.WithTxConfig(enc.TxConfig).WithCodec(enc.Codec).WithInterfaceRegistry(enc.InterfaceRegistry).
				WithFromAddress(from).WithAccountRetriever(client.MockAccountRetriever{}).
				WithChainID("trace-test").WithOutput(&stdout).WithOutputFormat("json").
				WithClient(rpc).WithBroadcastMode(flags.BroadcastSync).WithSkipConfirmation(true)
			switch mode {
			case "generate":
				ctx = ctx.WithGenerateOnly(true)
			case "simulate":
				ctx = ctx.WithSimulation(true)
			case "aux":
				ctx = ctx.WithAux(true).WithSignModeStr(flags.SignModeDirectAux)
			case "cancel":
				ctx = ctx.WithSkipConfirmation(false)
				input, err := os.CreateTemp(dir, "stdin")
				require.NoError(t, err)
				_, err = input.WriteString("n\n")
				require.NoError(t, err)
				_, err = input.Seek(0, 0)
				require.NoError(t, err)
				previous := os.Stdin
				os.Stdin = input
				t.Cleanup(func() { os.Stdin = previous; input.Close() })
			case "async":
				ctx = ctx.WithBroadcastMode(flags.BroadcastAsync)
			}
			cmd := &cobra.Command{}
			flags.AddTxFlagsToCmd(cmd)
			broadcaster := privacyprovider.CosmosTxBroadcaster{ClientContext: flow.withBroadcastClient(ctx), Flags: cmd.Flags()}
			msg := banktypes.NewMsgSend(from, from, sdk.NewCoins(sdk.NewInt64Coin("uclair", 1)))
			var preparationResponse *sdk.TxResponse
			if mode == "prepare" {
				// The planner submits through BroadcastSDKMessage without a child flow.
				preparationResponse, err = broadcaster.BroadcastSDKMessage(context.Background(), msg)
				require.NoError(t, err)
				cmd.SetOut(&stdout)
				err = printCommandJSON(cmd, map[string]string{"payload": "prepared-withdraw", "txhash": preparationResponse.TxHash})
			} else {
				err = broadcaster.GenerateOrBroadcast(msg)
			}
			require.NoError(t, err)
			submitted := mode == "sync" || mode == "async" || mode == "prepare"
			require.Equal(t, submitted, rpc.broadcasts == 1)
			// A failed phase append after a nil SDK return must not imply submission.
			require.NoError(t, os.Chmod(dir, 0o755))
			if mode == "prepare" {
				flow.recordPhase("prepare", time.Now(), err)
			} else {
				flow.recordSubmit(time.Now(), "", err)
			}
			outputBeforeFinish := stdout.String()
			flow.finishCommand(&stderr, &err)
			if submitted {
				require.NoError(t, err)
				require.Contains(t, stderr.String(), "privacy latency trace failed")
				require.Equal(t, outputBeforeFinish, stdout.String())
				if mode == "prepare" {
					require.Zero(t, preparationResponse.Code)
					require.Equal(t, "AB", preparationResponse.TxHash)
					require.JSONEq(t, `{"payload":"prepared-withdraw","txhash":"AB"}`, stdout.String())
				} else {
					require.Contains(t, stdout.String(), `"txhash":"AB"`)
				}
			} else {
				require.ErrorContains(t, err, "privacy latency trace failed")
			}
		})
	}
}
