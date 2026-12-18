package crypto

import (
	"crypto/sha256"
	"crypto/subtle"
	"io"
	"math/big"

	"github.com/consensys/gnark-crypto/ecc/bn254/fr"
	"github.com/consensys/gnark-crypto/ecc/bn254/fr/mimc"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/internal/ctbn254/secretprofile"
)

// MimcHash is the variable-time public/witness compatibility hash. Private
// wallet preimages must use LegacyMiMCHash with fixed FieldValue inputs.
func MimcHash(data ...*big.Int) *big.Int {
	f := mimc.NewMiMC()
	var bFr fr.Element

	for _, d := range data {
		if d == nil {
			d = big.NewInt(0)
		}
		bFr.SetBigInt(d)
		b := bFr.Bytes()
		f.Write(b[:])
	}
	hashBytes := f.Sum(nil)
	return new(big.Int).SetBytes(hashBytes)
}

// HashToField is the public-only legacy MiMC adapter retained for consensus
// verification and differential tests. Secret wallet paths use
// LegacyMiMCHash(FieldValue...) instead.
func HashToField(data ...*big.Int) *big.Int { return MimcHash(data...) }

// Encrypt derives an AES-GCM key from the shared secret seed.
func Encrypt(plaintext []byte, secret []byte) (out []byte, err error) {
	if err = secretprofile.CheckWallet(); err != nil {
		return nil, err
	}
	subtle.WithDataIndependentTiming(func() { out, err = encryptSeed(plaintext, secret) })
	return out, err
}

func encryptSeed(plaintext []byte, secret []byte) ([]byte, error) {
	keyHash := sha256.Sum256(secret)
	defer clear(keyHash[:])

	return sealWallet(keyHash[:], plaintext)
}

func Decrypt(ciphertext []byte, keySeed []byte) (out []byte, err error) {
	if err = secretprofile.CheckWallet(); err != nil {
		return nil, err
	}
	subtle.WithDataIndependentTiming(func() { out, err = decryptSeed(ciphertext, keySeed) })
	return out, err
}

func decryptSeed(ciphertext []byte, keySeed []byte) ([]byte, error) {
	key := sha256.Sum256(keySeed)
	defer clear(key[:])

	if len(ciphertext) < asymNonceSize {
		return nil, io.ErrUnexpectedEOF
	}
	return openWalletGCM(key[:], ciphertext[:asymNonceSize], ciphertext[asymNonceSize:])
}

// HashString maps a string into a canonical BN254 field element.
func HashString(s string) *big.Int {
	h := sha256.Sum256([]byte(s))

	var elem fr.Element
	elem.SetBytes(h[:])

	return elem.BigInt(new(big.Int))
}

// HashStringToField is the public-only spelling used by compatibility KATs.
func HashStringToField(s string) *big.Int { return HashString(s) }
