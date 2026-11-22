package cli

import (
	"bufio"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/client/input"
	"github.com/cosmos/cosmos-sdk/crypto/keyring"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/spf13/cobra"

	privacyprovider "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/provider"
)

var errShieldedTxCanceled = errors.New("transaction canceled")

// shieldedPreparation tracks accepted preparation transactions for one command.
type shieldedPreparation struct {
	txHashes []string
}

func (p *shieldedPreparation) reportIncomplete(cmd *cobra.Command, operation string, err error) error {
	if err == nil {
		return nil
	}
	if len(p.txHashes) != 0 {
		return fmt.Errorf("%s incomplete; preparation tx hashes already submitted: %s: %w", operation, strings.Join(p.txHashes, ", "), err)
	}
	if errors.Is(err, errShieldedTxCanceled) {
		fmt.Fprintln(cmd.ErrOrStderr(), errShieldedTxCanceled)
		return nil
	}
	return err
}

func addShieldedTxFlags(cmd *cobra.Command) {
	flags.AddTxFlagsToCmd(cmd)
	cmd.Flags().Lookup(flags.FlagDryRun).Usage = "Simulate without broadcasting. A local --from Bech32 account is required to prepare the shielded proof"
	cmd.Flags().Lookup(flags.FlagGenerateOnly).Usage = "Write an unsigned transaction when the current notes suffice for its shielded proof"
}

func getShieldedTxContext(cmd *cobra.Command) (client.Context, error) {
	clientCtx, err := client.GetClientTxContext(cmd)
	if err != nil {
		return clientCtx, err
	}
	if clientCtx.Input == nil {
		clientCtx = clientCtx.WithInput(cmd.InOrStdin())
	}
	if clientCtx.Offline {
		return clientCtx, fmt.Errorf("shielded proofs require live chain state; use --generate-only with a node to produce an unsigned transaction")
	}
	if clientCtx.Simulate && (clientCtx.GenerateOnly || clientCtx.IsAux) {
		return clientCtx, fmt.Errorf("--dry-run cannot be combined with --generate-only or --aux")
	}
	if clientCtx.GenerateOnly && clientCtx.IsAux {
		return clientCtx, fmt.Errorf("--generate-only cannot be combined with --aux")
	}
	if !clientCtx.Simulate {
		// Generate-only accepts a bech32 address without resolving its key name.
		// The SDK needs the name to construct its unsigned --gas auto simulation.
		if clientCtx.GenerateOnly && clientCtx.GetFromName() == "" && clientCtx.Keyring != nil {
			if record, err := clientCtx.Keyring.KeyByAddress(clientCtx.GetFromAddress()); err == nil {
				clientCtx = clientCtx.WithFromName(record.Name)
			}
		}
		return clientCtx, nil
	}

	// The SDK uses an empty keyring in simulation mode. Shielded messages
	// still require the local privacy identity to select notes and prove.
	addr := clientCtx.GetFromAddress()
	if addr.Empty() {
		return clientCtx, fmt.Errorf("--dry-run requires a local --from account address")
	}
	if clientCtx.Keyring != nil {
		if record, err := clientCtx.Keyring.KeyByAddress(addr); err == nil {
			return clientCtx.WithFromName(record.Name), nil
		}
	}
	backend, _ := cmd.Flags().GetString(flags.FlagKeyringBackend)
	if !cmd.Flags().Changed(flags.FlagKeyringBackend) && clientCtx.Viper != nil {
		if configured := clientCtx.Viper.GetString(flags.FlagKeyringBackend); configured != "" {
			backend = configured
		}
	}
	if backend == "" || backend == keyring.BackendMemory {
		return clientCtx, fmt.Errorf("--dry-run requires the local key for %s to prepare a shielded proof", addr)
	}
	kr, err := client.NewKeyringFromBackend(clientCtx.WithSimulation(false), backend)
	if err != nil {
		return clientCtx, err
	}
	record, err := kr.KeyByAddress(addr)
	if err != nil {
		return clientCtx, fmt.Errorf("--dry-run requires the local key for %s to prepare a shielded proof: %w", addr, err)
	}
	return clientCtx.WithKeyring(kr).WithFromName(record.Name), nil
}

func shieldedTxIsNonSubmitting(clientCtx client.Context) bool {
	return clientCtx.GenerateOnly || clientCtx.Simulate || clientCtx.IsAux
}

func requireShieldedPreparationBroadcast(clientCtx client.Context, purpose string) error {
	if shieldedTxIsNonSubmitting(clientCtx) || clientCtx.Offline {
		return fmt.Errorf("%s requires a separate on-chain transaction; prepare the notes first, then retry", purpose)
	}
	return nil
}

func shieldedTxBroadcaster(cmd *cobra.Command, clientCtx client.Context) privacyprovider.CosmosTxBroadcaster {
	if clientCtx.Output == nil {
		clientCtx = clientCtx.WithOutput(cmd.OutOrStdout())
	}
	return privacyprovider.CosmosTxBroadcaster{
		ClientContext: clientCtx.WithCmdContext(cmd.Context()),
		Flags:         cmd.Flags(),
		FromName:      clientCtx.GetFromName(),
	}
}

func broadcastConfirmedShieldedTx(cmd *cobra.Command, clientCtx client.Context, purpose string, msg sdk.Msg, estimateOmittedGas bool) (*sdk.TxResponse, error) {
	return broadcastShieldedTx(cmd, clientCtx, purpose, msg, estimateOmittedGas, nil)
}

func broadcastShieldedTx(cmd *cobra.Command, clientCtx client.Context, purpose string, msg sdk.Msg, estimateOmittedGas bool, preparation *shieldedPreparation) (*sdk.TxResponse, error) {
	if err := requireShieldedPreparationBroadcast(clientCtx, purpose); err != nil {
		return nil, err
	}
	if m, ok := msg.(sdk.HasValidateBasic); ok {
		if err := m.ValidateBasic(); err != nil {
			return nil, err
		}
	}
	broadcaster := shieldedTxBroadcaster(cmd, clientCtx)
	var confirm func(sdk.Tx) error
	if !clientCtx.SkipConfirm {
		confirm = func(unsigned sdk.Tx) error {
			encoder := clientCtx.TxConfig.TxJSONEncoder()
			if encoder == nil {
				return fmt.Errorf("transaction JSON encoder is required for confirmation")
			}
			raw, err := encoder(unsigned)
			if err != nil {
				return fmt.Errorf("encode transaction for confirmation: %w", err)
			}
			heading := purpose
			if preparation != nil && len(preparation.txHashes) == 0 {
				heading += fmt.Sprintf("\nThis confirmation applies only to the one transaction shown.\n"+
					"A single planner run can submit up to %d transactions, one per step. For the transfer command, that includes the final transfer.\n"+
					"For an automatic withdrawal, the limit covers preparation only. The final withdrawal is a separate transaction.\n"+
					"Each later transaction requires separate confirmation. Each transaction may incur its own fee.", maxTransferPlanSteps)
			}
			w := cmd.ErrOrStderr()
			if _, err := fmt.Fprintf(w, "%s\n%s\n", heading, raw); err != nil {
				return fmt.Errorf("show transaction for confirmation: %w", err)
			}
			reader := clientCtx.Input
			if reader == nil {
				reader = cmd.InOrStdin()
			}
			ok, err := input.GetConfirmation("confirm transaction before signing and broadcasting", bufio.NewReader(reader), w)
			if err != nil {
				return fmt.Errorf("read transaction confirmation: %w", err)
			}
			if !ok {
				return errShieldedTxCanceled
			}
			return nil
		}
	}
	signed, err := broadcaster.BuildSignedSDKMessagesWithConfirmation(cmd.Context(), confirm, estimateOmittedGas, msg)
	if err != nil {
		return nil, err
	}
	if expiring, ok := msg.(interface{ GetExpiresAtUnix() int64 }); ok {
		if expiry := expiring.GetExpiresAtUnix(); expiry > 0 && expiry <= time.Now().Unix() {
			return nil, fmt.Errorf("%s expired before submission", purpose)
		}
	}
	response, err := broadcaster.BroadcastSignedTxBytes(cmd.Context(), signed.Bytes)
	if response != nil && response.Code != 0 {
		rejection := fmt.Errorf("%s tx %s rejected with code %d: %s", purpose, response.TxHash, response.Code, response.RawLog)
		return response, errors.Join(rejection, err)
	}
	if err != nil {
		return response, fmt.Errorf("%s: %w", purpose, err)
	}
	if preparation != nil {
		preparation.txHashes = append(preparation.txHashes, response.TxHash)
	}
	return response, nil
}

func shieldedSubmissionHash(response *sdk.TxResponse, err error) string {
	var unknown *privacyprovider.CosmosBroadcastOutcomeUnknownError
	if errors.As(err, &unknown) {
		return unknown.TxHash
	}
	if response != nil {
		return response.TxHash
	}
	return ""
}

func printShieldedTxResponse(cmd *cobra.Command, clientCtx client.Context, response *sdk.TxResponse) error {
	if err := shieldedTxBroadcaster(cmd, clientCtx).ClientContext.PrintProto(response); err != nil {
		return fmt.Errorf("tx %s was submitted: %w", response.TxHash, err)
	}
	return nil
}
