package cli

import (
	"fmt"
	"math/big"

	"github.com/spf13/cobra"
)

func printCommandSection(cmd *cobra.Command, title string, lines ...string) {
	privacyCommandPrintln(cmd, title)
	for _, line := range lines {
		privacyCommandPrintf(cmd, "- %s\n", line)
	}
}

func printTransferCommandSummary(cmd *cobra.Command, recipient string, amount string, userPolicy string, userMode string, selfView bool, autoDummy bool, chainID string, expiresAtUnix int64) {
	printCommandSection(
		cmd,
		"Shielded transfer",
		fmt.Sprintf("recipient: %s", recipient),
		fmt.Sprintf("amount: %s", amount),
		fmt.Sprintf("user disclosure: %s / %s", userPolicy, userMode),
		"audit disclosure: enabled (chain-configured key)",
		fmt.Sprintf("sender self-view: %t", selfView),
		fmt.Sprintf("auto dummy: %t", autoDummy),
		fmt.Sprintf("chain id: %s", chainID),
		fmt.Sprintf("owner intent expires at unix: %d", expiresAtUnix),
	)
}

func printWithdrawCommandSummary(cmd *cobra.Command, title string, recipient string, amount string, autoPlan bool, autoDummy bool, chainID string, expiresAtUnix int64) {
	printCommandSection(
		cmd,
		title,
		fmt.Sprintf("recipient: %s", recipient),
		fmt.Sprintf("amount: %s", amount),
		fmt.Sprintf("auto plan: %t", autoPlan),
		fmt.Sprintf("auto dummy: %t", autoDummy),
		fmt.Sprintf("chain id: %s", chainID),
		fmt.Sprintf("spend intent expires at unix: %d", expiresAtUnix),
	)
}

func printAutoDummyPreparationSummary(cmd *cobra.Command, denom string) {
	printCommandSection(
		cmd,
		"Auto dummy note",
		fmt.Sprintf("denom: %s", denom),
		fmt.Sprintf("zero deposit: 0%s to self", denom),
		"why: the current two-input transfer path needs a same-denom zero note to split one larger note",
	)
}

func printAutoDummySubmitted(cmd *cobra.Command, txHash string) {
	privacyCommandPrintf(cmd, "Auto dummy note accepted (tx: %s); waiting for transaction confirmation.\n", txHash)
}

func printSelectedWithdrawNote(cmd *cobra.Command, amount string) {
	privacyCommandPrintf(cmd, "Selected exact-match note: %s\n", amount)
}

func printPlannerSelfTransferSummary(cmd *cobra.Command, target string, recipient string) {
	printCommandSection(
		cmd,
		"Planner self-transfer",
		fmt.Sprintf("amount: %s", target),
		fmt.Sprintf("recipient: %s", recipient),
		"purpose: create one exact-match note for withdraw",
		"mode: all-private self-transfer",
	)
}

func printPlannerTransferSubmitted(cmd *cobra.Command, txHash string) {
	privacyCommandPrintf(cmd, "Planner self-transfer accepted (tx: %s); waiting for transaction confirmation.\n", txHash)
}

func printPreparedWithdrawPayloadSaved(cmd *cobra.Command, outPath string) {
	privacyCommandPrintf(cmd, "Prepared withdraw payload saved: %s\n", outPath)
}

func printTransferScanStep(cmd *cobra.Command, step int) {
	privacyCommandPrintf(cmd, "Step %d: scanning shielded wallet notes.\n", step)
}

func printTransferBroadcastFinal(cmd *cobra.Command, step int) {
	privacyCommandPrintf(cmd, "Step %d: broadcasting the final transfer.\n", step)
}

func printTransferBroadcastSelfMerge(cmd *cobra.Command, step int, total *big.Int) {
	privacyCommandPrintf(cmd, "Step %d: broadcasting a planner self-transfer for %s.\n", step, total.String())
}

func printTransferComplete(cmd *cobra.Command, step int, txHash string) {
	privacyCommandPrintf(cmd, "Step %d: final transfer accepted (tx: %s)\n", step, txHash)
}

func printTransferWaitForBlock(cmd *cobra.Command, step int, txHash string) {
	privacyCommandPrintf(cmd, "Step %d: waiting for transaction confirmation of tx %s\n", step, txHash)
}
