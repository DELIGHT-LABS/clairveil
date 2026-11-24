package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/pflag"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/client/tx"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	signingtypes "github.com/cosmos/cosmos-sdk/types/tx/signing"
	authsigning "github.com/cosmos/cosmos-sdk/x/auth/signing"
)

type CosmosTxBroadcaster struct {
	ClientContext client.Context
	Flags         *pflag.FlagSet
	FromName      string
}

type CosmosTxBroadcastResult struct {
	Response        *sdk.TxResponse
	TxBytesHash     string
	SignDocHash     string
	AccountSequence uint64
}

// CosmosBroadcastOutcomeUnknownError identifies the signed transaction when
// a broadcast attempt did not return a definitive result.
type CosmosBroadcastOutcomeUnknownError struct {
	TxHash string
	Err    error
}

func (e *CosmosBroadcastOutcomeUnknownError) Error() string {
	return fmt.Sprintf("broadcast outcome unknown for tx %s: %v", e.TxHash, e.Err)
}

func (e *CosmosBroadcastOutcomeUnknownError) Unwrap() error {
	return e.Err
}

// CosmosSignedTx is the immutable signed transaction artifact used by
// idempotent broadcast workers. TxHash is the CometBFT SHA-256 transaction
// hash and TxBytesHash binds the exact bytes that must be retried.
type CosmosSignedTx struct {
	Bytes           []byte
	TxBytesHash     string
	SignDocHash     string
	TxHash          string
	AccountSequence uint64
}

func (b CosmosTxBroadcaster) PrepareFactory(msg sdk.Msg) (tx.Factory, error) {
	return b.PrepareFactoryForMessages(msg)
}

func (b CosmosTxBroadcaster) PrepareFactoryForMessages(msgs ...sdk.Msg) (tx.Factory, error) {
	return b.prepareFactoryForMessages(true, msgs...)
}

func (b CosmosTxBroadcaster) prepareFactoryForMessages(estimateOmittedGas bool, msgs ...sdk.Msg) (tx.Factory, error) {
	if len(msgs) == 0 {
		return tx.Factory{}, fmt.Errorf("at least one sdk message is required to prepare a tx factory")
	}
	for _, msg := range msgs {
		if msg == nil {
			return tx.Factory{}, fmt.Errorf("sdk messages must not be nil")
		}
	}
	if b.Flags == nil {
		return tx.Factory{}, fmt.Errorf("tx flags are required to prepare a tx factory")
	}
	if b.ClientContext.TxConfig == nil {
		return tx.Factory{}, fmt.Errorf("tx config is required to prepare a tx factory")
	}
	if b.ClientContext.AccountRetriever == nil {
		return tx.Factory{}, fmt.Errorf("account retriever is required to prepare a tx factory")
	}

	fromAddress := b.ClientContext.GetFromAddress()
	if fromAddress.Empty() {
		return tx.Factory{}, fmt.Errorf("from address is required to prepare a tx factory")
	}

	fromName, err := b.resolveFromName()
	if err != nil {
		return tx.Factory{}, err
	}

	clientCtx := b.ClientContext.WithFromName(fromName)
	if clientCtx.Viper == nil {
		clientCtx = clientCtx.WithViper("")
	}
	txf, err := tx.NewFactoryCLI(clientCtx, b.Flags)
	if err != nil {
		return tx.Factory{}, err
	}
	gas := clientCtx.Viper.GetString(flags.FlagGas)
	if _, err := flags.ParseGasSetting(gas); err != nil {
		return tx.Factory{}, err
	}
	if clientCtx.Offline {
		if txf.SimulateAndExecute() {
			return tx.Factory{}, fmt.Errorf("cannot estimate gas in offline mode")
		}
		return txf, nil
	}

	if err := txf.AccountRetriever().EnsureExists(clientCtx, fromAddress); err != nil {
		return txf, err
	}
	initNum, initSeq, err := txf.AccountRetriever().GetAccountNumberSequence(clientCtx, fromAddress)
	if err != nil {
		return txf, err
	}
	txf = txf.WithAccountNumber(initNum).WithSequence(initSeq)

	implicitGas := estimateOmittedGas && gas == "" && !b.Flags.Changed(flags.FlagGas)
	if implicitGas || txf.SimulateAndExecute() {
		// Keep the privacy submitter's estimate for an omitted gas flag.
		// Explicit auto uses the adjustment configured by the SDK factory.
		if implicitGas && !b.Flags.Changed(flags.FlagGasAdjustment) && !clientCtx.Viper.IsSet(flags.FlagGasAdjustment) {
			txf = txf.WithGasAdjustment(1.5)
		}
		_, adjusted, err := tx.CalculateGas(clientCtx, txf, msgs...)
		if err != nil {
			return txf, fmt.Errorf("failed to calculate tx gas: %w", err)
		}
		txf = txf.WithGas(adjusted)
	}

	return txf, nil
}

func (b CosmosTxBroadcaster) BroadcastSDKMessage(ctx context.Context, msg sdk.Msg) (*sdk.TxResponse, error) {
	return b.BroadcastSDKMessages(ctx, msg)
}

func (b CosmosTxBroadcaster) BroadcastSDKMessages(ctx context.Context, msgs ...sdk.Msg) (*sdk.TxResponse, error) {
	result, err := b.BroadcastSDKMessagesWithMetadata(ctx, msgs...)
	if result == nil {
		return nil, err
	}
	return result.Response, err
}

func (b CosmosTxBroadcaster) BroadcastSDKMessagesWithMetadata(ctx context.Context, msgs ...sdk.Msg) (*CosmosTxBroadcastResult, error) {
	signed, err := b.BuildSignedSDKMessages(ctx, msgs...)
	if err != nil {
		return nil, err
	}
	result := &CosmosTxBroadcastResult{
		TxBytesHash:     signed.TxBytesHash,
		SignDocHash:     signed.SignDocHash,
		AccountSequence: signed.AccountSequence,
	}
	result.Response, err = b.BroadcastSignedTxBytes(ctx, signed.Bytes)
	return result, err
}

// BuildSignedSDKMessages signs once without broadcasting. Callers can durably
// store Bytes before network submission and reuse them byte-for-byte after an
// ambiguous response.
func (b CosmosTxBroadcaster) BuildSignedSDKMessages(ctx context.Context, msgs ...sdk.Msg) (*CosmosSignedTx, error) {
	return b.BuildSignedSDKMessagesWithConfirmation(ctx, nil, true, msgs...)
}

// BuildSignedSDKMessagesWithConfirmation lets a caller inspect the exact
// unsigned transaction and abort before requesting a transaction signature.
// estimateOmittedGas retains the privacy submitter's legacy gas estimation
// for an unset --gas flag. Otherwise an unset flag uses the SDK default.
func (b CosmosTxBroadcaster) BuildSignedSDKMessagesWithConfirmation(ctx context.Context, confirm func(sdk.Tx) error, estimateOmittedGas bool, msgs ...sdk.Msg) (*CosmosSignedTx, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	b.ClientContext = b.ClientContext.WithCmdContext(ctx)
	txf, err := b.prepareFactoryForMessages(estimateOmittedGas, msgs...)
	if err != nil {
		return nil, err
	}

	fromName, err := b.resolveFromName()
	if err != nil {
		return nil, err
	}

	txBuilder, err := txf.BuildUnsignedTx(msgs...)
	if err != nil {
		return nil, err
	}

	if confirm != nil {
		if err := confirm(txBuilder.GetTx()); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := tx.Sign(ctx, txf, fromName, txBuilder, true); err != nil {
		return nil, err
	}
	signDocHash, err := b.signDocHash(ctx, txf, txBuilder)
	if err != nil {
		return nil, err
	}

	txBytes, err := b.ClientContext.TxConfig.TxEncoder()(txBuilder.GetTx())
	if err != nil {
		return nil, err
	}

	txBytesHash := sha256Hex(txBytes)
	return &CosmosSignedTx{
		Bytes:           append([]byte(nil), txBytes...),
		TxBytesHash:     txBytesHash,
		SignDocHash:     signDocHash,
		TxHash:          strings.ToUpper(txBytesHash),
		AccountSequence: txf.Sequence(),
	}, nil
}

// BroadcastSignedTxBytes submits the supplied immutable bytes without signing
// or refreshing account state.
func (b CosmosTxBroadcaster) BroadcastSignedTxBytes(ctx context.Context, txBytes []byte) (*sdk.TxResponse, error) {
	if len(txBytes) == 0 {
		return nil, fmt.Errorf("signed tx bytes are required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	clientContext := b.ClientContext.WithCmdContext(ctx)
	if _, err := clientContext.GetNode(); err != nil {
		return nil, err
	}
	if clientContext.BroadcastMode != flags.BroadcastSync && clientContext.BroadcastMode != flags.BroadcastAsync {
		return clientContext.BroadcastTx(txBytes)
	}

	bytesToSubmit := append([]byte(nil), txBytes...)
	txHash := strings.ToUpper(sha256Hex(bytesToSubmit))
	response, err := clientContext.BroadcastTx(bytesToSubmit)
	if response != nil {
		// A cache hit cannot tell us whether the original submission committed.
		if response.Codespace == sdkerrors.ErrTxInMempoolCache.Codespace() && response.Code == sdkerrors.ErrTxInMempoolCache.ABCICode() {
			return nil, &CosmosBroadcastOutcomeUnknownError{TxHash: txHash, Err: errors.Join(sdkerrors.ErrTxInMempoolCache, err)}
		}
		if response.TxHash == "" {
			response.TxHash = txHash
		}
		if response.Code != 0 || err == nil {
			return response, err
		}
	}
	if err == nil {
		err = errors.New("node returned no transaction response")
	}
	return response, &CosmosBroadcastOutcomeUnknownError{TxHash: txHash, Err: err}
}

func (b CosmosTxBroadcaster) GenerateOrBroadcast(msgs ...sdk.Msg) error {
	if len(msgs) == 0 {
		return fmt.Errorf("at least one sdk message is required to generate or broadcast a tx")
	}
	if b.Flags == nil {
		return fmt.Errorf("tx flags are required to generate or broadcast a tx")
	}

	return tx.GenerateOrBroadcastTxCLI(b.ClientContext, b.Flags, msgs...)
}

func (b CosmosTxBroadcaster) resolveFromName() (string, error) {
	fromName := strings.TrimSpace(b.FromName)
	if fromName == "" {
		fromName = strings.TrimSpace(b.ClientContext.GetFromName())
	}
	if fromName == "" {
		return "", fmt.Errorf("from name is required to sign the tx")
	}
	return fromName, nil
}

func (b CosmosTxBroadcaster) signDocHash(ctx context.Context, txf tx.Factory, txBuilder client.TxBuilder) (string, error) {
	signatures, err := txBuilder.GetTx().GetSignaturesV2()
	if err != nil {
		return "", err
	}
	if len(signatures) == 0 {
		return "", nil
	}
	signature := signatures[0]
	single, ok := signature.Data.(*signingtypes.SingleSignatureData)
	if !ok || signature.PubKey == nil {
		return "", nil
	}
	signerData := authsigning.SignerData{
		ChainID:       txf.ChainID(),
		AccountNumber: txf.AccountNumber(),
		Sequence:      txf.Sequence(),
		PubKey:        signature.PubKey,
		Address:       sdk.AccAddress(signature.PubKey.Address()).String(),
	}
	signBytes, err := authsigning.GetSignBytesAdapter(ctx, b.ClientContext.TxConfig.SignModeHandler(), single.SignMode, signerData, txBuilder.GetTx())
	if err != nil {
		return "", err
	}
	return sha256Hex(signBytes), nil
}

func sha256Hex(bz []byte) string {
	sum := sha256.Sum256(bz)
	return hex.EncodeToString(sum[:])
}
