//go:build !js || !wasm || !clairveil_wallet || purego

package crypto

import (
	"crypto/aes"
	"crypto/cipher"
)

func walletGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func sealWalletGCM(key, nonce, plaintext []byte) ([]byte, error) {
	gcm, err := walletGCM(key)
	if err != nil {
		return nil, err
	}
	return gcm.Seal(nil, nonce, plaintext, nil), nil
}

func openWalletGCM(key, nonce, ciphertext []byte) ([]byte, error) {
	gcm, err := walletGCM(key)
	if err != nil {
		return nil, err
	}
	return gcm.Open(nil, nonce, ciphertext, nil)
}
