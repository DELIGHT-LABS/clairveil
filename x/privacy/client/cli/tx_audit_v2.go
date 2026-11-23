package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"math"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	crypto_tedwards "github.com/consensys/gnark-crypto/ecc/bn254/twistededwards"
	"github.com/cosmos/cosmos-sdk/client"
	sdk "github.com/cosmos/cosmos-sdk/types"

	privacyaudit "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/audit"
	privacydeposit "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/deposit"
	privacyprovertransport "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/provertransport"
	privacyprovider "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/provider"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/auditfield"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	privacyv2 "github.com/DELIGHT-LABS/clairveil/x/privacy/types/v2"
	privacyzk "github.com/DELIGHT-LABS/clairveil/x/privacy/zk"
	"github.com/consensys/gnark/backend/groth16"
	"github.com/consensys/gnark/backend/witness"
)

const (
	flagAuditProverURL     = "audit-prover-url"
	flagAuditExpiry        = "audit-expiry"
	flagAuditProverTimeout = "audit-prover-timeout"
)

// auditV2Runtime pins a local verifier identity against the small on-chain
// configuration query before requesting the active key at that exact height.
type auditV2Runtime struct {
	expiresAt      int64
	prover         privacyprovertransport.HTTPProverClient
	snapshotSource privacyprovertransport.AuditSnapshotSource
	registry       *privacyzk.ArtifactRegistry
	identity       *privacytypes.CircuitSetIdentity
}

func addAuditV2Flags(cmd *cobra.Command) {
	cmd.Flags().String(flagAuditProverURL, "", "operator-controlled audit-field proverd URL; omit to prove locally with the verified artifact bundle")
	cmd.Flags().Duration(flagAuditExpiry, defaultPreparedWithdrawExpiry, "audit-field transaction expiry (use either this or --expires-in when both flags are available)")
	cmd.Flags().Duration(flagAuditProverTimeout, 30*time.Minute, "audit-field prover request timeout")
}

func resolveAuditV2Expiry(cmd *cobra.Command, now time.Time) (time.Time, error) {
	flags := cmd.Flags()
	expiresInOnly := flags.Lookup(flagAuditExpiry) == nil && flags.Lookup(flagTransferExpiresIn) != nil
	var expiry time.Duration
	if !expiresInOnly {
		auditExpiry, err := flags.GetDuration(flagAuditExpiry)
		if err != nil || auditExpiry <= 0 {
			return time.Time{}, fmt.Errorf("--%s must be positive", flagAuditExpiry)
		}
		expiry = auditExpiry
	}
	if expiresInOnly || flags.Changed(flagTransferExpiresIn) {
		seconds, err := flags.GetInt64(flagTransferExpiresIn)
		if err != nil {
			return time.Time{}, err
		}
		if seconds <= 0 || seconds > math.MaxInt64/int64(time.Second) {
			return time.Time{}, fmt.Errorf("--%s must be a positive number of seconds within the supported duration", flagTransferExpiresIn)
		}
		legacyExpiry := time.Duration(seconds) * time.Second
		if flags.Changed(flagAuditExpiry) && expiry != legacyExpiry {
			return time.Time{}, fmt.Errorf("--%s and --%s specify different validity windows", flagAuditExpiry, flagTransferExpiresIn)
		}
		expiry = legacyExpiry
	}
	expiresAt := now.Add(expiry).Truncate(time.Second)
	if !expiresAt.After(now) {
		return time.Time{}, fmt.Errorf("audit expiry must be in the future at Unix-second precision")
	}
	return expiresAt, nil
}

func resolveAuditV2Runtime(cmd *cobra.Command, clientCtx client.Context) (*auditV2Runtime, error) {
	expiresAt, err := resolveAuditV2Expiry(cmd, time.Now())
	if err != nil {
		return nil, err
	}
	return resolveAuditV2RuntimeWithExpiry(cmd, clientCtx, expiresAt.Unix())
}

func resolveAuditV2RuntimeWithExpiry(cmd *cobra.Command, clientCtx client.Context, expiresAtUnix int64) (*auditV2Runtime, error) {
	if strings.TrimSpace(clientCtx.ChainID) == "" {
		return nil, fmt.Errorf("chain id is required for audit-field v2")
	}
	proverURL, err := cmd.Flags().GetString(flagAuditProverURL)
	if err != nil {
		return nil, err
	}
	// The batch command historically exposed --prover-url/--prover-timeout.
	// Keep those as an alias for the same v2 operator selection, but never
	// allow two different remote endpoints to be silently chosen.
	legacyURL, legacyTimeout, hasLegacyProver := "", time.Duration(0), false
	if cmd.Flags().Lookup(flagBatchProverURL) != nil {
		hasLegacyProver = true
		legacyURL, err = cmd.Flags().GetString(flagBatchProverURL)
		if err != nil {
			return nil, err
		}
		legacyTimeout, err = cmd.Flags().GetDuration(flagBatchProverTimeout)
		if err != nil {
			return nil, err
		}
	}
	proverURL = strings.TrimSpace(proverURL)
	legacyURL = strings.TrimSpace(legacyURL)
	if proverURL != "" && legacyURL != "" && proverURL != legacyURL {
		return nil, fmt.Errorf("--%s and --%s select different provers; specify only one", flagAuditProverURL, flagBatchProverURL)
	}
	if proverURL == "" {
		proverURL = legacyURL
	}
	timeout, err := cmd.Flags().GetDuration(flagAuditProverTimeout)
	if err != nil || timeout <= 0 {
		return nil, fmt.Errorf("--%s must be positive", flagAuditProverTimeout)
	}
	if hasLegacyProver && legacyURL != "" {
		if legacyTimeout <= 0 {
			return nil, fmt.Errorf("--%s must be positive", flagBatchProverTimeout)
		}
		timeout = legacyTimeout
	}
	provider := privacyprovider.NewAuditV2QueryProvider(privacyv2.NewQueryClient(clientCtx))
	registry, identity, err := auditFieldRuntimeRegistry()
	if err != nil {
		return nil, err
	}
	artifactHash, err := registry.AuditFieldManifestHash()
	if err != nil {
		return nil, err
	}
	return &auditV2Runtime{
		expiresAt: expiresAtUnix,
		prover:    privacyprovertransport.HTTPProverClient{BaseURL: proverURL, Client: &http.Client{Timeout: timeout}, BearerToken: strings.TrimSpace(os.Getenv(privacyprovertransport.BearerTokenEnv))},
		snapshotSource: func(ctx context.Context) (privacyaudit.Snapshot, error) {
			return provider.ActiveAuditSnapshotFromConfiguration(ctx, clientCtx.ChainID, identity, artifactHash)
		},
		registry: registry,
		identity: identity,
	}, nil
}

func (r *auditV2Runtime) prove(cmd *cobra.Command, prepared *privacyaudit.Prepared, full witness.Witness) (sdk.Msg, error) {
	if r == nil {
		return nil, fmt.Errorf("audit-field runtime is required")
	}
	if strings.TrimSpace(r.prover.BaseURL) != "" {
		return withGnarkLoggerOutput(privacyCommandLogWriter(cmd), func() (sdk.Msg, error) {
			return privacyprovertransport.ProvePreparedAuditField(cmd.Context(), r.prover, prepared, full, r.snapshotSource, r.registry, r.identity)
		})
	}
	defer prepared.Clear()
	defer privacyprovertransport.ClearAuditWitness(full)
	snapshot, err := r.snapshotSource(cmd.Context())
	if err != nil {
		return nil, err
	}
	if !prepared.ValidFor(snapshot, time.Now()) {
		return nil, fmt.Errorf("prepared audit transaction is stale before local proving")
	}
	ids := privacyzk.AuditFieldCircuitIDs()
	if prepared.Kind() < 1 || int(prepared.Kind()) > len(ids) {
		return nil, fmt.Errorf("unsupported audit circuit kind")
	}
	if err := r.registry.CheckReadiness(privacyzk.ArtifactRoleProver, []privacyzk.CircuitID{ids[int(prepared.Kind())-1]}, r.identity); err != nil {
		return nil, err
	}
	r1cs, err := r.registry.R1CS(ids[int(prepared.Kind())-1])
	if err != nil {
		return nil, err
	}
	pk, err := r.registry.ProvingKey(ids[int(prepared.Kind())-1])
	if err != nil {
		return nil, err
	}
	proof, err := withGnarkLoggerOutput(privacyCommandLogWriter(cmd), func() (groth16.Proof, error) {
		return groth16.Prove(r1cs, pk, full)
	})
	if err != nil {
		return nil, err
	}
	var encoded bytes.Buffer
	if _, err := proof.WriteTo(&encoded); err != nil {
		return nil, err
	}
	snapshot, err = r.snapshotSource(cmd.Context())
	if err != nil {
		return nil, err
	}
	if !prepared.ValidFor(snapshot, time.Now()) {
		return nil, fmt.Errorf("prepared audit transaction is stale after local proving")
	}
	_, err = withGnarkLoggerOutput(privacyCommandLogWriter(cmd), func() (struct{}, error) {
		return struct{}{}, prepared.VerifyProofForArtifact(r.registry, r.identity, snapshot.ArtifactHash, encoded.Bytes())
	})
	if err != nil {
		return nil, err
	}
	return prepared.BuildMessage(encoded.Bytes())
}

func auditFieldRuntimeRegistry() (*privacyzk.ArtifactRegistry, *privacytypes.CircuitSetIdentity, error) {
	dir := strings.TrimSpace(os.Getenv(privacyzk.ZKArtifactDirEnv))
	if dir == "" {
		return nil, nil, fmt.Errorf("%s is required for the audit-field V2 runtime", privacyzk.ZKArtifactDirEnv)
	}
	registry, err := privacyzk.NewArtifactRegistry(privacyzk.ArtifactRegistryConfig{CircuitSetID: privacyzk.AuditFieldCircuitSetID, ArtifactDir: dir, RuntimeEnvironment: privacyzk.ZKRuntimeEnvironmentDevelopment})
	if err != nil {
		return nil, nil, err
	}
	identity, err := registry.LocalCircuitSetIdentity()
	if err != nil {
		return nil, nil, err
	}
	return registry, identity, registry.CheckReadiness(privacyzk.ArtifactRoleValidator, privacyzk.AuditFieldCircuitIDs(), identity)
}

func buildAuditV2DepositOutput(spend *crypto_tedwards.PointAffine, seed []byte, coin sdk.Coin) (*privacyv2.OutputEffect, privacytypes.SecretNoteV1, []auditfield.Field32, error) {
	if spend == nil {
		return nil, privacytypes.SecretNoteV1{}, nil, fmt.Errorf("spend key is required")
	}
	if err := privacytypes.ValidateShieldedAmount("deposit amount", coin.Amount.BigInt()); err != nil {
		return nil, privacytypes.SecretNoteV1{}, nil, err
	}
	_, view, _, err := deriveViewKeys(seed)
	if err != nil {
		return nil, privacytypes.SecretNoteV1{}, nil, err
	}
	spendX, spendY, err := privacycrypto.PublicPointFieldValues(*spend)
	if err != nil {
		return nil, privacytypes.SecretNoteV1{}, nil, err
	}
	viewX, viewY, err := privacycrypto.PublicPointFieldValues(*view)
	if err != nil {
		return nil, privacytypes.SecretNoteV1{}, nil, err
	}
	assetRaw, err := canonicalFieldBytesFromBigInt(privacytypes.ComputeAssetIDV1(coin.Denom))
	if err != nil {
		return nil, privacytypes.SecretNoteV1{}, nil, err
	}
	asset, err := privacycrypto.ParseFieldValueBE32(assetRaw)
	if err != nil {
		return nil, privacytypes.SecretNoteV1{}, nil, err
	}
	nativeAmount, err := privacytypes.Amount128FromBigInt(coin.Amount.BigInt())
	if err != nil {
		return nil, privacytypes.SecretNoteV1{}, nil, err
	}
	note, err := privacytypes.NewRandomSecretNoteV1(rand.Reader, spendX, spendY, viewX, viewY, nativeAmount, asset, "")
	if err != nil {
		return nil, privacytypes.SecretNoteV1{}, nil, err
	}
	commitment, err := note.CommitmentV1()
	if err != nil {
		return nil, privacytypes.SecretNoteV1{}, nil, err
	}
	plain, err := privacytypes.MarshalSecretNotePlaintextV1(note)
	if err != nil {
		return nil, privacytypes.SecretNoteV1{}, nil, err
	}
	defer clear(plain)
	raw, err := privacycrypto.Encrypt(plain, seed)
	if err != nil {
		return nil, privacytypes.SecretNoteV1{}, nil, err
	}
	cipher, err := privacytypes.WrapEncryptedEnvelopeV1(privacytypes.EnvelopeDepositNoteV1, raw)
	if err != nil {
		return nil, privacytypes.SecretNoteV1{}, nil, err
	}
	toField := func(value privacycrypto.FieldValue) (auditfield.Field32, error) {
		encoded := value.Bytes()
		return auditfield.ParseField32(encoded[:])
	}
	fields := make([]auditfield.Field32, 6)
	for i, value := range []privacycrypto.FieldValue{asset, spendX, spendY, viewX, viewY} {
		field, err := toField(value)
		if err != nil {
			return nil, privacytypes.SecretNoteV1{}, nil, err
		}
		if i == 0 {
			fields[0] = field
		} else {
			fields[i+1] = field
		}
	}
	fields[1] = auditfield.Field32(note.Amount.Bytes32())
	commitmentRaw := commitment.Bytes()
	return &privacyv2.OutputEffect{Commitment: commitmentRaw[:], Ciphertext: cipher}, *note, fields, nil
}

// prepareAuditV2Deposit shares native deposit preparation with auto-dummy.
func prepareAuditV2Deposit(snapshot privacyaudit.Snapshot, from sdk.AccAddress, spend *crypto_tedwards.PointAffine, seed []byte, coin sdk.Coin, expiresAt int64) (*privacyaudit.Prepared, witness.Witness, error) {
	if len(from) == 0 {
		return nil, nil, fmt.Errorf("a canonical --from account is required")
	}
	output, note, _, err := buildAuditV2DepositOutput(spend, seed, coin)
	if err != nil {
		return nil, nil, err
	}
	prepared, err := privacydeposit.PrepareAuditV2FromNormalNote(snapshot, from.String(), coin.String(), note, output, expiresAt)
	if err != nil {
		return nil, nil, err
	}
	full, err := privacydeposit.BuildAuditV2Witness(prepared, note)
	if err != nil {
		prepared.Clear()
		return nil, nil, err
	}
	return prepared, full, nil
}
