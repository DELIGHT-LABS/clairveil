package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	sdk "github.com/cosmos/cosmos-sdk/types"

	crypto_tedwards "github.com/consensys/gnark-crypto/ecc/bn254/twistededwards"

	privacyprovider "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/provider"
	privacytransfer "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/transfer"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	privacyv2 "github.com/DELIGHT-LABS/clairveil/x/privacy/types/v2"
)

type transferBatchOutput struct {
	TxHash       string                    `json:"txhash"`
	Height       int64                     `json:"height"`
	Code         uint32                    `json:"code"`
	RawLog       string                    `json:"raw_log,omitempty"`
	MessageCount int                       `json:"message_count"`
	Amounts      []string                  `json:"amounts"`
	Items        []transferBatchItemOutput `json:"items,omitempty"`
}

type transferBatchItemOutput struct {
	Amount                   string   `json:"amount"`
	Nullifiers               []string `json:"nullifiers,omitempty"`
	OutputCommitment         string   `json:"output_commitment,omitempty"`
	UserDisclosureDigest     string   `json:"user_disclosure_digest,omitempty"`
	AuditDisclosureDigest    string   `json:"audit_disclosure_digest,omitempty"`
	SelfViewDisclosureDigest string   `json:"self_view_disclosure_digest,omitempty"`
}

func CmdTransferBatch() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "transfer-batch [shielded_address] [amount]...",
		Short: "Broadcast multiple prepared shielded transfers in one Cosmos transaction",
		Long: strings.TrimSpace(`
Broadcast several independent MsgTransfer messages in one Cosmos transaction envelope.

	This command does not run the recursive split/merge planner. Each requested amount
	must be satisfiable from the currently spendable notes without reusing an input
	note inside the same batch. Prepare enough exact or pairable notes, including
	zero-value dummy notes when a single note is used as an input.

	User disclosure uses the same shared flags as transfer:
	--privacy-policy all-private|amount|to|amount-to|from|amount-from|from-to|amount-from-to
	--disclosure-mode none|public|recipient-encrypted
			`),
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) (resultErr error) {
			latencyFlow, err := newPrivacyLatencyFlow("transfer_batch")
			if err != nil {
				return err
			}
			var runErr error
			defer latencyFlow.finishCommand(cmd.ErrOrStderr(), &resultErr)

			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}

			recipientSpendPubKey, recipientViewPubKey, err := resolveTransferRecipient(args[0])
			if err != nil {
				return err
			}
			coins, err := parseTransferBatchCoins(args[1:])
			if err != nil {
				return err
			}
			config, err := resolveTransferRuntimeConfig(cmd, clientCtx)
			if err != nil {
				return err
			}
			identity, err := resolveTransferExecutionIdentity(clientCtx)
			if err != nil {
				return err
			}
			expiresAtUnix, err := resolveTransferExpiresAtUnix(cmd)
			if err != nil {
				return err
			}
			runtime, err := resolveAuditV2RuntimeWithExpiry(cmd, clientCtx, expiresAtUnix)
			if err != nil {
				return err
			}

			forceRescan, err := cmd.Flags().GetBool(flagRescanWallet)
			if err != nil {
				return err
			}
			notes, err := scanNotesWithOptions(cmd.Context(), clientCtx, identity.seed, scanNotesOptions{
				logWriter:   privacyCommandLogWriter(cmd),
				forceRescan: forceRescan,
			})
			if err != nil {
				return err
			}

			msgs, err := buildTransferBatchMessages(
				cmd.Context(), cmd,
				clientCtx,
				notes,
				identity,
				recipientSpendPubKey,
				recipientViewPubKey,
				coins,
				privacytransfer.StepDisclosureConfig{
					UserPrivacyPolicy:            config.userPrivacyPolicy,
					UserDisclosureMode:           config.userDisclosureMode,
					UserDisclosureTargetPubKey:   config.userDisclosureTargetPubKey,
					UserDisclosureTargetPubKeyBz: config.userDisclosureTargetPubKeyBz,
					DisableSelfViewDisclosure:    config.disableSelfViewDisclosure,
				},
				runtime,
				latencyFlow,
			)
			if err != nil {
				runErr = err
				return err
			}

			broadcaster := privacyprovider.CosmosTxBroadcaster{
				ClientContext: clientCtx,
				Flags:         cmd.Flags(),
				FromName:      clientCtx.GetFromName(),
			}
			startedAt := time.Now()
			if transferBatchUsesStandardTxCLI(clientCtx) {
				broadcaster.ClientContext = latencyFlow.withBroadcastClient(clientCtx)
				runErr = broadcaster.GenerateOrBroadcast(msgs...)
				latencyFlow.recordSubmit(startedAt, "", runErr)
				return runErr
			}

			txRes, err := broadcaster.BroadcastSDKMessages(cmd.Context(), msgs...)
			txHash := ""
			if txRes != nil {
				txHash = txRes.TxHash
			}
			if err == nil && txRes != nil && txRes.Code == 0 {
				latencyFlow.markSubmitted()
			}
			latencyFlow.recordSubmit(startedAt, txHash, err)
			if err != nil {
				runErr = err
				return err
			}
			items, err := transferBatchOutputItems(coins, msgs)
			if err != nil {
				runErr = err
				return err
			}
			if txRes.Code != 0 {
				runErr = fmt.Errorf("tx failed with code %d: %s", txRes.Code, txRes.RawLog)
				return runErr
			}

			output := transferBatchOutput{
				TxHash:       txRes.TxHash,
				Height:       txRes.Height,
				Code:         txRes.Code,
				RawLog:       txRes.RawLog,
				MessageCount: len(msgs),
				Amounts:      coinStrings(coins),
				Items:        items,
			}
			if privacyCommandOutputJSONEnabled(cmd) {
				runErr = printSubmittedCommandJSON(cmd, txRes.TxHash, output)
				return runErr
			}
			privacyCommandPrintf(cmd, "submitted transfer batch tx %s with %d messages\n", txRes.TxHash, len(msgs))
			return nil
		},
	}
	cmd.Flags().String(flagTransferPrivacyPolicy, transferPrivacyPolicyAllPrivate, "User disclosure policy shared by every batched transfer: all-private|amount|to|amount-to|from|amount-from|from-to|amount-from-to")
	cmd.Flags().String(flagTransferDisclosureMode, transferDisclosureModeNone, "User disclosure mode shared by every batched transfer: none|public|recipient-encrypted")
	cmd.Flags().String(flagTransferDisclosurePubKey, "", "Recipient disclosure public key hex for recipient-encrypted mode")
	cmd.Flags().Bool(flagTransferNoSelfView, false, "Disable sender self-view disclosure for every batched transfer")
	cmd.Flags().Int64(flagTransferExpiresIn, int64(defaultPreparedWithdrawExpiry/time.Second), "owner intent validity window in seconds")
	cmd.Flags().Bool(flagRescanWallet, false, "reset the local privacy wallet cache and rescan from genesis before note selection")
	addAuditV2Flags(cmd)
	flags.AddTxFlagsToCmd(cmd)
	return cmd
}

func transferBatchUsesStandardTxCLI(clientCtx client.Context) bool {
	return clientCtx.IsAux ||
		clientCtx.GenerateOnly ||
		clientCtx.Simulate ||
		clientCtx.Offline ||
		!clientCtx.SkipConfirm
}

func parseTransferBatchCoins(args []string) ([]sdk.Coin, error) {
	coins := make([]sdk.Coin, 0, len(args))
	for _, arg := range args {
		coin, err := sdk.ParseCoinNormalized(arg)
		if err != nil {
			return nil, err
		}
		if !coin.Amount.IsPositive() {
			return nil, fmt.Errorf("transfer-batch amount must be positive: %s", arg)
		}
		if len(coins) > 0 && coin.Denom != coins[0].Denom {
			return nil, fmt.Errorf("transfer-batch currently requires one denom per tx: got %s and %s", coins[0].Denom, coin.Denom)
		}
		coins = append(coins, coin)
	}
	return coins, nil
}

func buildTransferBatchMessages(
	ctx context.Context,
	cmd *cobra.Command,
	clientCtx client.Context,
	notes []FoundNote,
	identity *transferExecutionIdentity,
	recipientSpendPubKey *crypto_tedwards.PointAffine,
	recipientViewPubKey *crypto_tedwards.PointAffine,
	coins []sdk.Coin,
	disclosure privacytransfer.StepDisclosureConfig,
	runtime *auditV2Runtime,
	latencyFlow *privacyLatencyFlow,
) ([]sdk.Msg, error) {
	if identity == nil {
		return nil, fmt.Errorf("transfer execution identity is required")
	}
	if recipientSpendPubKey == nil || recipientViewPubKey == nil {
		return nil, fmt.Errorf("recipient spend/view public keys are required")
	}
	if len(coins) == 0 {
		return nil, fmt.Errorf("at least one transfer amount is required")
	}
	if runtime == nil {
		return nil, fmt.Errorf("audit-field runtime is required")
	}
	if !disclosure.DisableSelfViewDisclosure && disclosure.SelfViewDisclosureTargetPubKey == nil {
		_, selfViewDisclosurePubKey, _, err := deriveDisclosureKeys(identity.seed)
		if err != nil {
			return nil, err
		}
		disclosure.SelfViewDisclosureTargetPubKey = selfViewDisclosurePubKey
	}

	targets := make([]*big.Int, len(coins))
	for i, coin := range coins {
		targets[i] = coin.Amount.BigInt()
	}
	selections, err := privacytransfer.SelectInputBatch(notes, coins[0].Denom, targets)
	if err != nil {
		return nil, fmt.Errorf("transfer-batch input selection: %w", err)
	}

	msgs := make([]sdk.Msg, 0, len(coins))
	for i, coin := range coins {
		selection := selections[i]
		var msg sdk.Msg
		snapshot, err := runtime.snapshotSource(ctx)
		if err != nil {
			return nil, err
		}
		prepared, full, err := privacytransfer.PrepareAuditV2Transfer(ctx, privacyprovider.NewTransferQueryProvider(privacytypes.NewQueryClient(clientCtx)), snapshot,
			clientCtx.GetFromAddress().String(), runtime.expiresAt, privacytransfer.PrepareJoinSplitInput{Inputs: selection.Inputs, RecipientSpendPubKey: recipientSpendPubKey, RecipientViewPubKey: recipientViewPubKey, TransferAmount: coin.Amount.BigInt(), SenderSpendPubKey: identity.spendPubKey, SenderViewPubKey: identity.viewPubKey}, coin.Denom,
			privacytransfer.AuditV2DisclosureConfig{UserPrivacyPolicy: disclosure.UserPrivacyPolicy, UserDisclosureMode: disclosure.UserDisclosureMode, UserDisclosureTargetPubKey: disclosure.UserDisclosureTargetPubKey, UserDisclosureTargetPubKeyBz: disclosure.UserDisclosureTargetPubKeyBz, DisableSelfViewDisclosure: disclosure.DisableSelfViewDisclosure, SelfViewDisclosureTargetPubKey: disclosure.SelfViewDisclosureTargetPubKey},
			func(intent *big.Int) ([]byte, error) {
				return manualSign(intent, identity.scalar, identity.spendPubKey)
			})
		if err == nil {
			msg, err = runtime.prove(cmd, prepared, full)
		}
		if err != nil {
			return nil, fmt.Errorf("build batch item %d (%s): %w", i, coin.String(), err)
		}
		msgs = append(msgs, msg)
	}
	return msgs, nil
}

func removeTransferBatchInputs(notes []FoundNote, inputs [2]FoundNote) []FoundNote {
	used := map[string]struct{}{
		transferBatchFoundNoteKey(inputs[0]): {},
		transferBatchFoundNoteKey(inputs[1]): {},
	}
	out := make([]FoundNote, 0, len(notes))
	for _, note := range notes {
		if _, ok := used[transferBatchFoundNoteKey(note)]; ok {
			continue
		}
		out = append(out, note)
	}
	return out
}

func transferBatchFoundNoteKey(note FoundNote) string {
	if trimmed := strings.ToLower(strings.TrimSpace(note.Nullifier)); trimmed != "" {
		return "nullifier:" + trimmed
	}
	if commitment, err := note.Note.CommitmentV1(); err == nil {
		raw := commitment.Bytes()
		return fmt.Sprintf("commitment:%x", raw[:])
	}

	return fmt.Sprintf("fallback:%d:%s:%s", note.Height, strings.ToLower(strings.TrimSpace(note.TxHash)), note.Note.Amount.String())
}

func transferBatchOutputItems(coins []sdk.Coin, msgs []sdk.Msg) ([]transferBatchItemOutput, error) {
	if len(coins) != len(msgs) {
		return nil, fmt.Errorf("transfer-batch metadata has %d amounts for %d messages", len(coins), len(msgs))
	}
	items := make([]transferBatchItemOutput, 0, len(msgs))
	for i, msg := range msgs {
		item := transferBatchItemOutput{Amount: coins[i].String()}
		switch transferMsg := msg.(type) {
		case *privacyv2.MsgTransfer:
			// V2 audit evidence identifies the proof-bound envelope on the signed message.
			if auth := transferMsg.Audit; auth != nil && len(auth.Envelope) > 0 {
				digest := sha256.Sum256(auth.Envelope)
				item.AuditDisclosureDigest = hex.EncodeToString(digest[:])
			}
			item.Nullifiers = hexList(transferMsg.Nullifiers)
			if len(transferMsg.Outputs) > 0 && transferMsg.Outputs[0] != nil {
				item.OutputCommitment = hex.EncodeToString(transferMsg.Outputs[0].Commitment)
				item.UserDisclosureDigest = hex.EncodeToString(transferMsg.Outputs[0].UserDisclosureDigest)
				item.SelfViewDisclosureDigest = hex.EncodeToString(transferMsg.Outputs[0].SelfFullDisclosureDigest)
			}
		case *privacytypes.MsgTransfer:
			item.Nullifiers = hexList(transferMsg.Nullifiers)
			item.UserDisclosureDigest = hex.EncodeToString(transferMsg.UserDisclosureDigest)
			item.AuditDisclosureDigest = hex.EncodeToString(transferMsg.AuditDisclosureDigest)
			item.SelfViewDisclosureDigest = hex.EncodeToString(transferMsg.SelfViewDisclosureDigest)
			if len(transferMsg.NewCommitments) > 0 {
				item.OutputCommitment = hex.EncodeToString(transferMsg.NewCommitments[0])
			}
		default:
			return nil, fmt.Errorf("transfer-batch metadata message %d is %T, expected v2 transfer", i, msg)
		}
		items = append(items, item)
	}
	return items, nil
}

func hexList(values [][]byte) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if len(value) == 0 {
			continue
		}
		out = append(out, hex.EncodeToString(value))
	}
	return out
}

func coinStrings(coins []sdk.Coin) []string {
	out := make([]string, len(coins))
	for i, coin := range coins {
		out[i] = coin.String()
	}
	return out
}
