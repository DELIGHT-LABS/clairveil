package crypto

import (
	"crypto/rand"
	"io"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/internal/ctbn254/secretprofile"
)

// CheckWalletProfile checks local transaction preparation support without
// touching a secret. It never enables a remote fallback or audit-key access.
func CheckWalletProfile() error { return secretprofile.CheckWallet() }

// sealWallet samples the protocol's fixed 96-bit AES-GCM nonce. Both backends
// return ciphertext || 128-bit tag. The same frame is used for ECIES and deposits.
func sealWallet(key, plaintext []byte) ([]byte, error) {
	nonce := make([]byte, asymNonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	ciphertext, err := sealWalletGCM(key, nonce, plaintext)
	if err != nil {
		return nil, err
	}
	return append(nonce, ciphertext...), nil
}
