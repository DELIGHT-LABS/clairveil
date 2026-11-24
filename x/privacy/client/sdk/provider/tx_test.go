package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	sdkmath "cosmossdk.io/math"
	abci "github.com/cometbft/cometbft/abci/types"
	cmtbytes "github.com/cometbft/cometbft/libs/bytes"
	"github.com/cometbft/cometbft/mempool"
	rpcclient "github.com/cometbft/cometbft/rpc/client"
	coretypes "github.com/cometbft/cometbft/rpc/core/types"
	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/stretchr/testify/require"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	moduletestutil "github.com/cosmos/cosmos-sdk/types/module/testutil"
	txtypes "github.com/cosmos/cosmos-sdk/types/tx"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

func TestCosmosTxBroadcasterPrepareFactoryRequiresFlags(t *testing.T) {
	broadcaster := CosmosTxBroadcaster{}

	_, err := broadcaster.PrepareFactory(testProviderMsg())
	require.ErrorContains(t, err, "tx flags are required to prepare a tx factory")
}

func TestCosmosTxBroadcasterGenerateOrBroadcastRequiresMessages(t *testing.T) {
	broadcaster := CosmosTxBroadcaster{
		Flags: pflag.NewFlagSet("test", pflag.ContinueOnError),
	}

	err := broadcaster.GenerateOrBroadcast()
	require.ErrorContains(t, err, "at least one sdk message is required to generate or broadcast a tx")
}

func TestCosmosTxBroadcasterGenerateOrBroadcastRequiresFlags(t *testing.T) {
	broadcaster := CosmosTxBroadcaster{}

	err := broadcaster.GenerateOrBroadcast(testProviderMsg())
	require.ErrorContains(t, err, "tx flags are required to generate or broadcast a tx")
}

func TestCosmosTxBroadcasterPrepareFactoryRequiresTxConfig(t *testing.T) {
	broadcaster := CosmosTxBroadcaster{
		Flags: pflag.NewFlagSet("test", pflag.ContinueOnError),
	}

	_, err := broadcaster.PrepareFactory(testProviderMsg())
	require.ErrorContains(t, err, "tx config is required to prepare a tx factory")
}

func TestCosmosTxBroadcasterPrepareFactoryRequiresAccountRetriever(t *testing.T) {
	encodingConfig := moduletestutil.MakeTestEncodingConfig()
	broadcaster := CosmosTxBroadcaster{
		ClientContext: client.Context{}.WithTxConfig(encodingConfig.TxConfig),
		Flags:         pflag.NewFlagSet("test", pflag.ContinueOnError),
	}

	_, err := broadcaster.PrepareFactory(testProviderMsg())
	require.ErrorContains(t, err, "account retriever is required to prepare a tx factory")
}

func TestCosmosTxBroadcasterPrepareFactoryRequiresFromAddress(t *testing.T) {
	encodingConfig := moduletestutil.MakeTestEncodingConfig()
	broadcaster := CosmosTxBroadcaster{
		ClientContext: client.Context{}.
			WithTxConfig(encodingConfig.TxConfig).
			WithAccountRetriever(client.MockAccountRetriever{}),
		Flags: pflag.NewFlagSet("test", pflag.ContinueOnError),
	}

	_, err := broadcaster.PrepareFactory(testProviderMsg())
	require.ErrorContains(t, err, "from address is required to prepare a tx factory")
}

func TestCosmosTxBroadcasterPrepareFactoryRequiresFromName(t *testing.T) {
	encodingConfig := moduletestutil.MakeTestEncodingConfig()
	broadcaster := CosmosTxBroadcaster{
		ClientContext: client.Context{}.
			WithTxConfig(encodingConfig.TxConfig).
			WithAccountRetriever(client.MockAccountRetriever{}).
			WithFromAddress(sdk.AccAddress(make([]byte, 20))),
		Flags: pflag.NewFlagSet("test", pflag.ContinueOnError),
	}

	_, err := broadcaster.PrepareFactory(testProviderMsg())
	require.ErrorContains(t, err, "from name is required to sign the tx")
}

func testProviderMsg() sdk.Msg {
	from := sdk.AccAddress(make([]byte, 20))
	to := sdk.AccAddress(make([]byte, 20))
	return banktypes.NewMsgSend(from, to, sdk.NewCoins(sdk.NewCoin("uclair", sdkmath.OneInt())))
}

func TestCosmosTxBroadcasterPrepareFactoryHonorsGas(t *testing.T) {
	for _, tc := range []struct {
		name        string
		args        []string
		gas         uint64
		simulations int
	}{
		{name: "explicit default number", args: []string{"--gas=200000"}, gas: 200000},
		{name: "explicit zero", args: []string{"--gas=0"}},
		{name: "implicit estimate", simulations: 1, gas: 150},
		{name: "explicit estimate uses sdk adjustment", args: []string{"--gas=auto"}, simulations: 1, gas: 100},
		{name: "explicit auto adjustment", args: []string{"--gas=auto", "--gas-adjustment=2.4"}, simulations: 1, gas: 240},
		{name: "implicit estimate preserves explicit adjustment", args: []string{"--gas-adjustment=1.2"}, simulations: 1, gas: 120},
	} {
		t.Run(tc.name, func(t *testing.T) {
			broadcaster, accounts, rpc := testCosmosFactory(t, tc.args)
			factory, err := broadcaster.PrepareFactory(testProviderMsg())
			require.NoError(t, err)
			require.Equal(t, tc.gas, factory.Gas())
			require.Equal(t, tc.simulations, rpc.simulations)
			require.Equal(t, 2, accounts.calls)
		})
	}
}

func TestCosmosTxBroadcasterPrepareFactoryOffline(t *testing.T) {
	t.Run("factory error before account queries", func(t *testing.T) {
		broadcaster, accounts, rpc := testCosmosFactory(t, []string{"--sequence=4"})
		broadcaster.ClientContext = broadcaster.ClientContext.WithOffline(true)
		_, err := broadcaster.PrepareFactory(testProviderMsg())
		require.ErrorContains(t, err, "account-number and sequence must be set in offline mode")
		require.Zero(t, accounts.calls)
		require.Zero(t, rpc.simulations)
	})
	t.Run("retains offline account and fixed gas", func(t *testing.T) {
		broadcaster, accounts, rpc := testCosmosFactory(t, []string{"--account-number=9", "--sequence=4", "--gas=200000"})
		broadcaster.ClientContext = broadcaster.ClientContext.WithOffline(true)
		factory, err := broadcaster.PrepareFactory(testProviderMsg())
		require.NoError(t, err)
		require.Equal(t, uint64(9), factory.AccountNumber())
		require.Equal(t, uint64(4), factory.Sequence())
		require.Equal(t, uint64(200000), factory.Gas())
		require.Zero(t, accounts.calls)
		require.Zero(t, rpc.simulations)
	})
}

func TestCosmosTxBroadcasterBroadcastOutcome(t *testing.T) {
	transportErr := errors.New("RPC connection lost")
	for _, tc := range []struct {
		name    string
		receipt *coretypes.ResultBroadcastTx
		err     error
		unknown bool
	}{
		{name: "transport error", err: transportErr, unknown: true},
		{name: "missing response", unknown: true},
		{name: "duplicate submission", err: mempool.ErrTxInCache, unknown: true},
		{name: "same code in another codespace", receipt: &coretypes.ResultBroadcastTx{Codespace: "privacy", Code: sdkerrors.ErrTxInMempoolCache.ABCICode()}},
		{name: "CheckTx rejection", receipt: &coretypes.ResultBroadcastTx{Code: 6, Log: "denied"}},
		{name: "partial rejection", receipt: &coretypes.ResultBroadcastTx{Code: 7, Log: "denied"}, err: transportErr},
		{name: "normal receipt", receipt: &coretypes.ResultBroadcastTx{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rpc := &providerTestRPC{receipt: tc.receipt, broadcastErr: tc.err}
			ctx := client.Context{}.WithClient(rpc).WithBroadcastMode(flags.BroadcastSync)
			signed := cmttypes.Tx{1, 2, 3}
			response, err := (CosmosTxBroadcaster{ClientContext: ctx}).BroadcastSignedTxBytes(context.Background(), signed)
			wantHash := strings.ToUpper(fmt.Sprintf("%x", signed.Hash()))
			if tc.unknown {
				var unknown *CosmosBroadcastOutcomeUnknownError
				require.ErrorAs(t, err, &unknown)
				require.Equal(t, wantHash, unknown.TxHash)
				require.Nil(t, response)
				if tc.err == mempool.ErrTxInCache {
					require.ErrorIs(t, err, sdkerrors.ErrTxInMempoolCache)
				} else if tc.err != nil {
					require.ErrorIs(t, err, tc.err)
				} else {
					require.ErrorContains(t, err, "node returned no transaction response")
				}
			} else {
				require.ErrorIs(t, err, tc.err)
				require.NotNil(t, response)
				require.Equal(t, wantHash, response.TxHash)
				require.Equal(t, tc.receipt.Code, response.Code)
			}
			require.Equal(t, 1, rpc.broadcasts)
		})
	}
}

func testCosmosFactory(t *testing.T, args []string) (CosmosTxBroadcaster, *providerTestAccounts, *providerTestRPC) {
	t.Helper()
	enc := moduletestutil.MakeTestEncodingConfig()
	banktypes.RegisterInterfaces(enc.InterfaceRegistry)
	cmd := &cobra.Command{}
	flags.AddTxFlagsToCmd(cmd)
	require.NoError(t, cmd.ParseFlags(args))
	rpc := &providerTestRPC{}
	accounts := &providerTestAccounts{}
	ctx := client.Context{}.WithTxConfig(enc.TxConfig).WithCodec(enc.Codec).WithInterfaceRegistry(enc.InterfaceRegistry).
		WithAccountRetriever(accounts).WithClient(rpc).WithChainID("provider-test").
		WithFromAddress(sdk.AccAddress(make([]byte, 20))).WithFromName("provider-test")
	return CosmosTxBroadcaster{ClientContext: ctx, Flags: cmd.Flags()}, accounts, rpc
}

type providerTestAccounts struct {
	client.MockAccountRetriever
	calls int
}

func (p *providerTestAccounts) EnsureExists(client.Context, sdk.AccAddress) error {
	p.calls++
	return nil
}

func (p *providerTestAccounts) GetAccountNumberSequence(client.Context, sdk.AccAddress) (uint64, uint64, error) {
	p.calls++
	return 0, 0, nil
}

type providerTestRPC struct {
	client.CometRPC
	simulations  int
	broadcasts   int
	receipt      *coretypes.ResultBroadcastTx
	broadcastErr error
}

func (p *providerTestRPC) ABCIQueryWithOptions(_ context.Context, path string, _ cmtbytes.HexBytes, _ rpcclient.ABCIQueryOptions) (*coretypes.ResultABCIQuery, error) {
	if path != "/cosmos.tx.v1beta1.Service/Simulate" {
		return nil, fmt.Errorf("unexpected query %s", path)
	}
	p.simulations++
	response := &txtypes.SimulateResponse{GasInfo: &sdk.GasInfo{GasUsed: 100}}
	raw, err := response.Marshal()
	return &coretypes.ResultABCIQuery{Response: abci.ResponseQuery{Value: raw}}, err
}

func (p *providerTestRPC) BroadcastTxSync(context.Context, cmttypes.Tx) (*coretypes.ResultBroadcastTx, error) {
	p.broadcasts++
	return p.receipt, p.broadcastErr
}
