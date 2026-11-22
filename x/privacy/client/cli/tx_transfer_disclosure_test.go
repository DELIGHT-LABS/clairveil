package cli

import (
	"bytes"
	"context"
	"encoding/hex"
	"strings"
	"testing"

	cmtabci "github.com/cometbft/cometbft/abci/types"
	cmttypes "github.com/cometbft/cometbft/rpc/core/types"
	cmtproto "github.com/cometbft/cometbft/types"
	"github.com/cosmos/cosmos-sdk/client"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"

	privacyamount "github.com/DELIGHT-LABS/clairveil/x/privacy/amount"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	privacyv2 "github.com/DELIGHT-LABS/clairveil/x/privacy/types/v2"
)

func TestBuildTransferDisclosureReportForPublicUserPayload(t *testing.T) {
	payload := &transferDisclosurePayload{
		Plane:      transferDisclosurePayloadPlaneUser,
		Policy:     types.TransferPrivacyPolicyDiscloseAmount,
		Amount:     "7",
		AssetIDHex: "01",
	}
	input := &transferDisclosureDecodeInput{IsPlaintextPayload: true}
	verification := &transferDisclosureVerificationReport{Verified: true}

	report := buildTransferDisclosureReport(payload, input, verification)

	require.Equal(t, "public", report.Source)
	require.Equal(t, "user", report.Summary.Plane)
	require.Equal(t, "public", report.Summary.Delivery)
	require.Equal(t, "amount", report.Summary.Policy)
	require.Equal(t, []string{"amount"}, report.Summary.DisclosedFields)
	require.Equal(t, "01", report.Summary.AssetIDHex)
}

func TestBuildTransferDisclosureReportForAuditPayload(t *testing.T) {
	payload := &transferDisclosurePayload{
		Plane:               transferDisclosurePayloadPlaneAudit,
		Policy:              types.TransferPrivacyPolicyDiscloseAmountToFrom,
		Amount:              "10",
		AssetIDHex:          "02",
		FromShieldedAddress: "clairs1from",
		ToShieldedAddress:   "clairs1to",
	}
	input := &transferDisclosureDecodeInput{}
	verification := &transferDisclosureVerificationReport{Verified: true}

	report := buildTransferDisclosureReport(payload, input, verification)

	require.Equal(t, "audit_encrypted", report.Source)
	require.Equal(t, "audit", report.Summary.Plane)
	require.Equal(t, "audit-encrypted", report.Summary.Delivery)
	require.Equal(t, "audit-full", report.Summary.Policy)
	require.Equal(t, []string{"amount", "from_shielded_address", "to_shielded_address"}, report.Summary.DisclosedFields)
	require.Equal(t, "02", report.Summary.AssetIDHex)
}

func TestBuildTransferDisclosureReportForSelfViewPayload(t *testing.T) {
	payload := &transferDisclosurePayload{
		Plane:               transferDisclosurePayloadPlaneSelfView,
		Policy:              types.TransferPrivacyPolicyDiscloseAmountToFrom,
		Amount:              "10",
		AssetIDHex:          "03",
		FromShieldedAddress: "clairs1from",
		ToShieldedAddress:   "clairs1to",
	}
	input := &transferDisclosureDecodeInput{}
	verification := &transferDisclosureVerificationReport{Verified: true}

	report := buildTransferDisclosureReport(payload, input, verification)

	require.Equal(t, "self_view_encrypted", report.Source)
	require.Equal(t, "self-view", report.Summary.Plane)
	require.Equal(t, "self-view-encrypted", report.Summary.Delivery)
	require.Equal(t, "self-view-full", report.Summary.Policy)
	require.Equal(t, []string{"amount", "from_shielded_address", "to_shielded_address"}, report.Summary.DisclosedFields)
	require.Equal(t, "03", report.Summary.AssetIDHex)
}

func TestNormalizeTransferDisclosurePlaneSupportsSelfViewAliases(t *testing.T) {
	for _, raw := range []string{"self-view", "self", "sender"} {
		plane, err := normalizeTransferDisclosurePlane(raw)
		require.NoError(t, err)
		require.Equal(t, transferDisclosurePlaneSelfView, plane)
	}
}

func TestExtractTransferDisclosureEventCandidatesAutoIncludesEncryptedFallbacks(t *testing.T) {
	txRes := &cmttypes.ResultTx{
		Hash: []byte{0xab, 0xcd},
		TxResult: cmtabci.ExecTxResult{
			Events: []cmtabci.Event{
				{
					Type: types.EventTypeShieldedTransfer,
					Attributes: []cmtabci.EventAttribute{
						{Key: types.AttributeKeyUserDisclosureMode, Value: types.UserDisclosureMode_USER_DISCLOSURE_MODE_RECIPIENT_ENCRYPTED.String()},
						{Key: types.AttributeKeyUserDisclosureDigest, Value: "user-digest"},
						{Key: types.AttributeKeyUserDisclosurePayload, Value: "user-payload"},
						{Key: types.AttributeKeySelfViewDisclosureDigest, Value: "self-view-digest"},
						{Key: types.AttributeKeySelfViewDisclosurePayload, Value: "self-view-payload"},
						{Key: types.AttributeKeyAuditDisclosureDigest, Value: "audit-digest"},
						{Key: types.AttributeKeyAuditDisclosurePayload, Value: "audit-payload"},
					},
				},
			},
		},
	}

	candidates, err := extractTransferDisclosureEventCandidatesFromTx(txRes, transferDisclosurePlaneAuto)
	require.NoError(t, err)
	require.Len(t, candidates, 3)
	require.Equal(t, transferDisclosurePlaneRecipient, candidates[0].SelectedPlane)
	require.Equal(t, transferDisclosurePlaneSelfView, candidates[1].SelectedPlane)
	require.Equal(t, transferDisclosurePlaneAudit, candidates[2].SelectedPlane)
}

func TestExtractAuditV2TransferDisclosureCandidatesFromOutputs(t *testing.T) {
	outputs := []*privacyv2.OutputEffect{
		{
			UserDisclosureMode:        uint32(types.UserDisclosureMode_USER_DISCLOSURE_MODE_RECIPIENT_ENCRYPTED),
			UserDisclosureDigest:      []byte{0x01},
			UserDisclosurePayload:     []byte{0x02},
			SelfFullDisclosureDigest:  []byte{0x03},
			SelfViewDisclosurePayload: []byte{0x04},
		},
		{
			UserDisclosureMode:    uint32(types.UserDisclosureMode_USER_DISCLOSURE_MODE_PUBLIC),
			UserDisclosureDigest:  []byte{0x05},
			UserDisclosurePayload: []byte{0x06},
		},
	}

	candidates := auditV2TransferDisclosureCandidatesFromOutputs(outputs, transferDisclosurePlaneAuto)
	require.Len(t, candidates, 3)
	require.Equal(t, transferDisclosurePlaneRecipient, candidates[0].SelectedPlane)
	require.Equal(t, hex.EncodeToString([]byte{0x02}), candidates[0].PayloadHex)
	require.Equal(t, transferDisclosurePlaneSelfView, candidates[1].SelectedPlane)
	require.Equal(t, transferDisclosurePlanePublic, candidates[2].SelectedPlane)

	publicOnly := auditV2TransferDisclosureCandidatesFromOutputs(outputs, transferDisclosurePlanePublic)
	require.Len(t, publicOnly, 1)
	require.Equal(t, transferDisclosurePlanePublic, publicOnly[0].SelectedPlane)
	require.Equal(t, uint32(1), publicOnly[0].OutputIndex)
}

func TestExtractAuditV2TransferDisclosureCandidatesFromTxRejectsFailedTransaction(t *testing.T) {
	_, err := extractAuditV2TransferDisclosureCandidatesFromTx(client.Context{}, &cmttypes.ResultTx{
		TxResult: cmtabci.ExecTxResult{Code: 7},
	}, transferDisclosurePlaneAuto)

	require.ErrorContains(t, err, "transaction failed on chain with code 7")
}

func TestUserDisclosureModeLabel(t *testing.T) {
	require.Equal(t, "none", userDisclosureModeLabel(types.UserDisclosureMode_USER_DISCLOSURE_MODE_NONE))
	require.Equal(t, "public", userDisclosureModeLabel(types.UserDisclosureMode_USER_DISCLOSURE_MODE_PUBLIC))
	require.Equal(t, "recipient-encrypted", userDisclosureModeLabel(types.UserDisclosureMode_USER_DISCLOSURE_MODE_RECIPIENT_ENCRYPTED))
}

func TestResolveTransferDisclosureCipherTextInputRejectsMixedSources(t *testing.T) {
	cmd := newTransferDisclosureTestCommand(t)
	require.NoError(t, cmd.Flags().Set(flagTransferDisclosureTxHash, "ABCD"))

	_, err := resolveTransferDisclosureCipherTextInput(cmd, []string{"cafe"})

	require.ErrorContains(t, err, "provide either ciphertext_hex or --tx-hash, not both")
}

func TestResolveTransferDisclosureCipherTextInputRequiresSource(t *testing.T) {
	cmd := newTransferDisclosureTestCommand(t)

	_, err := resolveTransferDisclosureCipherTextInput(cmd, nil)

	require.ErrorContains(t, err, "provide ciphertext_hex or set --tx-hash")
}

func TestNormalizeTransferDisclosurePlaneRejectsUnsupportedValue(t *testing.T) {
	_, err := normalizeTransferDisclosurePlane("sideways")

	require.ErrorContains(t, err, "unsupported --disclosure-plane value \"sideways\"")
	require.ErrorContains(t, err, "supported values: auto, public, recipient, self-view, audit")
}

func TestLookupTransferDisclosureCipherTextByTxHashRequiresRPCClient(t *testing.T) {
	_, err := lookupTransferDisclosureCipherTextByTxHash(context.Background(), client.Context{}, "ABCD", transferDisclosurePlaneAuto)

	require.ErrorContains(t, err, "an RPC client is required to look up --tx-hash")
}

func newTransferDisclosureTestCommand(t *testing.T) *cobra.Command {
	t.Helper()

	cmd := &cobra.Command{}
	cmd.Flags().String(flagTransferDisclosureTxHash, "", "")
	cmd.Flags().String(flagTransferDisclosurePlane, transferDisclosurePlaneAuto, "")
	return cmd
}

type disclosureLookupRPC struct {
	client.CometRPC
	result *cmttypes.ResultTx
}

func (rpc disclosureLookupRPC) Tx(_ context.Context, _ []byte, _ bool) (*cmttypes.ResultTx, error) {
	return rpc.result, nil
}

func TestTransferDisclosureTxLookupChecksResultBeforeEvents(t *testing.T) {
	tx := cmtproto.Tx("test transaction")
	differentTx := cmtproto.Tx("different transaction")
	result := cmttypes.ResultTx{Hash: tx.Hash(), Tx: tx, Height: 1}
	tests := []struct {
		name   string
		result *cmttypes.ResultTx
		err    string
	}{
		{"nil", nil, "returned no result"},
		{"failed", &cmttypes.ResultTx{TxResult: cmtabci.ExecTxResult{Code: 7}}, "failed on chain with code 7"},
		{"hash", &cmttypes.ResultTx{Hash: differentTx.Hash(), Tx: tx, Height: 1}, "invalid hash"},
		{"body", &cmttypes.ResultTx{Hash: tx.Hash(), Tx: differentTx, Height: 1}, "invalid hash"},
		{"height", &cmttypes.ResultTx{Hash: tx.Hash(), Tx: tx}, "invalid hash"},
		{"success", &result, "no disclosure payload"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := client.Context{}.WithClient(disclosureLookupRPC{result: tt.result})
			_, err := lookupTransferDisclosureCipherTextByTxHash(context.Background(), ctx, hex.EncodeToString(tx.Hash()), transferDisclosurePlaneAuto)
			require.ErrorContains(t, err, tt.err)
		})
	}
}

func TestTransferDisclosureSelectsLaterEventWithVerifiedDigest(t *testing.T) {
	plain := testAmountDisclosurePlaintext(t)
	publicHex := hex.EncodeToString(plain)
	payload, err := decodePublicTransferDisclosurePayload(publicHex)
	require.NoError(t, err)
	digest, _, err := computeExpectedDisclosureDigest(payload)
	require.NoError(t, err)
	_, local, _, err := decodeAndVerifyTransferDisclosureInput(CmdDecodeTransferDisclosure(),
		&transferDisclosureDecodeInput{PayloadHex: publicHex, IsPlaintextPayload: true})
	require.NoError(t, err)
	require.True(t, local.Verified)
	require.False(t, local.OnChainDisclosureDigestUsed)

	publicEvent := func(messageIndex, digestHex string) cmtabci.Event {
		return cmtabci.Event{Type: types.EventTypeShieldedTransfer, Attributes: []cmtabci.EventAttribute{
			{Key: "msg_index", Value: messageIndex},
			{Key: types.AttributeKeyCommitment1, Value: payload.CommitmentHex},
			{Key: types.AttributeKeyUserDisclosureMode, Value: types.UserDisclosureMode_USER_DISCLOSURE_MODE_PUBLIC.String()},
			{Key: types.AttributeKeyUserDisclosurePayload, Value: publicHex},
			{Key: types.AttributeKeyUserDisclosureDigest, Value: digestHex},
		}}
	}
	tx := cmtproto.Tx("two transfer messages")
	result := &cmttypes.ResultTx{Hash: tx.Hash(), Tx: tx, Height: 1,
		TxResult: cmtabci.ExecTxResult{Events: []cmtabci.Event{publicEvent("0", ""), publicEvent("2", digest)}},
	}
	ctx := client.Context{}.WithClient(disclosureLookupRPC{result: result})
	lookup, err := lookupTransferDisclosureCipherTextByTxHash(context.Background(), ctx, hex.EncodeToString(tx.Hash()), transferDisclosurePlanePublic)
	require.NoError(t, err)
	require.Len(t, lookup.Candidates, 2)
	actual, verification, selected, err := decodeAndVerifyTransferDisclosureInput(CmdDecodeTransferDisclosure(), lookup)
	require.NoError(t, err)
	require.Equal(t, payload, actual)
	require.True(t, verification.OnChainDisclosureDigestMatch)
	require.Equal(t, uint32(2), *selected.MessageIndex)
	require.Equal(t, 1, *selected.EventIndex)
	require.Equal(t, uint32(0), actual.OutputIndex)

	lookup.Candidates = lookup.Candidates[:1]
	_, _, _, err = decodeAndVerifyTransferDisclosureInput(CmdDecodeTransferDisclosure(), lookup)
	require.ErrorContains(t, err, "on-chain disclosure digest is required")

	result.TxResult.Code = 7
	_, err = extractTransferDisclosureEventCandidatesFromTx(result, transferDisclosurePlanePublic)
	require.ErrorContains(t, err, "failed on chain with code 7")
}

func TestTransferDisclosurePrivateKeyComesFromStdin(t *testing.T) {
	const keyHex = "0000000000000000000000000000000000000000000000000000000000000001"
	cmd := CmdDecodeTransferDisclosure()
	require.NoError(t, cmd.Flags().Set(flagTransferDisclosurePrivKeyStdin, "true"))
	cmd.SetIn(strings.NewReader(keyHex + "\r\n"))
	key, err := resolveDisclosurePrivateKeyFromCmd(cmd)
	require.NoError(t, err)
	require.Equal(t, keyHex, scalarToFixedHex(key))

	point, err := privacycrypto.PublicKey(key)
	require.NoError(t, err)
	plain := testAmountDisclosurePlaintext(t)
	rawCipher, err := privacycrypto.AsymEncrypt(plain, *point)
	require.NoError(t, err)
	cipher, err := types.WrapEncryptedEnvelopeV1(types.EnvelopeUserDisclosureV1, rawCipher)
	require.NoError(t, err)
	cmd.SetIn(strings.NewReader(keyHex))
	decoded, verified, _, err := decodeAndVerifyTransferDisclosureInput(cmd, &transferDisclosureDecodeInput{PayloadHex: hex.EncodeToString(cipher)})
	require.NoError(t, err)
	require.Equal(t, "7", decoded.Amount)
	require.True(t, verified.Verified)
	require.False(t, verified.OnChainDisclosureDigestUsed)

	malformed := strings.Repeat("?", 64)
	cmd.SetIn(strings.NewReader(malformed))
	_, err = resolveDisclosurePrivateKeyFromCmd(cmd)
	require.ErrorContains(t, err, "64 hexadecimal characters")
	require.NotContains(t, err.Error(), malformed)

	cmd = CmdDecodeTransferDisclosure()
	var diagnostics bytes.Buffer
	cmd.SetErr(&diagnostics)
	cmd.SetOut(&diagnostics)
	cmd.SetArgs([]string{"--disclosure-privkey=" + keyHex, "00"})
	err = cmd.Execute()
	require.ErrorContains(t, err, "unknown flag: --disclosure-privkey")
	require.NotContains(t, err.Error(), keyHex)
	require.Contains(t, diagnostics.String(), "unknown flag: --disclosure-privkey")
	require.NotContains(t, diagnostics.String(), keyHex)
}

func testAmountDisclosurePlaintext(t *testing.T) []byte {
	t.Helper()
	plain, err := types.MarshalSecretDisclosurePlaintextV1(&types.SecretDisclosurePlaintextV1{
		Plane: types.DisclosurePlaneUserV1, Policy: types.TransferPrivacyPolicyDiscloseAmount,
		DisclosedFieldBitmap: types.TransferPrivacyPolicyDiscloseAmount,
		Commitment:           privacycrypto.FieldValueFromUint64(123), Amount: privacyamount.FromUint64(7),
		AssetID: types.ComputeSecretAssetIDV1("uclair"), DisclosureBlinding: privacycrypto.FieldValueFromUint64(77),
	})
	require.NoError(t, err)
	return plain
}
