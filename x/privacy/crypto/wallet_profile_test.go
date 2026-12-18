package crypto

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/internal/ctbn254/secretprofile"
	"github.com/stretchr/testify/require"
)

// Same AES-256-GCM known answer on the native and browser paths. No secrets
// are loaded from the wallet. Only public all-zero test material is used.
func TestWalletGCMInterop(t *testing.T) {
	require.NoError(t, CheckWalletProfile())
	key, nonce, plain := make([]byte, 32), make([]byte, 12), make([]byte, 16)
	want, err := hex.DecodeString("cea7403d4d606b6e074ec5d3baf39d18d0d1c8a799996bf0265b98b5d48ab919")
	require.NoError(t, err)
	got, err := sealWalletGCM(key, nonce, plain)
	require.NoError(t, err)
	require.Equal(t, want, got)
	opened, err := openWalletGCM(key, nonce, want)
	require.NoError(t, err)
	require.Equal(t, plain, opened)
	want[31] ^= 1
	opened, err = openWalletGCM(key, nonce, want)
	require.Error(t, err)
	require.Nil(t, opened)

	if secretprofile.Check() != nil {
		raw := make([]byte, 32)
		raw[31] = 1
		_, err = ImportAuditSecretKeyBE32(raw)
		require.ErrorIs(t, err, ErrUnsupportedSecretProfile)
		_, err = SampleAuditSecretKey(bytes.NewReader(raw))
		require.ErrorIs(t, err, ErrUnsupportedSecretProfile)
	}
}
