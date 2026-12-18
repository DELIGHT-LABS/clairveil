package note_test

import (
	"bytes"
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/amount"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/protocol"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/protocol/note"
)

func TestWalletNoteV1Golden(t *testing.T) {
	// Public coordinates and expected values from the v0.6.1 wallet vectors.
	field := func(s string) privacycrypto.FieldValue {
		t.Helper()
		raw, err := hex.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		f, err := privacycrypto.ParseFieldValueBE32(raw)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	// A noncanonical draw must be rejected, then the next draw must be used intact.
	randomness := privacycrypto.FieldValueFromUint64(0x1b05f9).Bytes()
	draws := append(bytes.Repeat([]byte{0xff}, 32), randomness[:]...)
	n, err := note.NewRandomSecretNoteV1(bytes.NewReader(draws),
		field("08551d7746f8249cad179e3978c6989c2b938a1e62dc62de903a2cabbd18c3fd"),
		field("19f43280204f94f3118bdc56e15149895cf5a6f24ef383050c44fd35edcaa929"),
		field("2e9c01194cac32127f05907eba6242cfda07838e01ccdd59703b472bc66bc980"),
		field("077a1afc234decafa935f924cd4f25509bcd8b81f61cb43b3066ca2f0437f236"),
		amount.FromUint64(7), note.ComputeSecretAssetIDV1("uclair"), "golden-vector")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := note.MarshalSecretNotePlaintextV1(n)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprintf("%x", sha256.Sum256(raw)) != "0f93504131d80142297d5c09f4441e537e5b18a342f6d89e9c76a525d9c50b9e" {
		t.Fatal("note encoding changed")
	}
	decoded, err := note.UnmarshalSecretNotePlaintextV1(raw)
	if err != nil {
		t.Fatal(err)
	}
	c, err := decoded.CommitmentV1()
	if err != nil || !c.Equal(field("2a1e6d82d85daa4492b715757f758a1902fe07cddfcf52ac47aee47b489a58b4")) {
		t.Fatal("commitment mismatch", err)
	}
	nf, err := decoded.NullifierV1()
	if err != nil || !nf.Equal(field("10c686f41406a64f3132cbb11c2ce925443e220e0c48766538988500da1312eb")) {
		t.Fatal("nullifier mismatch", err)
	}
}

func TestSecretTransportsRejectImplicitExport(t *testing.T) {
	for _, v := range []encoding.TextMarshaler{
		note.SecretNoteV1{Memo: "private", Amount: amount.FromUint64(12345)},
		note.SecretDisclosurePlaintextV1{Amount: amount.FromUint64(12345)},
	} {
		if s := fmt.Sprintf("%#v", v); !strings.Contains(s, "<redacted>") || strings.Contains(s, "private") || strings.Contains(s, "12345") {
			t.Fatal("secret transport must be redacted")
		}
		if data, err := json.Marshal(v); err == nil || data != nil {
			t.Fatal("unexpected JSON export")
		}
		if data, err := v.MarshalText(); err == nil || data != nil {
			t.Fatal("unexpected text export")
		}
	}
}

func TestTransferDisclosureRejectsUnknownPolicy(t *testing.T) {
	input := note.SecretTransferDisclosureV1Input{
		Policy:   protocol.TransferPrivacyPolicyDiscloseAmountToFrom + 1,
		AssetID:  privacycrypto.FieldValueFromUint64(1),
		Blinding: privacycrypto.FieldValueFromUint64(2),
	}
	if digest, err := note.SecretTransferDisclosureDigestV1(input); err == nil || !digest.IsZero() {
		t.Fatal("accepted unsupported policy")
	}
}

func TestEnvelopeCopiesCiphertext(t *testing.T) {
	const kind = note.EnvelopeUserDisclosureV1
	size, err := note.EncryptedEnvelopeV1Size(kind)
	if err != nil {
		t.Fatal(err)
	}
	ciphertext := bytes.Repeat([]byte{1}, size-note.EncryptedEnvelopeV1HeaderSize)
	envelope, err := note.WrapEncryptedEnvelopeV1(kind, ciphertext)
	if err != nil {
		t.Fatal(err)
	}
	clear(ciphertext)
	if data, err := note.UnwrapEncryptedEnvelopeV1(envelope, note.EnvelopeAuditDisclosureV1); err == nil || data != nil {
		t.Fatal("accepted mismatched disclosure kind")
	}
	decoded, err := note.UnwrapEncryptedEnvelopeV1(envelope, kind)
	if err != nil {
		t.Fatal(err)
	}
	clear(envelope)
	if !bytes.Equal(decoded, bytes.Repeat([]byte{1}, len(ciphertext))) {
		t.Fatal("envelope shares ciphertext storage")
	}
}
