package cli

import (
	"bytes"
	"context"
	"errors"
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
	gnarklogger "github.com/consensys/gnark/logger"
	"github.com/cosmos/cosmos-sdk/client/flags"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/rs/zerolog"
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
	cmd := CmdTransfer()
	var summary bytes.Buffer
	cmd.SetErr(&summary)
	require.NoError(t, cmd.ParseFlags([]string{"--audit-expiry=47s"}))
	now := time.Unix(1_800_000_000, 0)
	expiry, err := resolveAuditV2Expiry(cmd, now)
	require.NoError(t, err)
	printTransferCommandSummary(cmd, "recipient", "1uclair", "all-private", "none", true, true, "test-chain", expiry.Unix())
	require.Contains(t, summary.String(), "owner intent expires at unix: 1800000047")
	prepared, full, err := prepareAuditV2Deposit(privacyaudit.Snapshot{Network: [32]byte{1}, Epoch: 1, Key: key, StateHeight: 1, ArtifactHash: [32]byte{2}}, from, spend, seed, sdk.NewInt64Coin("uclair", 0), expiry.Unix())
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
	require.Equal(t, expiry.Unix(), deposit.ExpiresAtUnix)
	require.Equal(t, auditfield.Field32FromUint64(uint64(expiry.Unix())), prepared.PublicInputs()[7])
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

	// Reuse the prepared deposit fixture to exercise the runtime's remote log
	// boundary without running a prover. A snapshot failure also checks logger
	// restoration and error preservation; this is not a proof verification test.
	for _, output := range []string{"json", "text"} {
		t.Run("remote_gnark_logs_"+output, func(t *testing.T) {
			prepared, full, err := prepareAuditV2Deposit(prepared.Snapshot(), from, spend, seed, sdk.NewInt64Coin("uclair", 0), time.Now().Add(time.Hour).Unix())
			require.NoError(t, err)
			defer prepared.Clear()
			defer privacyprovertransport.ClearAuditWitness(full)
			cmd := CmdDeposit()
			cmd.SetContext(context.Background())
			require.NoError(t, cmd.Flags().Set(flags.FlagOutput, output))
			var stdout, stderr bytes.Buffer
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			previous := gnarklogger.Logger()
			gnarklogger.Set(zerolog.New(&stdout))
			defer gnarklogger.Set(previous)
			wantErr := errors.New("snapshot unavailable")
			runtime := &auditV2Runtime{
				prover: privacyprovertransport.HTTPProverClient{BaseURL: "http://unused.invalid"},
				snapshotSource: func(context.Context) (privacyaudit.Snapshot, error) {
					logger := gnarklogger.Logger()
					logger.Debug().Msg("runtime diagnostic")
					return privacyaudit.Snapshot{}, wantErr
				},
			}
			message, err := runtime.prove(cmd, prepared, full)
			require.Same(t, wantErr, err)
			require.Nil(t, message)
			if output == "json" {
				require.Empty(t, stdout.String())
				require.Contains(t, stderr.String(), "runtime diagnostic")
				require.NoError(t, printCommandJSON(cmd, map[string]string{"error": err.Error()}))
				require.JSONEq(t, `{"error":"snapshot unavailable"}`, stdout.String())
			} else {
				require.Contains(t, stdout.String(), "runtime diagnostic")
				require.Empty(t, stderr.String())
			}
			stdout.Reset()
			stderr.Reset()
			logger := gnarklogger.Logger()
			logger.Debug().Msg("restored logger")
			require.Contains(t, stdout.String(), "restored logger")
			require.Empty(t, stderr.String())
		})
	}
}
