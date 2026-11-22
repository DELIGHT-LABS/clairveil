package provertransport

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/DELIGHT-LABS/clairveil/internal/strictjson"
	privacycircuit "github.com/DELIGHT-LABS/clairveil/x/privacy/circuit"
	privacyaudit "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/audit"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/auditfield"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	privacyzk "github.com/DELIGHT-LABS/clairveil/x/privacy/zk"
	"github.com/consensys/gnark-crypto/ecc"
	bn254fr "github.com/consensys/gnark-crypto/ecc/bn254/fr"
	"github.com/consensys/gnark/backend/groth16"
	"github.com/consensys/gnark/backend/witness"
	"github.com/consensys/gnark/constraint"
	"github.com/consensys/gnark/frontend"
	"github.com/consensys/gnark/frontend/schema"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

const (
	AuditFieldProofRequestVersion  = "v1"
	AuditFieldProofResponseVersion = "v1"
)

var errAuditFieldArtifactMismatch = errors.New("audit-field proof request artifact identity mismatch")

// AuditFieldProofRequest is intentionally an explicit trusted-prover boundary.
// Witness is a complete gnark witness and can contain r plus transaction
// secrets; callers must use only a local or independently controlled proverd
// and clear their prepared object immediately after the response is handled.
// The request never has a generic JSON route through wallet persistence.
type AuditFieldProofRequest struct {
	Version      string   `json:"version"`
	CircuitSetID string   `json:"circuit_set_id"`
	CircuitID    string   `json:"circuit_id"`
	ArtifactHash []byte   `json:"artifact_hash"`
	PublicInputs [][]byte `json:"public_inputs"`
	Witness      []byte   `json:"witness"`
}

// AuditFieldProofResponse repeats all public binding material. A client must
// call ValidateAuditFieldProofResponse before it constructs or broadcasts a
// v2 message; framing equality alone is not proof verification.
type AuditFieldProofResponse struct {
	Version      string   `json:"version"`
	CircuitSetID string   `json:"circuit_set_id"`
	CircuitID    string   `json:"circuit_id"`
	ArtifactHash []byte   `json:"artifact_hash"`
	PublicInputs [][]byte `json:"public_inputs"`
	Proof        []byte   `json:"proof"`
}

type AuditFieldArtifactProvider interface {
	// AuditFieldManifestHash identifies the pinned manifest for the supplied R1CS and proving keys.
	AuditFieldManifestHash() ([32]byte, error)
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
	artifactHash, err := p.Artifacts.AuditFieldManifestHash()
	if err != nil {
		return nil, err
	}
	if artifactHash == ([32]byte{}) || !bytes.Equal(request.ArtifactHash, artifactHash[:]) {
		return nil, errAuditFieldArtifactMismatch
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
	schema, err := auditFieldWitnessSchema(circuitID)
	if err != nil {
		return nil, err
	}
	// R1CS includes the constant wire; the serialized public witness does not.
	if r1cs == nil || r1cs.GetNbPublicVariables()-1 != schema.NbPublic || r1cs.GetNbSecretVariables() != schema.NbSecret {
		return nil, fmt.Errorf("audit-field R1CS witness counts do not match local circuit schema")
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
	return newAuditFieldProofResponse(request, artifactHash, encoded.Bytes())
}

func NewAuditFieldProofRequest(prepared *privacyaudit.Prepared, full witness.Witness) (*AuditFieldProofRequest, error) {
	if prepared == nil || full == nil {
		return nil, fmt.Errorf("prepared audit transaction and full witness are required")
	}
	artifactHash := prepared.Snapshot().ArtifactHash
	return encodeAuditFieldProofRequest(AuditFieldProofRequest{
		Version:      AuditFieldProofRequestVersion,
		CircuitSetID: privacyzk.AuditFieldCircuitSetID,
		CircuitID:    auditCircuitID(prepared.Kind()),
		ArtifactHash: bytes.Clone(artifactHash[:]),
		PublicInputs: fieldBytes(prepared.PublicInputs()),
	}, full)
}

// Keep every WriteTo chunk in the same allocation so clearing it covers the entire encoding.
type auditWitnessWriter struct {
	remaining []byte
	overflow  bool
}

func (w *auditWitnessWriter) Write(p []byte) (int, error) {
	if w.overflow || len(p) > len(w.remaining) {
		w.overflow = true
		return 0, io.ErrShortWrite
	}
	n := copy(w.remaining, p)
	w.remaining = w.remaining[n:]
	return n, nil
}

func encodeAuditFieldProofRequest(request AuditFieldProofRequest, full io.WriterTo) (*AuditFieldProofRequest, error) {
	s, err := auditFieldWitnessSchema(privacyzk.CircuitID(request.CircuitID))
	if err != nil {
		return nil, err
	}
	request.Witness = make([]byte, auditWitnessSize(s))
	w := auditWitnessWriter{remaining: request.Witness}
	n, err := full.WriteTo(&w)
	if err == nil && (w.overflow || len(w.remaining) != 0 || n != int64(len(request.Witness))) {
		err = fmt.Errorf("encoded size does not match local circuit schema")
	}
	if err != nil {
		clear(request.Witness)
		return nil, fmt.Errorf("encode audit full witness: %w", err)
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
	if err := validateAuditWitnessHeader(privacyzk.CircuitID(request.CircuitID), request.Witness); err != nil {
		return nil, err
	}
	full, err := witness.New(ecc.BN254.ScalarField())
	if err != nil {
		return nil, err
	}
	return readAuditWitness(full, request.Witness, inputs)
}

// On success the caller owns full. On error even a partially read vector is cleared.
func readAuditWitness(full witness.Witness, encoded []byte, inputs []auditfield.Field32) (witness.Witness, error) {
	reader := bytes.NewReader(encoded)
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

// NewAuditFieldProofResponse binds the proof to the prover's local manifest.
func NewAuditFieldProofResponse(request AuditFieldProofRequest, artifactHash [32]byte, proof []byte) (*AuditFieldProofResponse, error) {
	if err := ValidateAuditFieldProofRequest(request); err != nil {
		return nil, err
	}
	if !bytes.Equal(request.ArtifactHash, artifactHash[:]) {
		return nil, errAuditFieldArtifactMismatch
	}
	return newAuditFieldProofResponse(request, artifactHash, proof)
}

func newAuditFieldProofResponse(request AuditFieldProofRequest, artifactHash [32]byte, proof []byte) (*AuditFieldProofResponse, error) {
	if err := privacyzk.ValidateCanonicalProofBN254(proof); err != nil {
		return nil, err
	}
	return &AuditFieldProofResponse{
		Version:      AuditFieldProofResponseVersion,
		CircuitSetID: request.CircuitSetID,
		CircuitID:    request.CircuitID,
		ArtifactHash: bytes.Clone(artifactHash[:]),
		PublicInputs: cloneByteSlices(request.PublicInputs),
		Proof:        bytes.Clone(proof),
	}, nil
}

func ValidateAuditFieldProofResponseFraming(request AuditFieldProofRequest, response AuditFieldProofResponse) error {
	if response.Version != AuditFieldProofResponseVersion || response.CircuitSetID != request.CircuitSetID || response.CircuitID != request.CircuitID ||
		!bytes.Equal(response.ArtifactHash, request.ArtifactHash) || len(response.PublicInputs) != len(request.PublicInputs) {
		return fmt.Errorf("audit proof response framing mismatch")
	}
	for i := range request.PublicInputs {
		if !bytes.Equal(response.PublicInputs[i], request.PublicInputs[i]) {
			return fmt.Errorf("audit proof response framing mismatch")
		}
	}
	if err := privacyzk.ValidateCanonicalProofBN254(response.Proof); err != nil {
		return err
	}
	return nil
}

// ValidateAuditFieldProofResponse rejects replay across any prepared
// namespace and then performs a local verification against the same final
// PI23 and exact local artifact identity.
func ValidateAuditFieldProofResponse(prepared *privacyaudit.Prepared, registry *privacyzk.ArtifactRegistry, identity *privacytypes.CircuitSetIdentity, response AuditFieldProofResponse) error {
	if prepared == nil {
		return fmt.Errorf("prepared audit transaction is required")
	}
	if response.Version != AuditFieldProofResponseVersion || response.CircuitSetID != privacyzk.AuditFieldCircuitSetID || response.CircuitID != auditCircuitID(prepared.Kind()) {
		return fmt.Errorf("audit proof response identity mismatch")
	}
	snapshot := prepared.Snapshot()
	if !bytes.Equal(response.ArtifactHash, snapshot.ArtifactHash[:]) {
		return fmt.Errorf("audit proof response artifact identity mismatch")
	}
	inputs := prepared.PublicInputs()
	if !equalFieldBytes(response.PublicInputs, inputs) {
		return fmt.Errorf("audit proof response final public inputs mismatch")
	}
	return prepared.VerifyProofForArtifact(registry, identity, snapshot.ArtifactHash, response.Proof)
}

// AuditSnapshotSource obtains a fresh, independently authenticated v2
// namespace. It is invoked immediately before prove and again after the
// response, so activation, artifact replacement, and expiry cannot race a
// prepared r/nonce into message construction.
type AuditSnapshotSource func(context.Context) (privacyaudit.Snapshot, error)

// ProvePreparedAuditField completes the only supported remote v2 flow:
// immutable preparation -> explicitly trusted proverd -> local VK/PI23
// verification -> v2 message. It always clears r and the witness boundary
// after the attempt. A byte-identical retransmission uses the resulting
// message bytes; it never reuses a prepared object for a second proving run.
func ProvePreparedAuditField(ctx context.Context, client HTTPProverClient, prepared *privacyaudit.Prepared, full witness.Witness, snapshots AuditSnapshotSource, registry *privacyzk.ArtifactRegistry, identity *privacytypes.CircuitSetIdentity) (sdk.Msg, error) {
	return ProvePreparedAuditFieldAt(ctx, client, prepared, full, snapshots, registry, identity, time.Now)
}

// ProvePreparedAuditFieldAt uses now for the pre- and post-prove expiry checks.
// It clears each supplied prepared object and witness on every return.
func ProvePreparedAuditFieldAt(ctx context.Context, client HTTPProverClient, prepared *privacyaudit.Prepared, full witness.Witness, snapshots AuditSnapshotSource, registry *privacyzk.ArtifactRegistry, identity *privacytypes.CircuitSetIdentity, now func() time.Time) (sdk.Msg, error) {
	defer prepared.Clear()
	defer clearAuditWitness(full)
	if prepared == nil {
		return nil, fmt.Errorf("prepared audit transaction is required")
	}
	if full == nil || snapshots == nil {
		return nil, fmt.Errorf("audit full witness and fresh snapshot source are required")
	}
	if now == nil {
		now = time.Now
	}
	current, err := snapshots(ctx)
	if err != nil {
		return nil, err
	}
	if !prepared.ValidFor(current, now()) {
		return nil, fmt.Errorf("prepared audit transaction is stale before proving")
	}
	request, err := NewAuditFieldProofRequest(prepared, full)
	if err != nil {
		return nil, err
	}
	defer clear(request.Witness)
	response, err := client.ProveAuditField(ctx, *request)
	if err != nil {
		return nil, err
	}
	current, err = snapshots(ctx)
	if err != nil {
		return nil, err
	}
	if !prepared.ValidFor(current, now()) {
		return nil, fmt.Errorf("prepared audit transaction is stale after proving")
	}
	if err := ValidateAuditFieldProofResponse(prepared, registry, identity, *response); err != nil {
		return nil, err
	}
	return prepared.BuildMessage(response.Proof)
}

func ValidateAuditFieldProofResponseForSnapshot(prepared *privacyaudit.Prepared, snapshot privacyaudit.Snapshot, registry *privacyzk.ArtifactRegistry, identity *privacytypes.CircuitSetIdentity, response AuditFieldProofResponse) error {
	if prepared == nil || !prepared.ValidFor(snapshot, time.Now()) {
		return fmt.Errorf("prepared audit transaction is stale")
	}
	return ValidateAuditFieldProofResponse(prepared, registry, identity, response)
}

func DecodeAuditFieldProofRequestJSON(payload []byte) (*AuditFieldProofRequest, error) {
	var request AuditFieldProofRequest
	if err := strictjson.Decode(payload, &request); err != nil {
		clear(request.Witness)
		return nil, fmt.Errorf("invalid audit-field proof request JSON: %w", err)
	}
	return &request, nil
}

func DecodeAuditFieldProofResponseJSON(payload []byte) (*AuditFieldProofResponse, error) {
	var response AuditFieldProofResponse
	if err := strictjson.Decode(payload, &response); err != nil {
		return nil, fmt.Errorf("invalid audit-field proof response JSON: %w", err)
	}
	return &response, nil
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

// Counts come from local fixed-size declarations, never from active batch counts
// or untrusted witness headers. NewSchema does not compile the circuit.
func auditFieldWitnessSchema(id privacyzk.CircuitID) (*schema.Schema, error) {
	var circuit frontend.Circuit
	switch id {
	case privacyzk.CircuitDepositAuditField:
		circuit = &privacycircuit.DepositAuditFieldV1{}
	case privacyzk.CircuitSpendAuditField:
		circuit = &privacycircuit.SpendAuditFieldV1{}
	case privacyzk.CircuitJoinSplitAuditField:
		circuit = &privacycircuit.JoinSplitAuditFieldV1{}
	case privacyzk.CircuitBatchJoinSplitAuditField:
		circuit = &privacycircuit.BatchJoinSplitAuditFieldV1{}
	default:
		return nil, fmt.Errorf("unsupported audit-field circuit")
	}
	return frontend.NewSchema(ecc.BN254.ScalarField(), circuit)
}

func auditWitnessSize(s *schema.Schema) int {
	return 12 + bn254fr.Bytes*(s.NbPublic+s.NbSecret)
}

func validateAuditWitnessHeader(id privacyzk.CircuitID, encoded []byte) error {
	if len(encoded) < 12 {
		return fmt.Errorf("invalid audit full witness header")
	}
	schema, err := auditFieldWitnessSchema(id)
	if err != nil {
		return err
	}
	public := uint64(binary.BigEndian.Uint32(encoded[:4]))
	secret := uint64(binary.BigEndian.Uint32(encoded[4:8]))
	vector := uint64(binary.BigEndian.Uint32(encoded[8:12]))
	if public != 23 || public != uint64(schema.NbPublic) || secret != uint64(schema.NbSecret) || vector != public+secret || len(encoded) != auditWitnessSize(schema) {
		return fmt.Errorf("audit full witness counts or size do not match local circuit schema")
	}
	return nil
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

func equalFieldBytes(raw [][]byte, expected []auditfield.Field32) bool {
	if len(raw) != len(expected) {
		return false
	}
	for i, value := range raw {
		if !bytes.Equal(value, expected[i][:]) {
			return false
		}
	}
	return true
}

func cloneByteSlices(values [][]byte) [][]byte {
	result := make([][]byte, len(values))
	for i, value := range values {
		result[i] = bytes.Clone(value)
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
