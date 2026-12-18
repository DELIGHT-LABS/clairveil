//go:build js && wasm

package crypto

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Run in a main thread, an unisolated worker, or an ordinary WASM build.
func TestWalletWebDenied(t *testing.T) {
	require.ErrorIs(t, CheckWalletProfile(), ErrUnsupportedSecretProfile)
	ciphertext, err := Encrypt([]byte("synthetic"), make([]byte, 32))
	require.ErrorIs(t, err, ErrUnsupportedSecretProfile)
	require.Nil(t, ciphertext)
	_, err = SignOwnerIntent([32]byte{}, SecretScalar{}, nil)
	require.ErrorIs(t, err, ErrUnsupportedSecretProfile)
}
