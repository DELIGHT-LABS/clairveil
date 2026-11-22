package scan

import (
	"math/big"
	"testing"

	"github.com/stretchr/testify/require"

	privacyamount "github.com/DELIGHT-LABS/clairveil/x/privacy/amount"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
)

func TestVerifyPrivacyScanDisclosuresSeparatesDigestMismatch(t *testing.T) {
	zero := func() *big.Int { return new(big.Int) }
	plaintext := &privacytypes.DisclosurePlaintextV1{
		Plane: privacytypes.DisclosurePlaneUserV1, OutputIndex: 3,
		Policy: privacytypes.TransferPrivacyPolicyDiscloseAmount, DisclosedFieldBitmap: privacytypes.TransferPrivacyPolicyDiscloseAmount,
		Commitment: big.NewInt(11), Amount: big.NewInt(17), AssetID: big.NewInt(19),
		SenderSpendKeyX: zero(), SenderSpendKeyY: zero(), SenderViewKeyX: zero(), SenderViewKeyY: zero(),
		RecipientSpendKeyX: zero(), RecipientSpendKeyY: zero(), RecipientViewKeyX: zero(), RecipientViewKeyY: zero(),
		DisclosureBlinding: big.NewInt(23),
	}
	encoded, err := privacytypes.MarshalDisclosurePlaintextV1(plaintext)
	require.NoError(t, err)
	digest, err := privacytypes.ComputeBatchUserDisclosureDigestV1(privacytypes.BatchUserDisclosureV1Input{
		OutputIndex: 3, Commitment: plaintext.Commitment, Policy: plaintext.Policy, DisclosedFieldBitmap: plaintext.DisclosedFieldBitmap,
		SelectedAmount: plaintext.Amount, AssetID: plaintext.AssetID,
		SelectedFromSpendKeyX: plaintext.SenderSpendKeyX, SelectedFromSpendKeyY: plaintext.SenderSpendKeyY, SelectedFromViewKeyX: plaintext.SenderViewKeyX, SelectedFromViewKeyY: plaintext.SenderViewKeyY,
		SelectedToSpendKeyX: plaintext.RecipientSpendKeyX, SelectedToSpendKeyY: plaintext.RecipientSpendKeyY, SelectedToViewKeyX: plaintext.RecipientViewKeyX, SelectedToViewKeyY: plaintext.RecipientViewKeyY,
		UserDisclosureBlinding: plaintext.DisclosureBlinding,
	})
	require.NoError(t, err)
	output := &privacytypes.PrivacyScanOutputV2{
		EventType: privacytypes.EventTypeBatchTransferV1, CircuitSetId: privacytypes.AuditFieldCircuitSetID, OutputIndex: 3, Commitment: plaintext.Commitment.FillBytes(make([]byte, 32)),
		UserPrivacyPolicy: plaintext.Policy, UserDisclosureMode: privacytypes.UserDisclosureMode_USER_DISCLOSURE_MODE_PUBLIC.String(),
		UserDisclosurePayload: encoded, UserDisclosureDigest: digest.FillBytes(make([]byte, 32)),
	}
	evidence := VerifyPrivacyScanDisclosures(output, DisclosureKeySet{})
	require.Equal(t, DisclosureVerified, evidence.User.Status)
	require.Equal(t, DisclosureNotAttempted, evidence.Audit.Status)
	require.False(t, evidence.ManualReview)

	output.UserDisclosureDigest[31] ^= 1
	evidence = VerifyPrivacyScanDisclosures(output, DisclosureKeySet{})
	require.Equal(t, DisclosureDigestMismatch, evidence.User.Status)
	require.True(t, evidence.ManualReview)
	require.False(t, evidence.AuditDeliveryFailed)
}

func TestVerifyPrivacyScanDisclosuresMarksAuditDeliveryFailure(t *testing.T) {
	raw := make([]byte, 460) // DisclosurePlaintextV1 plus ECIES overhead.
	envelope, err := privacytypes.WrapEncryptedEnvelopeV1(privacytypes.EnvelopeAuditDisclosureV1, raw)
	require.NoError(t, err)
	output := &privacytypes.PrivacyScanOutputV2{AuditDisclosurePayload: envelope}
	audit, err := privacycrypto.ImportNonzeroScalarBE32(append(make([]byte, 31), 1))
	require.NoError(t, err)
	evidence := VerifyPrivacyScanDisclosures(output, DisclosureKeySet{Audit: &audit})
	require.Equal(t, DisclosureDecryptFailed, evidence.Audit.Status)
	require.True(t, evidence.AuditDeliveryFailed)
	require.True(t, evidence.ManualReview)
	require.Equal(t, "AuditDeliveryFailed", evidence.ManualReviewReason)
}

func TestVerifyPrivacyScanDisclosuresUsesTransferDigests(t *testing.T) {
	field := privacycrypto.FieldValueFromUint64
	policy := privacytypes.TransferPrivacyPolicyDiscloseAmount
	userPlaintext := &privacytypes.SecretDisclosurePlaintextV1{
		Plane: privacytypes.DisclosurePlaneUserV1, Policy: policy, DisclosedFieldBitmap: policy,
		Commitment: field(11), Amount: privacyamount.FromUint64(17), AssetID: field(19), DisclosureBlinding: field(23),
	}
	userEncoded, err := privacytypes.MarshalSecretDisclosurePlaintextV1(userPlaintext)
	require.NoError(t, err)
	userDigest, err := privacytypes.SecretTransferDisclosureDigestV1(privacytypes.SecretTransferDisclosureV1Input{
		Policy: policy, Commitment: userPlaintext.Commitment, Amount: userPlaintext.Amount, AssetID: userPlaintext.AssetID,
		Blinding: userPlaintext.DisclosureBlinding,
	})
	require.NoError(t, err)

	selfViewKey, err := privacycrypto.ImportNonzeroScalarBE32(append(make([]byte, 31), 1))
	require.NoError(t, err)
	pub, err := privacycrypto.PublicKey(selfViewKey)
	require.NoError(t, err)
	x, y, err := privacycrypto.PublicPointFieldValues(*pub)
	require.NoError(t, err)
	fullPlaintext := *userPlaintext
	fullPlaintext.Plane = privacytypes.DisclosurePlaneFullV1
	fullPlaintext.Policy = privacytypes.DisclosureFullMarkerV1
	fullPlaintext.DisclosedFieldBitmap = privacytypes.TransferPrivacyPolicyDiscloseAmountToFrom
	fullPlaintext.SenderSpendKeyX, fullPlaintext.SenderSpendKeyY = x, y
	fullPlaintext.SenderViewKeyX, fullPlaintext.SenderViewKeyY = x, y
	fullPlaintext.RecipientSpendKeyX, fullPlaintext.RecipientSpendKeyY = x, y
	fullPlaintext.RecipientViewKeyX, fullPlaintext.RecipientViewKeyY = x, y
	fullEncoded, err := privacytypes.MarshalSecretDisclosurePlaintextV1(&fullPlaintext)
	require.NoError(t, err)
	fullDigest, err := privacytypes.SecretFullTransferDisclosureDigestV1(privacytypes.SecretFullTransferDisclosureV1Input{
		Commitment: fullPlaintext.Commitment, Amount: fullPlaintext.Amount, AssetID: fullPlaintext.AssetID,
		Blinding: fullPlaintext.DisclosureBlinding, FromSpendPubKeyX: x, FromSpendPubKeyY: y, FromViewPubKeyX: x, FromViewPubKeyY: y,
		ToSpendPubKeyX: x, ToSpendPubKeyY: y, ToViewPubKeyX: x, ToViewPubKeyY: y,
	})
	require.NoError(t, err)
	encrypted, err := privacycrypto.AsymEncrypt(fullEncoded, *pub)
	require.NoError(t, err)
	selfViewPayload, err := privacytypes.WrapEncryptedEnvelopeV1(privacytypes.EnvelopeSelfViewDisclosureV1, encrypted)
	require.NoError(t, err)
	commitment, userHash, fullHash := userPlaintext.Commitment.Bytes(), userDigest.Bytes(), fullDigest.Bytes()
	output := &privacytypes.PrivacyScanOutputV2{
		EventType: privacytypes.EventTypeShieldedTransfer, CircuitSetId: privacytypes.AuditFieldCircuitSetID,
		Commitment: commitment[:], UserPrivacyPolicy: policy, UserDisclosureMode: privacytypes.UserDisclosureMode_USER_DISCLOSURE_MODE_PUBLIC.String(),
		UserDisclosurePayload: userEncoded, UserDisclosureDigest: userHash[:],
		SelfViewDisclosurePayload: selfViewPayload, FullDisclosureDigest: fullHash[:],
	}
	evidence := VerifyPrivacyScanDisclosures(output, DisclosureKeySet{SelfView: &selfViewKey})
	require.Equal(t, DisclosureVerified, evidence.User.Status)
	require.Equal(t, DisclosureVerified, evidence.SelfView.Status)
	require.Equal(t, DisclosureNotAttempted, evidence.Audit.Status)
	require.False(t, evidence.ManualReview)

	auditPayload, err := privacytypes.WrapEncryptedEnvelopeV1(privacytypes.EnvelopeAuditDisclosureV1, encrypted)
	require.NoError(t, err)
	output.AuditDisclosurePayload = auditPayload
	evidence = VerifyPrivacyScanDisclosures(output, DisclosureKeySet{Audit: &selfViewKey})
	require.Equal(t, DisclosureInvalid, evidence.Audit.Status)
	require.True(t, evidence.ManualReview)

	output.CircuitSetId = privacytypes.ActiveCircuitSetID
	evidence = VerifyPrivacyScanDisclosures(output, DisclosureKeySet{Audit: &selfViewKey, SelfView: &selfViewKey})
	require.Equal(t, DisclosureVerified, evidence.User.Status)
	require.Equal(t, DisclosureVerified, evidence.Audit.Status)
	require.Equal(t, DisclosureVerified, evidence.SelfView.Status)
	require.False(t, evidence.ManualReview)
}
