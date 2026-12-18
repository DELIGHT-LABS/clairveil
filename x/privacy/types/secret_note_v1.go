package types

import (
	"fmt"
	"io"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/amount"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/protocol/note"
)

// SecretNoteV1 keeps ToProverWitnessV1 local to the prover adapter. All wallet
// operations, including redaction and serialization guards, belong to note.
type SecretNoteV1 note.SecretNoteV1

func (n SecretNoteV1) Format(state fmt.State, verb rune) {
	note.SecretNoteV1(n).Format(state, verb)
}

func (n SecretNoteV1) MarshalJSON() ([]byte, error) {
	return note.SecretNoteV1(n).MarshalJSON()
}

func (n SecretNoteV1) MarshalText() ([]byte, error) {
	return note.SecretNoteV1(n).MarshalText()
}

func (n SecretNoteV1) CommitmentV1() (privacycrypto.FieldValue, error) {
	return note.SecretNoteV1(n).CommitmentV1()
}

func (n SecretNoteV1) NullifierV1() (privacycrypto.FieldValue, error) {
	return note.SecretNoteV1(n).NullifierV1()
}

func (n SecretNoteV1) AssetIDHex() string {
	return note.SecretNoteV1(n).AssetIDHex()
}

func (n SecretNoteV1) ValidateV1() error {
	return note.SecretNoteV1(n).ValidateV1()
}

func ComputeSecretAssetIDV1(canonicalDenom string) privacycrypto.FieldValue {
	return note.ComputeSecretAssetIDV1(canonicalDenom)
}

func NewSecretNoteV1(
	spendX, spendY, viewX, viewY privacycrypto.FieldValue,
	amount amount.Amount128,
	assetID, randomness privacycrypto.FieldValue,
	memo string,
) (*SecretNoteV1, error) {
	n, err := note.NewSecretNoteV1(spendX, spendY, viewX, viewY, amount, assetID, randomness, memo)
	return (*SecretNoteV1)(n), err
}

func NewRandomSecretNoteV1(
	reader io.Reader,
	spendX, spendY, viewX, viewY privacycrypto.FieldValue,
	amount amount.Amount128,
	assetID privacycrypto.FieldValue,
	memo string,
) (*SecretNoteV1, error) {
	n, err := note.NewRandomSecretNoteV1(reader, spendX, spendY, viewX, viewY, amount, assetID, memo)
	return (*SecretNoteV1)(n), err
}

func SecretNoteCommitmentV1(n SecretNoteV1) (privacycrypto.FieldValue, error) {
	return note.SecretNoteCommitmentV1(note.SecretNoteV1(n))
}

func SecretNoteNullifierV1(n SecretNoteV1, commitment privacycrypto.FieldValue) (privacycrypto.FieldValue, error) {
	return note.SecretNoteNullifierV1(note.SecretNoteV1(n), commitment)
}

type SecretTransferDisclosureV1Input = note.SecretTransferDisclosureV1Input
type SecretFullTransferDisclosureV1Input = note.SecretFullTransferDisclosureV1Input
type SecretBatchUserDisclosureV1Input = note.SecretBatchUserDisclosureV1Input
type SecretBatchFullDisclosureV1Input = note.SecretBatchFullDisclosureV1Input
type SecretDisclosurePlaintextV1 = note.SecretDisclosurePlaintextV1

func SecretTransferDisclosureDigestV1(input SecretTransferDisclosureV1Input) (privacycrypto.FieldValue, error) {
	// Preserve the SDK invalid-request error for unsupported policies.
	if err := validateTransferDisclosurePolicy(input.Policy); err != nil {
		return privacycrypto.FieldValue{}, err
	}
	return note.SecretTransferDisclosureDigestV1(input)
}

func SecretFullTransferDisclosureDigestV1(input SecretFullTransferDisclosureV1Input) (privacycrypto.FieldValue, error) {
	return note.SecretFullTransferDisclosureDigestV1(input)
}

func SecretBatchUserDisclosureDigestV1(input SecretBatchUserDisclosureV1Input) (privacycrypto.FieldValue, error) {
	return note.SecretBatchUserDisclosureDigestV1(input)
}

func SecretBatchFullDisclosureDigestV1(input SecretBatchFullDisclosureV1Input) (privacycrypto.FieldValue, error) {
	return note.SecretBatchFullDisclosureDigestV1(input)
}

func MarshalSecretDisclosurePlaintextV1(payload *SecretDisclosurePlaintextV1) ([]byte, error) {
	return note.MarshalSecretDisclosurePlaintextV1(payload)
}

func UnmarshalSecretDisclosurePlaintextV1(encoded []byte) (*SecretDisclosurePlaintextV1, error) {
	return note.UnmarshalSecretDisclosurePlaintextV1(encoded)
}

func MarshalSecretNotePlaintextV1(n *SecretNoteV1) ([]byte, error) {
	return note.MarshalSecretNotePlaintextV1((*note.SecretNoteV1)(n))
}

func UnmarshalSecretNotePlaintextV1(encoded []byte) (*SecretNoteV1, error) {
	n, err := note.UnmarshalSecretNotePlaintextV1(encoded)
	return (*SecretNoteV1)(n), err
}

func DomainFieldValueV1(label string) privacycrypto.FieldValue {
	return note.DomainFieldValueV1(label)
}

func Amount128FieldValue(value amount.Amount128) privacycrypto.FieldValue {
	return note.Amount128FieldValue(value)
}
