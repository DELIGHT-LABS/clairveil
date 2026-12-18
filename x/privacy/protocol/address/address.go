// Package address implements shielded and account address codecs without the Cosmos SDK.
package address

import (
	"fmt"

	"github.com/consensys/gnark-crypto/ecc/bn254/twistededwards"
	"github.com/cosmos/btcutil/bech32"

	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
)

// ShieldedBech32Prefix is the human-readable prefix for full shielded addresses.
const ShieldedBech32Prefix = "clairs"
const shieldedPubKeyByteLength = privacycrypto.CanonicalPointSize
const shieldedAddressWithViewPayloadLength = shieldedPubKeyByteLength * 2

type ShieldedAddressBundle struct {
	SpendPubKey *twistededwards.PointAffine
	ViewPubKey  *twistededwards.PointAffine
}

func EncodeShieldedAddressWithView(spendPubKey, viewPubKey *twistededwards.PointAffine) (string, error) {
	if err := privacycrypto.ValidatePrimeSubgroupPoint(spendPubKey); err != nil {
		return "", fmt.Errorf("invalid spend public key: %w", err)
	}
	if err := privacycrypto.ValidatePrimeSubgroupPoint(viewPubKey); err != nil {
		return "", fmt.Errorf("invalid view public key: %w", err)
	}

	spendBytes := spendPubKey.Bytes()
	viewBytes := viewPubKey.Bytes()

	payload := make([]byte, 0, shieldedAddressWithViewPayloadLength)
	payload = append(payload, spendBytes[:]...)
	payload = append(payload, viewBytes[:]...)

	return bech32.EncodeFromBase256(ShieldedBech32Prefix, payload)
}

func decodeBech32(text, expectedHRP string) ([]byte, error) {
	// Cosmos SDK accepts up to 1023 characters, including shielded addresses over 90.
	hrp, data, err := bech32.Decode(text, 1023)
	if err != nil {
		return nil, fmt.Errorf("decoding bech32 failed: %w", err)
	}
	payload, err := bech32.ConvertBits(data, 5, 8, false)
	if err != nil {
		return nil, fmt.Errorf("decoding bech32 failed: %w", err)
	}
	if hrp != expectedHRP {
		return nil, fmt.Errorf("invalid prefix: expected %s, got %s", expectedHRP, hrp)
	}
	return payload, nil
}

// DecodeAccount accepts only canonical lowercase Bech32 for the specified account prefix.
func DecodeAccount(text, expectedHRP string) ([]byte, error) {
	if expectedHRP == "" {
		return nil, fmt.Errorf("expected account prefix is required")
	}
	payload, err := decodeBech32(text, expectedHRP)
	if err != nil {
		return nil, err
	}
	if len(payload) == 0 || len(payload) > 255 {
		return nil, fmt.Errorf("invalid account address length: expected 1 to 255 bytes, got %d", len(payload))
	}
	canonical, err := bech32.EncodeFromBase256(expectedHRP, payload)
	if err != nil {
		return nil, err
	}
	if text != canonical {
		return nil, fmt.Errorf("account address must be canonical lowercase bech32")
	}
	return payload, nil
}

func DecodeShieldedAddressBundle(address string) (*ShieldedAddressBundle, error) {
	decodedBytes, err := decodeBech32(address, ShieldedBech32Prefix)
	if err != nil {
		return nil, err
	}

	if len(decodedBytes) != shieldedAddressWithViewPayloadLength {
		return nil, fmt.Errorf("invalid decoded length: expected %d bytes, got %d", shieldedAddressWithViewPayloadLength, len(decodedBytes))
	}

	spendPubKey, err := DecodePublicKey(decodedBytes[:shieldedPubKeyByteLength])
	if err != nil {
		return nil, err
	}

	viewPubKey, err := DecodePublicKey(decodedBytes[shieldedPubKeyByteLength:])
	if err != nil {
		return nil, err
	}

	return &ShieldedAddressBundle{
		SpendPubKey: spendPubKey,
		ViewPubKey:  viewPubKey,
	}, nil
}

// DecodePublicKey validates a compressed shielded public key.
func DecodePublicKey(bz []byte) (*twistededwards.PointAffine, error) {
	pubKey, err := privacycrypto.DecodeCanonicalPoint(bz)
	if err != nil {
		return nil, fmt.Errorf("invalid public key bytes: %w", err)
	}

	return pubKey, nil
}
