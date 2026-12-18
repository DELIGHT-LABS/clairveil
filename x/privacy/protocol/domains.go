// Package protocol holds the chain-independent domains, public hashes and
// vector commitments shared by v0.6.1 circuits, the chain and wallet SDK.
package protocol

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math/big"

	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	"github.com/consensys/gnark-crypto/ecc/bn254/fr"
)

const (
	// FieldDomainV1ByteDomain is the byte-level prefix used to derive every
	// NoteV1 field-domain constant. Labels are length-prefixed so concatenated
	// inputs cannot alias one another.
	FieldDomainV1ByteDomain = "clairveil.field-domain.v1"
	AssetIDV1ByteDomain     = "clairveil.asset-id.v1"

	NoteCommitmentV1FieldDomain = "clairveil.note-commitment.v1"
	NoteNullifierV1FieldDomain  = "clairveil.note-nullifier.v1"
	NoteTreeNodeV1FieldDomain   = "clairveil.note-tree-node.v1"
)

const (
	TransferIntentV2FieldDomain = "CLAIRVEIL_TRANSFER_INTENT_V2"
	SpendIntentV2FieldDomain    = "CLAIRVEIL_SPEND_INTENT_V2"
	NullifierSetV1FieldDomain   = "CLAIRVEIL_NULLIFIER_SET_V1"
	CommitmentSetV1FieldDomain  = "CLAIRVEIL_COMMITMENT_SET_V1"

	JoinSplit2x2V2CircuitKindFieldDomain = "CLAIRVEIL_JOINSPLIT_2X2_V2"
	SpendV2CircuitKindFieldDomain        = "CLAIRVEIL_SPEND_V2"
)

const (
	TransferPrivacyPolicyAllPrivate           uint32 = 0
	TransferPrivacyPolicyDiscloseAmount       uint32 = 1
	TransferPrivacyPolicyDiscloseTo           uint32 = 2
	TransferPrivacyPolicyDiscloseFrom         uint32 = 4
	TransferPrivacyPolicyDiscloseAmountTo     uint32 = TransferPrivacyPolicyDiscloseAmount | TransferPrivacyPolicyDiscloseTo
	TransferPrivacyPolicyDiscloseAmountFrom   uint32 = TransferPrivacyPolicyDiscloseAmount | TransferPrivacyPolicyDiscloseFrom
	TransferPrivacyPolicyDiscloseToFrom       uint32 = TransferPrivacyPolicyDiscloseTo | TransferPrivacyPolicyDiscloseFrom
	TransferPrivacyPolicyDiscloseAmountToFrom uint32 = TransferPrivacyPolicyDiscloseAmount | TransferPrivacyPolicyDiscloseTo | TransferPrivacyPolicyDiscloseFrom
)

const TransferDisclosureRecipientOutputIndex uint32 = 0
const TransferAuditDisclosureDomain uint32 = 255

const (
	TransferUserDisclosureV2FieldDomain = "CLAIRVEIL_USER_DISCLOSURE_V2"
	TransferFullDisclosureV2FieldDomain = "CLAIRVEIL_FULL_DISCLOSURE_V2"
)

const (
	BatchJoinSplitV1MaxInputs  uint32 = 16
	BatchJoinSplitV1MaxOutputs uint32 = 32
	AuditKeyIDV1MaxBytes              = 64

	BatchTransferIntentV1DomainLabel     = "clairveil.batch-transfer-intent.v1"
	BatchEffectV1ByteDomain              = "clairveil.batch-effect.v1"
	BatchUserDisclosureV2DomainLabel     = "clairveil.user-disclosure.v2"
	BatchUserDisclosureLeafV1DomainLabel = "clairveil.user-disclosure-leaf.v1"
	BatchFullDisclosureV2DomainLabel     = "clairveil.full-disclosure.v2"
)

// DomainFieldV1 derives a BN254 scalar-field domain constant as
// SHA-256("clairveil.field-domain.v1" || u32be(len(label)) || label) mod Fr.
// Protocol labels are fixed, short ASCII strings and therefore always fit in
// the required u32 length prefix.
func DomainFieldV1(label string) *big.Int {
	h := sha256.New()
	_, _ = h.Write([]byte(FieldDomainV1ByteDomain))
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(label)))
	_, _ = h.Write(length[:])
	_, _ = h.Write([]byte(label))

	result := new(big.Int).SetBytes(h.Sum(nil))
	return result.Mod(result, fr.Modulus())
}

// ComputeAssetIDV1 maps a canonical Cosmos denom to the single field element
// used by NoteV1:
//
//	SHA-256("clairveil.asset-id.v1" || u32be(len(denom)) || denom) mod Fr.
//
// Callers at user or consensus boundaries must validate that canonicalDenom
// satisfies the existing Cosmos denom contract before calling this helper.
func ComputeAssetIDV1(canonicalDenom string) *big.Int {
	h := sha256.New()
	_, _ = h.Write([]byte(AssetIDV1ByteDomain))
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(canonicalDenom)))
	_, _ = h.Write(length[:])
	_, _ = h.Write([]byte(canonicalDenom))

	result := new(big.Int).SetBytes(h.Sum(nil))
	return result.Mod(result, fr.Modulus())
}

func ComputeNoteTreeNodeV1(level uint32, left, right *big.Int) *big.Int {
	return privacycrypto.MimcHash(
		DomainFieldV1(NoteTreeNodeV1FieldDomain),
		new(big.Int).SetUint64(uint64(level)),
		left,
		right,
	)
}

func ValidateIntentFieldElement(name string, value *big.Int) error {
	if value == nil {
		return fmt.Errorf("%s is required", name)
	}
	if value.Sign() < 0 || value.Cmp(fr.Modulus()) >= 0 {
		return fmt.Errorf("%s must be a canonical BN254 field element", name)
	}
	return nil
}
