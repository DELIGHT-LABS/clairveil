package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"math/big"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	cmtabci "github.com/cometbft/cometbft/abci/types"
	"github.com/cometbft/cometbft/crypto/tmhash"
	cmttypes "github.com/cometbft/cometbft/rpc/core/types"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"

	privacydisclosure "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/disclosure"
	privacyfield "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/field"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	privacyv2 "github.com/DELIGHT-LABS/clairveil/x/privacy/types/v2"
)

const flagTransferDisclosurePrivKeyStdin = "disclosure-privkey-stdin"
const flagTransferDisclosureTxHash = "tx-hash"
const flagTransferDisclosureReport = "report"
const flagTransferDisclosurePlane = "disclosure-plane"

const (
	transferDisclosurePlaneAuto      = "auto"
	transferDisclosurePlanePublic    = "public"
	transferDisclosurePlaneRecipient = "recipient"
	transferDisclosurePlaneAudit     = "audit"
	transferDisclosurePlaneSelfView  = "self-view"
)

type transferDisclosureDecodeInput struct {
	PayloadHex         string
	TxHash             string
	IsPlaintextPayload bool
	Candidates         []transferDisclosureEventData
	MessageIndex       *uint32
	EventIndex         *int
}

type transferDisclosureEventData struct {
	PayloadHex          string
	DisclosureDigestHex string
	IsPlaintextPayload  bool
	SelectedPlane       string
	MessageIndex        *uint32
	EventIndex          *int
	OutputIndex         uint32
	CommitmentHex       string
}

type transferDisclosureEventAttrs struct {
	UserMode           string
	UserDigestHex      string
	UserPayloadHex     string
	AuditDigestHex     string
	AuditPayloadHex    string
	SelfViewDigestHex  string
	SelfViewPayloadHex string
	CommitmentHex      string
	MessageIndex       *uint32
}

type transferDisclosureVerificationReport = privacydisclosure.VerificationReport

type transferDisclosureSummaryReport struct {
	Plane               string   `json:"plane"`
	Delivery            string   `json:"delivery"`
	Policy              string   `json:"policy"`
	DisclosedFields     []string `json:"disclosed_fields"`
	Amount              string   `json:"amount,omitempty"`
	AssetIDHex          string   `json:"asset_id_hex,omitempty"`
	FromShieldedAddress string   `json:"from_shielded_address,omitempty"`
	ToShieldedAddress   string   `json:"to_shielded_address,omitempty"`
}

type transferDisclosureReport struct {
	Source       string                               `json:"source"`
	TxHash       string                               `json:"tx_hash,omitempty"`
	MessageIndex *uint32                              `json:"message_index,omitempty"`
	EventIndex   *int                                 `json:"event_index,omitempty"`
	Verification transferDisclosureVerificationReport `json:"verification"`
	Summary      transferDisclosureSummaryReport      `json:"summary"`
	Payload      *transferDisclosurePayload           `json:"payload"`
}

func CmdDecodeTransferDisclosure() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "decode-transfer-disclosure [ciphertext_hex]",
		Short: "Decode and verify a transfer disclosure payload",
		Long: strings.TrimSpace(`
Decode a disclosure payload and verify that it matches the latest transfer disclosure digest rules.

	- Pass ciphertext_hex directly when you already have the encrypted payload bytes.
	- Use --tx-hash when you want the CLI to look up the disclosure event for you.
	- Choose the disclosure plane with --disclosure-plane=auto|public|recipient|self-view|audit.
	- Public disclosure does not require a disclosure private key.
	- For recipient/self-view/audit disclosure, derive the key from --from or use --disclosure-privkey-stdin with a private input stream.
	- --report renders source, verification, summary, and payload in one JSON object.
		`),
		Args: cobra.RangeArgs(0, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			reportOutput, err := cmd.Flags().GetBool(flagTransferDisclosureReport)
			if err != nil {
				return err
			}

			decodeInput, err := resolveTransferDisclosureCipherTextInput(cmd, args)
			if err != nil {
				return err
			}

			payload, verification, decodeInput, err := decodeAndVerifyTransferDisclosureInput(cmd, decodeInput)
			if err != nil {
				return err
			}

			rendered := any(payload)
			if reportOutput {
				rendered = buildTransferDisclosureReport(payload, decodeInput, verification)
			}

			if err := printCommandJSON(cmd, rendered); err != nil {
				return fmt.Errorf("failed to render disclosure payload: %w", err)
			}

			return nil
		},
	}

	cmd.Flags().Bool(flagTransferDisclosurePrivKeyStdin, false, "Read one hex-encoded disclosure private key from a pipe or redirected stdin")
	cmd.Flags().String(flagTransferDisclosureTxHash, "", "Transaction hash containing a transfer disclosure event")
	cmd.Flags().String(flagTransferDisclosurePlane, transferDisclosurePlaneAuto, "Disclosure plane to decode from a transfer tx: auto|public|recipient|self-view|audit")
	cmd.Flags().Bool(flagTransferDisclosureReport, false, "Render a verification report instead of the raw disclosure payload JSON")
	cmd.Flags().String(flags.FlagFrom, "", "Name or address of the keyring account used to derive the disclosure key")
	flags.AddKeyringFlags(cmd.Flags())
	flags.AddQueryFlagsToCmd(cmd)

	cmd.MarkFlagsMutuallyExclusive(flags.FlagFrom, flagTransferDisclosurePrivKeyStdin)
	return cmd
}

func resolveDisclosurePrivateKeyFromCmd(cmd *cobra.Command) (privacycrypto.SecretScalar, error) {
	fromStdin, err := cmd.Flags().GetBool(flagTransferDisclosurePrivKeyStdin)
	if err != nil {
		return privacycrypto.SecretScalar{}, err
	}
	if fromStdin {
		return readDisclosurePrivateKey(cmd.InOrStdin())
	}

	clientCtx, err := client.GetClientTxContext(cmd)
	if err != nil {
		return privacycrypto.SecretScalar{}, err
	}
	rootSeed, _, err := derivePrivacyRootSeed(clientCtx)
	if err != nil {
		return privacycrypto.SecretScalar{}, err
	}
	defer clear(rootSeed)
	disclosureScalar, _, _, err := deriveDisclosureKeys(rootSeed)
	return disclosureScalar, err
}

func readDisclosurePrivateKey(input io.Reader) (privacycrypto.SecretScalar, error) {
	if file, ok := input.(*os.File); ok {
		if info, err := file.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
			return privacycrypto.SecretScalar{}, fmt.Errorf("pipe or redirect the disclosure private key into stdin")
		}
	}
	reader := bufio.NewReaderSize(input, 128)
	line, err := reader.ReadSlice('\n')
	defer clear(line)
	if err != nil && err != io.EOF {
		return privacycrypto.SecretScalar{}, fmt.Errorf("could not read disclosure private key from stdin")
	}
	encoded := bytes.TrimSpace(line)
	var raw [32]byte
	defer clear(raw[:])
	if len(encoded) != hex.EncodedLen(len(raw)) {
		return privacycrypto.SecretScalar{}, fmt.Errorf("disclosure private key must be 64 hexadecimal characters")
	}
	if _, err := hex.Decode(raw[:], encoded); err != nil {
		return privacycrypto.SecretScalar{}, fmt.Errorf("disclosure private key must be 64 hexadecimal characters")
	}
	return privacycrypto.ImportNonzeroScalarBE32(raw[:])
}

func resolveTransferDisclosureCipherTextInput(cmd *cobra.Command, args []string) (*transferDisclosureDecodeInput, error) {
	txHash, err := cmd.Flags().GetString(flagTransferDisclosureTxHash)
	if err != nil {
		return nil, err
	}

	if len(args) > 0 && txHash != "" {
		return nil, fmt.Errorf("provide either ciphertext_hex or --%s, not both", flagTransferDisclosureTxHash)
	}
	if len(args) > 0 {
		return &transferDisclosureDecodeInput{PayloadHex: args[0]}, nil
	}
	if txHash == "" {
		return nil, fmt.Errorf("provide ciphertext_hex or set --%s", flagTransferDisclosureTxHash)
	}

	plane, err := cmd.Flags().GetString(flagTransferDisclosurePlane)
	if err != nil {
		return nil, err
	}
	plane, err = normalizeTransferDisclosurePlane(plane)
	if err != nil {
		return nil, err
	}

	clientCtx, err := client.GetClientQueryContext(cmd)
	if err != nil {
		return nil, err
	}

	return lookupTransferDisclosureCipherTextByTxHash(cmd.Context(), clientCtx, txHash, plane)
}

func lookupTransferDisclosureCipherTextByTxHash(ctx context.Context, clientCtx client.Context, txHash string, plane string) (*transferDisclosureDecodeInput, error) {
	if clientCtx.Client == nil {
		return nil, fmt.Errorf("an RPC client is required to look up --%s; set --node or pass ciphertext_hex directly", flagTransferDisclosureTxHash)
	}

	hashBytes, err := hex.DecodeString(strings.TrimSpace(txHash))
	if err != nil || len(hashBytes) != tmhash.Size {
		return nil, fmt.Errorf("invalid --%s value: expected a %d-byte hexadecimal hash", flagTransferDisclosureTxHash, tmhash.Size)
	}

	txRes, err := clientCtx.Client.Tx(ctx, hashBytes, false)
	if err != nil {
		return nil, fmt.Errorf("failed to query the tx for --%s %q: %w", flagTransferDisclosureTxHash, txHash, err)
	}

	if err := validateTransferDisclosureTxResult(txRes); err != nil {
		return nil, err
	}
	if txRes.Height <= 0 || !bytes.Equal(txRes.Hash, hashBytes) || len(txRes.Tx) == 0 || !bytes.Equal(txRes.Tx.Hash(), hashBytes) {
		return nil, fmt.Errorf("transaction query returned an invalid hash, transaction body, or height")
	}

	eventCandidates, eventErr := extractTransferDisclosureEventCandidatesFromTx(txRes, plane)
	// Audit V2 emits a compact summary; recover its disclosure candidates
	// from the signed MsgTransfer outputs, including in mixed transactions.
	v2Candidates, v2Err := extractAuditV2TransferDisclosureCandidatesFromTx(clientCtx, txRes, plane)
	candidates := append(eventCandidates, v2Candidates...)
	if len(candidates) != 0 {
		return &transferDisclosureDecodeInput{TxHash: strings.ToUpper(strings.TrimSpace(txHash)), Candidates: candidates}, nil
	}
	return nil, fmt.Errorf("failed to find a transfer disclosure payload in tx %q: event lookup: %v; audit v2 transaction lookup: %w", txHash, eventErr, v2Err)
}

func validateTransferDisclosureTxResult(txRes *cmttypes.ResultTx) error {
	if txRes == nil {
		return fmt.Errorf("transaction query returned no result")
	}
	if txRes.TxResult.Code != 0 {
		return fmt.Errorf("transaction failed on chain with code %d; disclosure payload is not committed", txRes.TxResult.Code)
	}
	return nil
}

func extractAuditV2TransferDisclosureCandidatesFromTx(clientCtx client.Context, txRes *cmttypes.ResultTx, plane string) ([]transferDisclosureEventData, error) {
	if err := validateTransferDisclosureTxResult(txRes); err != nil {
		return nil, err
	}
	if clientCtx.TxConfig == nil {
		return nil, fmt.Errorf("a transaction decoder is required for audit v2 disclosure lookup")
	}

	decodedTx, err := clientCtx.TxConfig.TxDecoder()(txRes.Tx)
	if err != nil {
		return nil, fmt.Errorf("failed to decode transaction bytes: %w", err)
	}
	if decodedTx == nil {
		return nil, fmt.Errorf("transaction decoder returned no transaction")
	}

	var candidates []transferDisclosureEventData
	for i, msg := range decodedTx.GetMsgs() {
		transfer, ok := msg.(*privacyv2.MsgTransfer)
		if !ok || transfer == nil {
			continue
		}
		messageIndex := uint32(i)
		for _, candidate := range auditV2TransferDisclosureCandidatesFromOutputs(transfer.Outputs, plane) {
			candidate.MessageIndex = &messageIndex
			candidates = append(candidates, candidate)
		}
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("no audit v2 transfer disclosure payload for plane %q was found", plane)
	}
	return candidates, nil
}

func auditV2TransferDisclosureCandidatesFromOutputs(outputs []*privacyv2.OutputEffect, plane string) []transferDisclosureEventData {
	var candidates []transferDisclosureEventData
	for i, output := range outputs {
		if output == nil {
			continue
		}
		candidate := transferDisclosureEventData{OutputIndex: uint32(i), CommitmentHex: hex.EncodeToString(output.Commitment)}
		candidates = appendTransferDisclosureCandidates(candidates, candidate, plane, transferDisclosureEventAttrs{
			UserMode:           types.UserDisclosureMode(output.UserDisclosureMode).String(),
			UserPayloadHex:     hex.EncodeToString(output.UserDisclosurePayload),
			UserDigestHex:      hex.EncodeToString(output.UserDisclosureDigest),
			SelfViewPayloadHex: hex.EncodeToString(output.SelfViewDisclosurePayload),
			SelfViewDigestHex:  hex.EncodeToString(output.SelfFullDisclosureDigest),
		})
	}
	return candidates
}

func normalizeTransferDisclosurePlane(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", transferDisclosurePlaneAuto:
		return transferDisclosurePlaneAuto, nil
	case transferDisclosurePlanePublic:
		return transferDisclosurePlanePublic, nil
	case transferDisclosurePlaneRecipient:
		return transferDisclosurePlaneRecipient, nil
	case transferDisclosurePlaneSelfView, "self", "sender":
		return transferDisclosurePlaneSelfView, nil
	case transferDisclosurePlaneAudit:
		return transferDisclosurePlaneAudit, nil
	default:
		return "", fmt.Errorf("unsupported --%s value %q; supported values: auto, public, recipient, self-view, audit", flagTransferDisclosurePlane, raw)
	}
}

func extractTransferDisclosureEventCandidatesFromTx(txRes *cmttypes.ResultTx, plane string) ([]transferDisclosureEventData, error) {
	if err := validateTransferDisclosureTxResult(txRes); err != nil {
		return nil, err
	}
	var candidates []transferDisclosureEventData
	for i, event := range txRes.TxResult.Events {
		if event.Type != types.EventTypeShieldedTransfer {
			continue
		}
		attrs := extractTransferDisclosureEventAttrs(event)
		eventIndex := i
		candidate := transferDisclosureEventData{
			MessageIndex: attrs.MessageIndex, EventIndex: &eventIndex,
			OutputIndex: types.TransferDisclosureRecipientOutputIndex, CommitmentHex: attrs.CommitmentHex,
		}
		candidates = appendTransferDisclosureCandidates(candidates, candidate, plane, attrs)
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("no disclosure payload for plane %q was found in tx %X", plane, txRes.Hash)
	}
	return candidates, nil
}

func appendTransferDisclosureCandidates(candidates []transferDisclosureEventData, base transferDisclosureEventData, plane string, attrs transferDisclosureEventAttrs) []transferDisclosureEventData {
	add := func(candidatePlane, payloadHex, digestHex string) {
		if payloadHex == "" || (plane != transferDisclosurePlaneAuto && plane != candidatePlane) {
			return
		}
		candidate := base
		candidate.PayloadHex = payloadHex
		candidate.DisclosureDigestHex = digestHex
		candidate.SelectedPlane = candidatePlane
		candidate.IsPlaintextPayload = candidatePlane == transferDisclosurePlanePublic
		candidates = append(candidates, candidate)
	}
	switch attrs.UserMode {
	case types.UserDisclosureMode_USER_DISCLOSURE_MODE_RECIPIENT_ENCRYPTED.String():
		add(transferDisclosurePlaneRecipient, attrs.UserPayloadHex, attrs.UserDigestHex)
	case types.UserDisclosureMode_USER_DISCLOSURE_MODE_PUBLIC.String():
		add(transferDisclosurePlanePublic, attrs.UserPayloadHex, attrs.UserDigestHex)
	}
	add(transferDisclosurePlaneSelfView, attrs.SelfViewPayloadHex, attrs.SelfViewDigestHex)
	add(transferDisclosurePlaneAudit, attrs.AuditPayloadHex, attrs.AuditDigestHex)
	return candidates
}

func decodeAndVerifyTransferDisclosureInput(
	cmd *cobra.Command,
	input *transferDisclosureDecodeInput,
) (*transferDisclosurePayload, *transferDisclosureVerificationReport, *transferDisclosureDecodeInput, error) {
	candidates := input.Candidates
	if len(candidates) == 0 {
		candidates = []transferDisclosureEventData{{
			PayloadHex:         input.PayloadHex,
			IsPlaintextPayload: input.IsPlaintextPayload,
		}}
	}

	var disclosureKey privacycrypto.SecretScalar
	var disclosureKeyErr error
	var triedDisclosureKey bool
	var lastErr error
	for _, candidate := range candidates {
		candidateInput := *input
		candidateInput.PayloadHex = candidate.PayloadHex
		candidateInput.IsPlaintextPayload = candidate.IsPlaintextPayload
		candidateInput.Candidates = nil
		candidateInput.MessageIndex = candidate.MessageIndex
		candidateInput.EventIndex = candidate.EventIndex

		if input.TxHash != "" {
			digest, err := hex.DecodeString(candidate.DisclosureDigestHex)
			if err != nil || privacyfield.ValidateCanonicalBytes32(digest) != nil {
				lastErr = fmt.Errorf("a canonical on-chain disclosure digest is required")
				continue
			}
		}

		var payload *transferDisclosurePayload
		var err error
		if candidateInput.IsPlaintextPayload {
			payload, err = decodePublicTransferDisclosurePayload(candidateInput.PayloadHex)
		} else {
			if !triedDisclosureKey {
				disclosureKey, disclosureKeyErr = resolveDisclosurePrivateKeyFromCmd(cmd)
				triedDisclosureKey = true
			}
			if disclosureKeyErr != nil {
				lastErr = disclosureKeyErr
				continue
			}
			payload, err = privacydisclosure.DecryptPayloadHex(candidateInput.PayloadHex, disclosureKey)
		}
		if err != nil {
			lastErr = err
			continue
		}

		if input.TxHash != "" && !candidate.matchesOutput(payload) {
			lastErr = fmt.Errorf("disclosure payload does not match the on-chain plane, output index, or commitment")
			continue
		}
		verification, err := verifyTransferDisclosurePayload(payload, candidate.DisclosureDigestHex)
		if err != nil {
			lastErr = err
			continue
		}

		return payload, verification, &candidateInput, nil
	}

	if lastErr != nil && len(input.Candidates) > 1 {
		return nil, nil, nil, fmt.Errorf("failed to decode and verify any disclosure payload from tx %s with the available disclosure key: %w", input.TxHash, lastErr)
	}
	if lastErr != nil {
		return nil, nil, nil, lastErr
	}
	return nil, nil, nil, fmt.Errorf("no disclosure payload candidates were available")
}

func (candidate transferDisclosureEventData) matchesOutput(payload *transferDisclosurePayload) bool {
	if payload.OutputIndex != candidate.OutputIndex || !strings.EqualFold(payload.CommitmentHex, candidate.CommitmentHex) {
		return false
	}
	switch candidate.SelectedPlane {
	case transferDisclosurePlanePublic, transferDisclosurePlaneRecipient:
		return payload.Plane == transferDisclosurePayloadPlaneUser
	case transferDisclosurePlaneSelfView:
		return payload.Plane == transferDisclosurePayloadPlaneSelfView
	case transferDisclosurePlaneAudit:
		return payload.Plane == transferDisclosurePayloadPlaneAudit
	default:
		return false
	}
}

func extractTransferDisclosureEventAttrs(event cmtabci.Event) transferDisclosureEventAttrs {
	var attrs transferDisclosureEventAttrs
	for _, attr := range event.Attributes {
		value := removeQuotes(attr.Value)
		switch attr.Key {
		case types.AttributeKeyUserDisclosureMode:
			attrs.UserMode = value
		case types.AttributeKeyUserDisclosureDigest:
			attrs.UserDigestHex = value
		case types.AttributeKeyUserDisclosurePayload:
			attrs.UserPayloadHex = value
		case types.AttributeKeyAuditDisclosureDigest:
			attrs.AuditDigestHex = value
		case types.AttributeKeyAuditDisclosurePayload:
			attrs.AuditPayloadHex = value
		case types.AttributeKeySelfViewDisclosureDigest:
			attrs.SelfViewDigestHex = value
		case types.AttributeKeySelfViewDisclosurePayload:
			attrs.SelfViewPayloadHex = value
		case types.AttributeKeyCommitment1:
			attrs.CommitmentHex = value
		case "msg_index":
			if index, err := strconv.ParseUint(value, 10, 32); err == nil {
				messageIndex := uint32(index)
				attrs.MessageIndex = &messageIndex
			}
		}
	}
	return attrs
}

func decodePublicTransferDisclosurePayload(payloadHex string) (*transferDisclosurePayload, error) {
	return privacydisclosure.DecodePublicPayloadHex(payloadHex)
}

func verifyTransferDisclosurePayload(payload *transferDisclosurePayload, onChainDigestHex string) (*transferDisclosureVerificationReport, error) {
	return privacydisclosure.VerifyPayload(payload, onChainDigestHex)
}

func computeExpectedDisclosureDigest(payload *transferDisclosurePayload) (string, *transferDisclosureVerificationReport, error) {
	return privacydisclosure.ComputeExpectedDisclosureDigest(payload)
}

func disclosureAmountAndAsset(payload *transferDisclosurePayload) (*big.Int, *big.Int, error) {
	return privacydisclosure.DisclosureAmountAndAsset(payload)
}

func buildTransferDisclosureReport(
	payload *transferDisclosurePayload,
	input *transferDisclosureDecodeInput,
	verification *transferDisclosureVerificationReport,
) *transferDisclosureReport {
	return &transferDisclosureReport{
		Source:       disclosureReportSource(payload, input),
		TxHash:       input.TxHash,
		MessageIndex: input.MessageIndex,
		EventIndex:   input.EventIndex,
		Verification: *verification,
		Summary: transferDisclosureSummaryReport{
			Plane:               disclosureReportPlane(payload),
			Delivery:            disclosureReportDelivery(payload, input),
			Policy:              disclosureReportPolicy(payload),
			DisclosedFields:     disclosedFieldsFromPayload(payload),
			Amount:              payload.Amount,
			AssetIDHex:          payload.AssetIDHex,
			FromShieldedAddress: payload.FromShieldedAddress,
			ToShieldedAddress:   payload.ToShieldedAddress,
		},
		Payload: payload,
	}
}

func disclosureReportSource(payload *transferDisclosurePayload, input *transferDisclosureDecodeInput) string {
	if payload.Plane == transferDisclosurePayloadPlaneAudit {
		return "audit_encrypted"
	}
	if payload.Plane == transferDisclosurePayloadPlaneSelfView {
		return "self_view_encrypted"
	}
	if input.IsPlaintextPayload {
		return "public"
	}
	return "recipient_encrypted"
}

func disclosureReportPlane(payload *transferDisclosurePayload) string {
	if payload.Plane == transferDisclosurePayloadPlaneAudit {
		return transferDisclosurePayloadPlaneAudit
	}
	if payload.Plane == transferDisclosurePayloadPlaneSelfView {
		return transferDisclosurePayloadPlaneSelfView
	}
	return transferDisclosurePayloadPlaneUser
}

func disclosureReportDelivery(payload *transferDisclosurePayload, input *transferDisclosureDecodeInput) string {
	if payload.Plane == transferDisclosurePayloadPlaneAudit {
		return "audit-encrypted"
	}
	if payload.Plane == transferDisclosurePayloadPlaneSelfView {
		return "self-view-encrypted"
	}
	if input.IsPlaintextPayload {
		return transferDisclosureModePublic
	}
	return transferDisclosureModeRecipientEncrypted
}

func disclosureReportPolicy(payload *transferDisclosurePayload) string {
	if payload.Plane == transferDisclosurePayloadPlaneAudit {
		return "audit-full"
	}
	if payload.Plane == transferDisclosurePayloadPlaneSelfView {
		return "self-view-full"
	}
	return policyLabel(payload.Policy)
}

func disclosedFieldsFromPayload(payload *transferDisclosurePayload) []string {
	return privacydisclosure.DisclosedFields(payload)
}
