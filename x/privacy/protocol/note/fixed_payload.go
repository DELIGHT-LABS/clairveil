package note

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"

	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
)

const (
	FixedPayloadVersionV1 = "privacy-fixed-v2"

	FixedBinaryVersionV1 uint16 = 2
	NoteMemoCapacityV1          = 128

	NotePlaintextV1Size           = 358
	DisclosurePlaintextV1Size     = 400
	EncryptedEnvelopeV1HeaderSize = 20

	symmetricEnvelopeOverheadV1 = 12 + 16
	eciesEnvelopeOverheadV1     = privacycrypto.CanonicalPointSize + 12 + 16
)

var (
	notePlaintextV1DomainTag       = fixedDomainTagV1("clairveil.note-plaintext.v2")
	disclosurePlaintextV1DomainTag = fixedDomainTagV1("clairveil.disclosure-plaintext.v2")
	encryptedEnvelopeV1DomainTag   = fixedDomainTagV1("clairveil.encrypted-envelope.v2")
)

type DisclosurePlaneV1 uint8

const (
	DisclosurePlaneUserV1  DisclosurePlaneV1 = 1
	DisclosurePlaneFullV1  DisclosurePlaneV1 = 2
	DisclosureFullMarkerV1 uint32            = math.MaxUint32
)

// NotePlaintextV1DomainTag returns a copy for the legacy plaintext codec.
func NotePlaintextV1DomainTag() [16]byte { return notePlaintextV1DomainTag }

// DisclosurePlaintextV1DomainTag returns a copy for the legacy plaintext codec.
func DisclosurePlaintextV1DomainTag() [16]byte { return disclosurePlaintextV1DomainTag }

type EncryptedEnvelopeKindV1 uint8

const (
	EnvelopeDepositNoteV1        EncryptedEnvelopeKindV1 = 1
	EnvelopeTransferNoteV1       EncryptedEnvelopeKindV1 = 2
	EnvelopeUserDisclosureV1     EncryptedEnvelopeKindV1 = 3
	EnvelopeAuditDisclosureV1    EncryptedEnvelopeKindV1 = 4
	EnvelopeSelfViewDisclosureV1 EncryptedEnvelopeKindV1 = 5
)

func WrapEncryptedEnvelopeV1(kind EncryptedEnvelopeKindV1, cipherText []byte) ([]byte, error) {
	expected, err := encryptedCiphertextSizeV1(kind)
	if err != nil {
		return nil, err
	}
	if len(cipherText) != expected {
		return nil, fmt.Errorf("encrypted envelope kind %d ciphertext must be exactly %d bytes, got %d", kind, expected, len(cipherText))
	}
	result := make([]byte, EncryptedEnvelopeV1HeaderSize+expected)
	copy(result[:16], encryptedEnvelopeV1DomainTag[:])
	binary.BigEndian.PutUint16(result[16:18], FixedBinaryVersionV1)
	result[18] = byte(kind)
	// result[19] is reserved zero.
	copy(result[EncryptedEnvelopeV1HeaderSize:], cipherText)
	return result, nil
}

func UnwrapEncryptedEnvelopeV1(encoded []byte, expectedKind EncryptedEnvelopeKindV1) ([]byte, error) {
	kind, cipherText, err := DecodeEncryptedEnvelopeV1(encoded)
	if err != nil {
		return nil, err
	}
	if kind != expectedKind {
		return nil, fmt.Errorf("encrypted envelope kind mismatch: got %d, expected %d", kind, expectedKind)
	}
	return cipherText, nil
}

// DecodeEncryptedEnvelopeV1 validates the domain/version/kind/reserved byte
// and the exact ciphertext length before returning a detached copy.
func DecodeEncryptedEnvelopeV1(encoded []byte) (EncryptedEnvelopeKindV1, []byte, error) {
	if len(encoded) < EncryptedEnvelopeV1HeaderSize {
		return 0, nil, fmt.Errorf("encrypted envelope is shorter than the %d-byte header", EncryptedEnvelopeV1HeaderSize)
	}
	if !bytes.Equal(encoded[:16], encryptedEnvelopeV1DomainTag[:]) {
		return 0, nil, fmt.Errorf("invalid encrypted envelope domain tag")
	}
	if version := binary.BigEndian.Uint16(encoded[16:18]); version != FixedBinaryVersionV1 {
		return 0, nil, fmt.Errorf("unsupported encrypted envelope version %d", version)
	}
	kind := EncryptedEnvelopeKindV1(encoded[18])
	expectedCiphertext, err := encryptedCiphertextSizeV1(kind)
	if err != nil {
		return 0, nil, err
	}
	expectedLength := EncryptedEnvelopeV1HeaderSize + expectedCiphertext
	if len(encoded) != expectedLength {
		return 0, nil, fmt.Errorf("encrypted envelope kind %d must be exactly %d bytes, got %d", kind, expectedLength, len(encoded))
	}
	if encoded[19] != 0 {
		return 0, nil, fmt.Errorf("encrypted envelope reserved byte must be zero")
	}
	return kind, append([]byte(nil), encoded[EncryptedEnvelopeV1HeaderSize:]...), nil
}

func EncryptedEnvelopeV1Size(kind EncryptedEnvelopeKindV1) (int, error) {
	cipherTextSize, err := encryptedCiphertextSizeV1(kind)
	if err != nil {
		return 0, err
	}
	return EncryptedEnvelopeV1HeaderSize + cipherTextSize, nil
}

func encryptedCiphertextSizeV1(kind EncryptedEnvelopeKindV1) (int, error) {
	switch kind {
	case EnvelopeDepositNoteV1:
		return NotePlaintextV1Size + symmetricEnvelopeOverheadV1, nil
	case EnvelopeTransferNoteV1:
		return NotePlaintextV1Size + eciesEnvelopeOverheadV1, nil
	case EnvelopeUserDisclosureV1, EnvelopeAuditDisclosureV1, EnvelopeSelfViewDisclosureV1:
		return DisclosurePlaintextV1Size + eciesEnvelopeOverheadV1, nil
	default:
		return 0, fmt.Errorf("unsupported encrypted envelope kind %d", kind)
	}
}

func fixedDomainTagV1(label string) [16]byte {
	sum := sha256.Sum256([]byte(label))
	var result [16]byte
	copy(result[:], sum[:16])
	return result
}

func putFixedBytes(dst []byte, offset int, value []byte) int {
	copy(dst[offset:offset+len(value)], value)
	return offset + len(value)
}
