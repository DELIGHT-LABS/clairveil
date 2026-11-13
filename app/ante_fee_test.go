package app

import (
	"context"
	"errors"
	"testing"

	"cosmossdk.io/log/v2"
	clienttx "github.com/cosmos/cosmos-sdk/client/tx"
	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/codec/address"
	codectestutil "github.com/cosmos/cosmos-sdk/codec/testutil"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	"github.com/cosmos/cosmos-sdk/runtime"
	"github.com/cosmos/cosmos-sdk/std"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/tx/signing"
	"github.com/cosmos/cosmos-sdk/x/auth/ante"
	authkeeper "github.com/cosmos/cosmos-sdk/x/auth/keeper"
	authsigning "github.com/cosmos/cosmos-sdk/x/auth/signing"
	authtx "github.com/cosmos/cosmos-sdk/x/auth/tx"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/stretchr/testify/require"
)

func TestAnteFeePolicy(t *testing.T) {
	// Reuse the current prefix without sealing the process-wide SDK config.
	prefix := sdk.GetConfig().GetBech32AccountAddrPrefix()
	registry := (codectestutil.CodecOptions{AccAddressPrefix: prefix}).NewInterfaceRegistry()
	std.RegisterInterfaces(registry)
	authtypes.RegisterInterfaces(registry)
	banktypes.RegisterInterfaces(registry)
	cdc := codec.NewProtoCodec(registry)
	txConfig := authtx.NewTxConfig(cdc, authtx.DefaultSignModes)
	checkerErr := errors.New("configured checker: fee below minimum")

	for _, path := range []struct {
		name  string
		build func(ante.HandlerOptions) (sdk.AnteHandler, error)
	}{
		{name: "public", build: NewAnteHandler},
		{name: "reference", build: func(options ante.HandlerOptions) (sdk.AnteHandler, error) {
			return newAnteHandler(options, false)
		}},
	} {
		for _, tc := range []struct {
			name    string
			fee     int64
			wantErr bool
		}{
			{name: "below configured minimum", fee: 4, wantErr: true},
			{name: "accepted fee", fee: 10},
		} {
			t.Run(path.name+"/"+tc.name, func(t *testing.T) {
				keys := storetypes.NewKVStoreKeys(authtypes.StoreKey, banktypes.StoreKey)
				ctx := testutil.DefaultContextWithKeys(keys, nil, nil).
					WithChainID("ante-fee-test").WithBlockHeight(1).WithExecMode(sdk.ExecModeFinalize)
				authority := authtypes.NewModuleAddress("gov").String()
				ak := authkeeper.NewAccountKeeper(cdc, runtime.NewKVStoreService(keys[authtypes.StoreKey]),
					authtypes.ProtoBaseAccount, map[string][]string{authtypes.FeeCollectorName: nil},
					address.NewBech32Codec(prefix), prefix, authority)
				bk := bankkeeper.NewBaseKeeper(cdc, runtime.NewKVStoreService(keys[banktypes.StoreKey]), ak, nil, authority, log.NewNopLogger())
				require.NoError(t, ak.Params.Set(ctx, authtypes.DefaultParams()))
				collector := ak.GetModuleAccount(ctx, authtypes.FeeCollectorName).GetAddress()
				key := secp256k1.GenPrivKey()
				payer := sdk.AccAddress(key.PubKey().Address())
				account := ak.NewAccountWithAddress(ctx, payer)
				require.NoError(t, account.SetSequence(7))
				ak.SetAccount(ctx, account)
				genesis := banktypes.DefaultGenesisState()
				genesis.Balances = []banktypes.Balance{{Address: payer.String(), Coins: sdk.NewCoins(sdk.NewInt64Coin("uclair", 100))}}
				bk.InitGenesis(ctx, genesis)

				handler, err := path.build(ante.HandlerOptions{
					AccountKeeper: ak, BankKeeper: bk, SignModeHandler: txConfig.SignModeHandler(),
					SigGasConsumer: ante.DefaultSigVerificationGasConsumer,
					TxFeeChecker: func(_ sdk.Context, tx sdk.Tx) (sdk.Coins, int64, error) {
						fee := tx.(sdk.FeeTx).GetFee()
						if fee.AmountOf("uclair").Int64() < 10 {
							return nil, 0, checkerErr
						}
						return fee, 0, nil
					},
				})
				require.NoError(t, err)
				builder := txConfig.NewTxBuilder()
				require.NoError(t, builder.SetMsgs(&banktypes.MsgSend{
					FromAddress: payer.String(), ToAddress: authority, Amount: sdk.NewCoins(sdk.NewInt64Coin("uclair", 1)),
				}))
				builder.SetGasLimit(200_000)
				builder.SetFeeAmount(sdk.NewCoins(sdk.NewInt64Coin("uclair", tc.fee)))
				mode := signing.SignMode_SIGN_MODE_DIRECT
				require.NoError(t, builder.SetSignatures(signing.SignatureV2{
					PubKey: key.PubKey(), Data: &signing.SingleSignatureData{SignMode: mode}, Sequence: account.GetSequence(),
				}))
				sig, err := clienttx.SignWithPrivKey(context.Background(), mode, authsigning.SignerData{
					Address: payer.String(), ChainID: ctx.ChainID(), AccountNumber: account.GetAccountNumber(),
					Sequence: account.GetSequence(), PubKey: key.PubKey(),
				}, builder, key, txConfig, account.GetSequence())
				require.NoError(t, err)
				require.NoError(t, builder.SetSignatures(sig))
				raw, err := txConfig.TxEncoder()(builder.GetTx())
				require.NoError(t, err)
				tx, err := txConfig.TxDecoder()(raw)
				require.NoError(t, err)

				_, err = handler(ctx.WithTxBytes(raw), tx, false)
				wantFee, wantSequence := tc.fee, uint64(8)
				if tc.wantErr {
					require.ErrorIs(t, err, checkerErr)
					wantFee, wantSequence = 0, 7
				} else {
					require.NoError(t, err)
				}
				require.Equal(t, sdk.NewInt64Coin("uclair", 100-wantFee), bk.GetBalance(ctx, payer, "uclair"))
				require.Equal(t, sdk.NewInt64Coin("uclair", wantFee), bk.GetBalance(ctx, collector, "uclair"))
				require.Equal(t, wantSequence, ak.GetAccount(ctx, payer).GetSequence())
			})
		}
	}
}
