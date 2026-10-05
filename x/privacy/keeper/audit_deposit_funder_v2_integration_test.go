package keeper

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"io"
	"math/big"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/amount"
	privacyaudit "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/audit"
	privacydeposit "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/deposit"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/proverservice"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/provertransport"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/auditfield"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	privacyv2 "github.com/DELIGHT-LABS/clairveil/x/privacy/types/v2"
	privacyzk "github.com/DELIGHT-LABS/clairveil/x/privacy/zk"
	edwards "github.com/consensys/gnark-crypto/ecc/bn254/twistededwards"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	"github.com/cosmos/gogoproto/proto"
	"github.com/stretchr/testify/require"
)

func TestDepositWithFunderV2VerifiesRealAuditProofAndApplies(t *testing.T) {
	artifactDir := os.Getenv("CLAIRVEIL_P3_ARTIFACT_DIR")
	if artifactDir == "" {
		t.Skip("set CLAIRVEIL_P3_ARTIFACT_DIR to the verified P3 development bundle")
	}
	registry, err := privacyzk.NewArtifactRegistry(privacyzk.ArtifactRegistryConfig{
		ArtifactDir: artifactDir, CircuitSetID: privacyzk.AuditFieldCircuitSetID,
		RuntimeEnvironment: privacyzk.ZKRuntimeEnvironmentDevelopment,
	})
	require.NoError(t, err)
	identity, err := registry.LocalCircuitSetIdentity()
	require.NoError(t, err)

	k, ctx, bank := setupCacheAwareDepositKeeper(t)
	ctx = ctx.WithChainID("clairveil-p5-development")
	var nonce [32]byte
	nonce[0] = 0x49

	secret, err := privacycrypto.ImportAuditSecretKeyBE32(big.NewInt(23).FillBytes(make([]byte, 32)))
	require.NoError(t, err)
	key, err := privacycrypto.AuditKeyFromSecret(secret)
	require.NoError(t, err)
	keyID := key.ID()
	keyIDBytes, publicKey := keyID[:], key.Point().Bytes()
	require.NoError(t, k.ConfigureAuditRuntime(AuditRuntimeConfig{
		PrincipalAdapter: auditApplyTestPrincipal{bank: bank}, ArtifactDir: artifactDir,
		ExpectedIdentity: identity, ExpectedInitialAuditKey: privacytypes.InitialAuditKeyV4{Epoch: 1, Suite: auditfield.AuditSuite, KeyID: keyIDBytes, PublicKey: publicKey}, NetworkNonce: nonce, InitialHeight: 1,
		Authority: authtypes.NewModuleAddress(govtypes.ModuleName).String(),
	}))
	network, err := k.auditNetwork(ctx)
	require.NoError(t, err)
	popProof, err := privacycrypto.CreateAuditPoP96(secret, network, 1, 0)
	require.NoError(t, err)
	pop, err := popProof.Bytes()
	require.NoError(t, err)
	keyRecord := &auditKeyRecord{
		Epoch: 1, KeyID: keyID, Suite: auditfield.AuditSuite, PK: publicKey, PoP: pop,
		ActivationHeight: 0, RegisteredHeight: 0, Origin: auditOrigin{Kind: 3},
	}
	encodedKey, err := encodeAuditKey(keyRecord, network, 1)
	require.NoError(t, err)
	store := k.storeService.OpenKVStore(ctx)
	require.NoError(t, store.Set(auditEpochKey(auditEpochPrefix, 1), encodedKey))
	active := make([]byte, 18)
	binary.BigEndian.PutUint16(active, 1)
	binary.BigEndian.PutUint64(active[2:10], 1)
	require.NoError(t, store.Set([]byte{auditActivePrefix}, active))

	// Generate against the supplied bundle: a checked-in Groth16 proof is
	// bound to a particular setup and cannot verify after fresh setup.
	manifest, err := os.ReadFile(filepath.Join(artifactDir, privacyzk.ArtifactManifestFile))
	require.NoError(t, err)
	snapshot := privacyaudit.Snapshot{Network: network, Epoch: 1, Key: key, StateHeight: ctx.BlockHeight(), ArtifactHash: sha256.Sum256(manifest)}
	creator := sdk.AccAddress(bytes.Repeat([]byte{0x31}, 20))
	curve := edwards.GetEdwardsCurve()
	var spend, view edwards.PointAffine
	spend.ScalarMultiplication(&curve.Base, big.NewInt(11))
	view.ScalarMultiplication(&curve.Base, big.NewInt(13))
	sx, sy, err := privacycrypto.PublicPointFieldValues(spend)
	require.NoError(t, err)
	vx, vy, err := privacycrypto.PublicPointFieldValues(view)
	require.NoError(t, err)
	value, err := amount.Parse("100000000000000000000")
	require.NoError(t, err)
	note, err := privacytypes.NewSecretNoteV1(sx, sy, vx, vy, value, privacytypes.ComputeSecretAssetIDV1("uclair"), privacycrypto.FieldValueFromUint64(17), "")
	require.NoError(t, err)
	commitment, err := note.CommitmentV1()
	require.NoError(t, err)
	raw := commitment.Bytes()
	size, err := privacytypes.EncryptedEnvelopeV1Size(privacytypes.EnvelopeDepositNoteV1)
	require.NoError(t, err)
	cipher, err := privacytypes.WrapEncryptedEnvelopeV1(privacytypes.EnvelopeDepositNoteV1, make([]byte, size-privacytypes.EncryptedEnvelopeV1HeaderSize))
	require.NoError(t, err)
	prepared, err := privacydeposit.PrepareAuditV2FromNormalNote(snapshot, creator.String(), "100000000000000000000uclair", *note, &privacyv2.OutputEffect{Commitment: raw[:], Ciphertext: cipher}, 2000000000)
	require.NoError(t, err)
	defer prepared.Clear()
	full, err := privacydeposit.BuildAuditV2Witness(prepared, *note)
	require.NoError(t, err)
	handler := proverservice.NewAuditFieldHandler(registry, identity, func() time.Time { return ctx.BlockTime() }, io.Discard, proverservice.DefaultMaxRequestBz, "")
	server := httptest.NewServer(handler)
	defer server.Close()
	prover := provertransport.HTTPProverClient{BaseURL: server.URL, Client: server.Client()}
	result, err := provertransport.ProvePreparedAuditField(context.Background(), prover, prepared, full, func(context.Context) (privacyaudit.Snapshot, error) { return snapshot, nil }, registry, identity)
	require.NoError(t, err)
	message := result.(*privacyv2.MsgDeposit)
	require.Equal(t, "100000000000000000000uclair", message.Amount)
	coin, err := sdk.ParseCoinNormalized(message.Amount)
	require.NoError(t, err)
	funder := sdk.AccAddress(make([]byte, 20))
	for i := range funder {
		funder[i] = 0x7a
	}
	module := authtypes.NewModuleAddress(privacytypes.ModuleName)
	bank.setTestBalance(t, ctx, creator, "uclair", 50)
	require.NoError(t, bank.setBalance(ctx, funder, "uclair", coin.Amount.AddRaw(16)))
	bank.setTestBalance(t, ctx, module, "uclair", 20)
	require.NoError(t, k.recordReserveDeposit(ctx, sdk.NewInt64Coin("uclair", 14)))
	reserveBefore, err := k.GetReserveSnapshot(ctx, "uclair")
	require.NoError(t, err)

	invalid := proto.Clone(message).(*privacyv2.MsgDeposit)
	invalid.Proof[0] ^= 1
	_, err = k.DepositWithFunderV2(ctx, invalid, funder)
	require.ErrorContains(t, err, "audit proof verification failed")
	require.Zero(t, bank.fromAccountToModuleCalls)
	require.Equal(t, "100000000000000000016", bank.testBalance(t, ctx, funder, "uclair").String())
	require.Zero(t, k.GetLeafCount(ctx))
	sequence, err := k.GetPrivacyGlobalSequence(ctx)
	require.NoError(t, err)
	require.Zero(t, sequence)
	reserveAfterFailure, err := k.GetReserveSnapshot(ctx, "uclair")
	require.NoError(t, err)
	require.Equal(t, reserveBefore, reserveAfterFailure)
	require.Empty(t, ctx.EventManager().Events())

	_, err = k.DepositWithFunderV2(ctx, message, funder)
	require.NoError(t, err)
	require.Equal(t, 1, bank.fromAccountToModuleCalls)
	require.Equal(t, funder, bank.lastAccountSender)
	require.Equal(t, "50", bank.testBalance(t, ctx, creator, "uclair").String())
	require.Equal(t, "16", bank.testBalance(t, ctx, funder, "uclair").String())
	require.Equal(t, "100000000000000000020", bank.testBalance(t, ctx, module, "uclair").String())
	require.EqualValues(t, 1, k.GetLeafCount(ctx))
	found, err := k.HasCommitment(ctx, message.Output.Commitment)
	require.NoError(t, err)
	require.True(t, found)
	sequence, err = k.GetPrivacyGlobalSequence(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, sequence)
	reserveAfterSuccess, err := k.GetReserveSnapshot(ctx, "uclair")
	require.NoError(t, err)
	require.Equal(t, "100000000000000000014", reserveAfterSuccess.TotalDeposited.String())
	require.Equal(t, "0", reserveAfterSuccess.TotalWithdrawn.String())
	require.True(t, reserveAfterSuccess.Collateralized)
	require.Len(t, ctx.EventManager().Events(), 1)
	attrs := map[string]string{}
	for _, attr := range ctx.EventManager().Events()[0].Attributes {
		attrs[attr.Key] = attr.Value
	}
	require.Equal(t, funder.String(), attrs[privacytypes.AttributeKeyDelegatedFunder])
	canonicalMessage, err := message.Marshal()
	require.NoError(t, err)
	require.Equal(t, base64.StdEncoding.EncodeToString(canonicalMessage), attrs[privacytypes.AttributeKeyDelegatedDepositPayload])
}
