package provertransport

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"time"

	privacyaudit "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/audit"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/prover"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/auditfield"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	privacyzk "github.com/DELIGHT-LABS/clairveil/x/privacy/zk"
	"github.com/consensys/gnark-crypto/ecc"
	bn254fr "github.com/consensys/gnark-crypto/ecc/bn254/fr"
	"github.com/consensys/gnark/backend/groth16"
	"github.com/consensys/gnark/backend/witness"
	"github.com/consensys/gnark/constraint"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

const (
	AuditFieldProofRequestVersion  = prover.RequestVersion
	AuditFieldProofResponseVersion = prover.ResponseVersion
)

type AuditFieldProofRequest = prover.Request
type AuditFieldProofResponse = prover.Response

type AuditFieldArtifactProvider interface {
	AuditFieldR1CS(privacyzk.CircuitID) (constraint.ConstraintSystem, error)
	AuditFieldProvingKey(privacyzk.CircuitID) (groth16.ProvingKey, error)
}

type AuditFieldProofRunner interface {
	ProveAuditField(constraint.ConstraintSystem, groth16.ProvingKey, witness.Witness) (groth16.Proof, error)
}

type ReferenceAuditFieldProver struct {
	Artifacts AuditFieldArtifactProvider
	Runner    AuditFieldProofRunner
}

func (p ReferenceAuditFieldProver) ProveAuditField(request AuditFieldProofRequest) (*AuditFieldProofResponse, error) {
	if p.Artifacts == nil || p.Runner == nil {
		return nil, fmt.Errorf("audit-field prover dependencies are required")
	}
	full, err := DecodeAuditFieldProofWitness(request)
	if err != nil {
		return nil, err
	}
	defer clearAuditWitness(full)
	circuitID := privacyzk.CircuitID(request.CircuitID)
	r1cs, err := p.Artifacts.AuditFieldR1CS(circuitID)
	if err != nil {
		return nil, err
	}
	provingKey, err := p.Artifacts.AuditFieldProvingKey(circuitID)
	if err != nil {
		return nil, err
	}
	proof, err := p.Runner.ProveAuditField(r1cs, provingKey, full)
	if err != nil {
		return nil, err
	}
	var encoded bytes.Buffer
	if _, err := proof.WriteTo(&encoded); err != nil {
		return nil, err
	}
	return NewAuditFieldProofResponse(request, encoded.Bytes())
}

func NewAuditFieldProofRequest(prepared *privacyaudit.Prepared, full witness.Witness) (*AuditFieldProofRequest, error) {
	if prepared == nil || full == nil {
		return nil, fmt.Errorf("prepared audit transaction and full witness are required")
	}
	inputs := prepared.PublicInputs()
	publicBytes := fieldBytes(inputs)
	if err := validateWitnessPublicInputs(full, inputs); err != nil {
		return nil, err
	}
	var encoded bytes.Buffer
	if _, err := full.WriteTo(&encoded); err != nil {
		clear(encoded.Bytes())
		return nil, fmt.Errorf("encode audit full witness: %w", err)
	}
	artifactHash := prepared.Snapshot().ArtifactHash
	request := AuditFieldProofRequest{
		Version:      AuditFieldProofRequestVersion,
		CircuitSetID: privacyzk.AuditFieldCircuitSetID,
		CircuitID:    auditCircuitID(prepared.Kind()),
		ArtifactHash: bytes.Clone(artifactHash[:]),
		PublicInputs: publicBytes,
		Witness:      encoded.Bytes(),
	}
	if err := ValidateAuditFieldProofRequest(request); err != nil {
		clear(request.Witness)
		return nil, err
	}
	return &request, nil
}

// DecodeAuditFieldProofWitness validates the wire framing and proves that the
// opaque full witness has exactly the supplied final PI23 as its public part.
// It is used by proverd before acquiring any circuit-specific witness data.
func DecodeAuditFieldProofWitness(request AuditFieldProofRequest) (witness.Witness, error) {
	inputs, err := validateAuditFieldProofRequest(request)
	if err != nil {
		return nil, err
	}
	// Validate the framing before gnark allocates its vector. The vector length
	// and both witness counts must describe the exact supplied byte slice.
	raw := request.Witness
	if len(raw) < 12 || (len(raw)-12)%32 != 0 {
		return nil, fmt.Errorf("invalid audit witness size")
	}
	count := uint64((len(raw) - 12) / 32)
	u32 := binary.BigEndian.Uint32
	if u32(raw) != 23 || 23+uint64(u32(raw[4:])) != count || uint64(u32(raw[8:])) != count {
		return nil, fmt.Errorf("invalid audit witness counts")
	}
	full, err := witness.New(ecc.BN254.ScalarField())
	if err != nil {
		return nil, err
	}
	reader := bytes.NewReader(request.Witness)
	if _, err := full.ReadFrom(reader); err != nil || reader.Len() != 0 {
		clearAuditWitness(full)
		return nil, fmt.Errorf("invalid audit full witness")
	}
	if err := validateWitnessPublicInputs(full, inputs); err != nil {
		clearAuditWitness(full)
		return nil, err
	}
	return full, nil
}

func ValidateAuditFieldProofRequest(request AuditFieldProofRequest) error {
	full, err := DecodeAuditFieldProofWitness(request)
	if full != nil {
		defer clearAuditWitness(full)
	}
	return err
}

func NewAuditFieldProofResponse(request AuditFieldProofRequest, proof []byte) (*AuditFieldProofResponse, error) {
	if err := ValidateAuditFieldProofRequest(request); err != nil {
		return nil, err
	}
	if err := privacyzk.ValidateCanonicalProofBN254(proof); err != nil {
		return nil, err
	}
	return request.Reply(proof), nil
}

func ValidateAuditFieldProofResponseFraming(request AuditFieldProofRequest, response AuditFieldProofResponse) error {
	proof, err := response.BoundProof(request.CircuitSetID, request.CircuitID, request.ArtifactHash, request.PublicInputs)
	if err != nil {
		return err
	}
	return privacyzk.ValidateCanonicalProofBN254(proof)
}

func verifiedProof(prepared *privacyaudit.Prepared, registry *privacyzk.ArtifactRegistry, identity *privacytypes.CircuitSetIdentity, response *AuditFieldProofResponse) ([]byte, error) {
	if prepared == nil {
		return nil, fmt.Errorf("prepared audit transaction is required")
	}
	snapshot := prepared.Snapshot()
	proof, err := response.BoundProof(privacyzk.AuditFieldCircuitSetID, auditCircuitID(prepared.Kind()), snapshot.ArtifactHash[:], fieldBytes(prepared.PublicInputs()))
	if err != nil {
		return nil, err
	}
	if err := prepared.VerifyProofForArtifact(registry, identity, snapshot.ArtifactHash, proof); err != nil {
		return nil, err
	}
	return proof, nil
}

// ValidateAuditFieldProofResponse verifies the final PI23 and proof against
// the prepared transaction and a trusted registry, independently of transport.
func ValidateAuditFieldProofResponse(prepared *privacyaudit.Prepared, registry *privacyzk.ArtifactRegistry, identity *privacytypes.CircuitSetIdentity, response AuditFieldProofResponse) error {
	_, err := verifiedProof(prepared, registry, identity, &response)
	return err
}

// AuditSnapshotSource obtains an independently authenticated V2 namespace.
// Refresh immediately before and after a proof.
type AuditSnapshotSource func(context.Context) (privacyaudit.Snapshot, error)

// ProvePreparedAuditField preserves the explicitly configured proverd API.
func ProvePreparedAuditField(ctx context.Context, client HTTPProverClient, prepared *privacyaudit.Prepared, full witness.Witness, snapshots AuditSnapshotSource, registry *privacyzk.ArtifactRegistry, identity *privacytypes.CircuitSetIdentity) (sdk.Msg, error) {
	return ProvePreparedAuditFieldAt(ctx, client, prepared, full, snapshots, registry, identity, time.Now)
}

func ProvePreparedAuditFieldAt(ctx context.Context, client HTTPProverClient, prepared *privacyaudit.Prepared, full witness.Witness, snapshots AuditSnapshotSource, registry *privacyzk.ArtifactRegistry, identity *privacytypes.CircuitSetIdentity, now func() time.Time) (sdk.Msg, error) {
	return proveWith(ctx, client, prepared, full, snapshots, registry, identity, now)
}

// ProvePreparedAuditFieldWith accepts a local bundle or a trusted per-call
// executor. It consumes both inputs even on failure. It never chooses a
// remote transport or retries. Do not share prepared or full across calls.
func ProvePreparedAuditFieldWith(ctx context.Context, executor prover.Executor, prepared *privacyaudit.Prepared, full witness.Witness, snapshots AuditSnapshotSource, registry *privacyzk.ArtifactRegistry, identity *privacytypes.CircuitSetIdentity) (sdk.Msg, error) {
	return proveWith(ctx, executor, prepared, full, snapshots, registry, identity, time.Now)
}

func proveWith(ctx context.Context, executor prover.Executor, prepared *privacyaudit.Prepared, full witness.Witness, snapshots AuditSnapshotSource, registry *privacyzk.ArtifactRegistry, identity *privacytypes.CircuitSetIdentity, now func() time.Time) (sdk.Msg, error) {
	defer prepared.Clear()
	defer clearAuditWitness(full)
	if ctx == nil || executor == nil || prepared == nil || full == nil || snapshots == nil || registry == nil || identity == nil {
		return nil, fmt.Errorf("proving requires a context, executor, preparation, witness, snapshot source, and verifier")
	}
	if now == nil {
		now = time.Now
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id := privacyzk.CircuitID(auditCircuitID(prepared.Kind()))
	if err := registry.CheckReadiness(privacyzk.ArtifactRoleValidator, []privacyzk.CircuitID{id}, identity); err != nil {
		return nil, err
	}
	check := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		current, err := snapshots(ctx)
		if err != nil {
			return err
		}
		at := now()
		if at.IsZero() || !prepared.ValidFor(current, at) {
			return fmt.Errorf("prepared audit transaction is stale")
		}
		return ctx.Err()
	}
	if err := check(); err != nil {
		return nil, err
	}
	request, err := NewAuditFieldProofRequest(prepared, full)
	if err != nil {
		return nil, err
	}
	defer clear(request.Witness)
	response, err := executor.ProveAuditField(ctx, *request)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	proof, err := verifiedProof(prepared, registry, identity, response)
	if err != nil {
		return nil, err
	}
	if err = check(); err != nil {
		return nil, err
	}
	return prepared.BuildMessage(proof)
}

func ValidateAuditFieldProofResponseForSnapshot(prepared *privacyaudit.Prepared, snapshot privacyaudit.Snapshot, registry *privacyzk.ArtifactRegistry, identity *privacytypes.CircuitSetIdentity, response AuditFieldProofResponse) error {
	if prepared == nil || !prepared.ValidFor(snapshot, time.Now()) {
		return fmt.Errorf("prepared audit transaction is stale")
	}
	return ValidateAuditFieldProofResponse(prepared, registry, identity, response)
}

func DecodeAuditFieldProofRequestJSON(payload []byte) (*AuditFieldProofRequest, error) {
	var request AuditFieldProofRequest
	if err := decodeStrictJSON(payload, &request); err != nil {
		return nil, fmt.Errorf("invalid audit-field proof request JSON: %w", err)
	}
	return &request, nil
}

func DecodeAuditFieldProofResponseJSON(payload []byte) (*AuditFieldProofResponse, error) {
	return prover.DecodeResponseJSON(payload)
}

func validateAuditFieldProofRequest(request AuditFieldProofRequest) ([]auditfield.Field32, error) {
	if request.Version != AuditFieldProofRequestVersion || request.CircuitSetID != privacyzk.AuditFieldCircuitSetID || !isAuditCircuitID(request.CircuitID) {
		return nil, fmt.Errorf("unsupported audit-field proof request identity")
	}
	if len(request.ArtifactHash) != 32 || bytes.Equal(request.ArtifactHash, make([]byte, 32)) || len(request.Witness) == 0 {
		return nil, fmt.Errorf("audit-field proof request artifact hash and witness are required")
	}
	if len(request.PublicInputs) != 23 {
		return nil, fmt.Errorf("audit-field proof request requires final PI23")
	}
	result := make([]auditfield.Field32, len(request.PublicInputs))
	for i, raw := range request.PublicInputs {
		field, err := auditfield.ParseField32(raw)
		if err != nil {
			return nil, fmt.Errorf("audit-field public input %d is not canonical", i)
		}
		result[i] = field
	}
	return result, nil
}

func validateWitnessPublicInputs(full witness.Witness, expected []auditfield.Field32) error {
	public, err := full.Public()
	if err != nil {
		return fmt.Errorf("audit witness has no public part: %w", err)
	}
	values, ok := public.Vector().(bn254fr.Vector)
	if !ok || len(values) != len(expected) {
		return fmt.Errorf("audit witness public input count mismatch")
	}
	for i, value := range values {
		encoded := value.Bytes()
		if !bytes.Equal(encoded[:], expected[i][:]) {
			return fmt.Errorf("audit witness public input %d mismatch", i)
		}
	}
	return nil
}

func auditCircuitID(kind auditfield.Kind) string {
	ids := privacyzk.AuditFieldCircuitIDs()
	if kind < 1 || int(kind) > len(ids) {
		return ""
	}
	return string(ids[int(kind)-1])
}

func isAuditCircuitID(id string) bool {
	for _, candidate := range privacyzk.AuditFieldCircuitIDs() {
		if id == string(candidate) {
			return true
		}
	}
	return false
}

func fieldBytes(inputs []auditfield.Field32) [][]byte {
	result := make([][]byte, len(inputs))
	for i, input := range inputs {
		result[i] = input.Bytes()
	}
	return result
}

func clearAuditWitness(full witness.Witness) {
	if full == nil {
		return
	}
	if values, ok := full.Vector().(bn254fr.Vector); ok {
		for i := range values {
			values[i].SetZero()
		}
	}
}

// ClearAuditWitness clears a full witness after a caller-owned local proving
// attempt. It exposes lifecycle hygiene without exposing witness internals.
func ClearAuditWitness(full witness.Witness) { clearAuditWitness(full) }
