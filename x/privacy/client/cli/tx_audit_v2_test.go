package cli

import (
	"bytes"
	"testing"
	"time"

	privacyaudit "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/audit"
	privacyprovertransport "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/provertransport"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/auditfield"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	privacyv2 "github.com/DELIGHT-LABS/clairveil/x/privacy/types/v2"
	"github.com/consensys/gnark-crypto/ecc"
	"github.com/consensys/gnark/backend/groth16"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"
)

func TestAutoDummyDepositPreparationCreatesRecoverableSelfZeroNote(t *testing.T) {
	seed := bytes.Repeat([]byte{7}, 32)
	scalar, err := deriveScalarFromSeed(seed)
	require.NoError(t, err)
	spend, err := derivePubKeyFromScalar(scalar)
	require.NoError(t, err)
	_, view, _, err := deriveViewKeys(seed)
	require.NoError(t, err)
	secretWire := [32]byte{31: 23}
	secret, err := privacycrypto.ImportAuditSecretKeyBE32(secretWire[:])
	require.NoError(t, err)
	key, err := privacycrypto.AuditKeyFromSecret(secret)
	require.NoError(t, err)
	from := sdk.AccAddress(bytes.Repeat([]byte{1}, 20))
	prepared, full, err := prepareAuditV2Deposit(privacyaudit.Snapshot{Network: [32]byte{1}, Epoch: 1, Key: key, StateHeight: 1, ArtifactHash: [32]byte{2}}, from, spend, seed, sdk.NewInt64Coin("uclair", 0), time.Now().Add(time.Hour).Unix())
	require.NoError(t, err)
	defer prepared.Clear()
	defer privacyprovertransport.ClearAuditWitness(full)
	require.Equal(t, auditfield.KindDeposit, prepared.Kind())
	require.NotNil(t, full)
	// Message construction is tested here; proof verification uses the runtime.
	var proof bytes.Buffer
	_, err = groth16.NewProof(ecc.BN254).WriteTo(&proof)
	require.NoError(t, err)
	message, err := prepared.BuildMessage(proof.Bytes())
	require.NoError(t, err)
	require.IsType(t, &privacyv2.MsgDeposit{}, message)
	deposit := message.(*privacyv2.MsgDeposit)
	require.Equal(t, "0uclair", deposit.Amount)
	require.Equal(t, from.String(), deposit.Creator)
	cipher, err := privacytypes.UnwrapEncryptedEnvelopeV1(deposit.Output.Ciphertext, privacytypes.EnvelopeDepositNoteV1)
	require.NoError(t, err)
	plain, err := privacycrypto.Decrypt(cipher, seed)
	require.NoError(t, err)
	defer clear(plain)
	note, err := privacytypes.UnmarshalSecretNotePlaintextV1(plain)
	require.NoError(t, err)
	require.Zero(t, note.Amount)
	require.Equal(t, privacytypes.ComputeSecretAssetIDV1("uclair"), note.AssetID)
	spendX, spendY, err := privacycrypto.PublicPointFieldValues(*spend)
	require.NoError(t, err)
	viewX, viewY, err := privacycrypto.PublicPointFieldValues(*view)
	require.NoError(t, err)
	require.Equal(t, spendX, note.ReceiverSpendPubKeyX)
	require.Equal(t, spendY, note.ReceiverSpendPubKeyY)
	require.Equal(t, viewX, note.ReceiverViewPubKeyX)
	require.Equal(t, viewY, note.ReceiverViewPubKeyY)
	commitment, err := note.CommitmentV1()
	require.NoError(t, err)
	raw := commitment.Bytes()
	require.Equal(t, raw[:], deposit.Output.Commitment)
}
