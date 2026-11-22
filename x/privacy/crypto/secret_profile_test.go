package crypto

import (
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSecretFacadesRejectDisabledAcceleration(t *testing.T) {
	sk := scalarFromByte(t, 7)
	pub, err := PublicKey(sk)
	require.NoError(t, err)
	ciphertext, err := AsymEncrypt([]byte("private"), *pub)
	require.NoError(t, err)
	seedCiphertext, err := Encrypt([]byte("private"), make([]byte, 32))
	require.NoError(t, err)
	t.Setenv("GODEBUG", "cpu.all=off")
	_, err = DeriveIdentityScalarSeed32([32]byte{})
	require.Error(t, err)
	_, err = PublicKey(sk)
	require.Error(t, err)
	_, err = LegacyMiMCHash(FieldValueFromUint64(1))
	require.Error(t, err)
	_, err = SignOwnerIntent([32]byte{}, sk, nil)
	require.Error(t, err)
	out, err := AsymEncrypt([]byte("private"), *pub)
	require.Error(t, err)
	require.Nil(t, out)
	out, err = AsymDecrypt(ciphertext, sk)
	require.Error(t, err)
	require.Nil(t, out)
	out, err = Encrypt([]byte("private"), make([]byte, 32))
	require.Error(t, err)
	require.Nil(t, out)
	out, err = Decrypt(seedCiphertext, make([]byte, 32))
	require.Error(t, err)
	require.Nil(t, out)
}

func TestEncryptRejectsEmptySecret(t *testing.T) {
	for _, secret := range [][]byte{nil, {}} {
		ciphertext, err := Encrypt([]byte("recovery note"), secret)
		require.ErrorContains(t, err, "secret seed is empty")
		require.Nil(t, ciphertext)
	}
}

func TestDecryptLegacyRecoveryWithEmptySeed(t *testing.T) {
	// Compatibility frame for a fixed recovery note under the legacy empty-seed derivation.
	wire, err := hex.DecodeString("00000000000000000000000065561654169c3b63afc83cefddff31e60d8fe765c1a6eef239ecdb97262d180e329656d6")
	require.NoError(t, err)
	note, err := Decrypt(wire, nil)
	require.NoError(t, err)
	require.Equal(t, []byte("legacy recovery note"), note)
}
