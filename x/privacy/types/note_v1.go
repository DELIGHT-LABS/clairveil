package types

import (
	"fmt"
	"math/big"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/protocol"

	"github.com/consensys/gnark-crypto/ecc/bn254/fr"

	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
)

const (
	// FieldDomainV1ByteDomain is the byte-level prefix used to derive every
	// NoteV1 field-domain constant. Labels are length-prefixed so concatenated
	// inputs cannot alias one another.
	FieldDomainV1ByteDomain = protocol.FieldDomainV1ByteDomain
	AssetIDV1ByteDomain     = protocol.AssetIDV1ByteDomain

	NoteCommitmentV1FieldDomain = protocol.NoteCommitmentV1FieldDomain
	NoteNullifierV1FieldDomain  = protocol.NoteNullifierV1FieldDomain
	NoteTreeNodeV1FieldDomain   = protocol.NoteTreeNodeV1FieldDomain
)

func DomainFieldV1(label string) *big.Int { return protocol.DomainFieldV1(label) }

func ComputeAssetIDV1(canonicalDenom string) *big.Int {
	return protocol.ComputeAssetIDV1(canonicalDenom)
}

func ComputeNoteCommitmentV1(
	spendPubKeyX, spendPubKeyY *big.Int,
	viewPubKeyX, viewPubKeyY *big.Int,
	amount, assetID, randomness *big.Int,
) *big.Int {
	return privacycrypto.MimcHash(
		DomainFieldV1(NoteCommitmentV1FieldDomain),
		spendPubKeyX,
		spendPubKeyY,
		viewPubKeyX,
		viewPubKeyY,
		amount,
		assetID,
		randomness,
	)
}

func ComputeNoteNullifierV1(
	commitment, randomness, spendPubKeyX, spendPubKeyY *big.Int,
) *big.Int {
	return privacycrypto.MimcHash(
		DomainFieldV1(NoteNullifierV1FieldDomain),
		commitment,
		randomness,
		spendPubKeyX,
		spendPubKeyY,
	)
}

func ComputeNoteTreeNodeV1(level uint32, left, right *big.Int) *big.Int {
	return protocol.ComputeNoteTreeNodeV1(level, left, right)
}

// EmptyNoteTreeRootsV1 returns empty[0..depth], where empty[0] is the literal
// zero leaf and every higher entry is the exact level-separated NoteV1 node.
func EmptyNoteTreeRootsV1(depth uint32) []*big.Int {
	roots := make([]*big.Int, depth+1)
	roots[0] = new(big.Int)
	for level := uint32(0); level < depth; level++ {
		roots[level+1] = ComputeNoteTreeNodeV1(level, roots[level], roots[level])
	}
	return roots
}

func EmptyNoteTreeRootV1(depth uint32) *big.Int {
	return EmptyNoteTreeRootsV1(depth)[depth]
}

func validateCanonicalNoteField(name string, value *big.Int) error {
	if value == nil {
		return fmt.Errorf("%s is required", name)
	}
	if value.Sign() < 0 || value.Cmp(fr.Modulus()) >= 0 {
		return fmt.Errorf("%s must be a canonical BN254 field element", name)
	}
	return nil
}
