package types

import (
	"github.com/consensys/gnark-crypto/ecc/bn254/twistededwards"

	clairveiltypes "github.com/DELIGHT-LABS/clairveil/types"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/protocol/address"
)

// ShieldedBech32Prefix is the human-readable prefix for full shielded addresses.
const ShieldedBech32Prefix = clairveiltypes.ShieldedBech32Prefix

type ShieldedAddressBundle = address.ShieldedAddressBundle

func EncodeShieldedAddressWithView(spendPubKey, viewPubKey *twistededwards.PointAffine) (string, error) {
	return address.EncodeShieldedAddressWithView(spendPubKey, viewPubKey)
}

func DecodeShieldedAddressBundle(text string) (*ShieldedAddressBundle, error) {
	return address.DecodeShieldedAddressBundle(text)
}

func decodePublicKey(bz []byte) (*twistededwards.PointAffine, error) {
	return address.DecodePublicKey(bz)
}
