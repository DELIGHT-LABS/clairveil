// Package prover defines the V2 prover boundary used by portable wallets
// and the full SDK. It has no network or endpoint selection policy.
package prover

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/internal/strictjson"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/internal/proofcodec"
)

const (
	RequestVersion  = "v1"
	ResponseVersion = "v1"
)

// Request is intentionally an explicit trusted-prover boundary.
// Witness is a complete gnark witness and can contain r plus transaction
// secrets; callers must use only a local or independently controlled proverd
// and clear their prepared object immediately after the response is handled.
// The request never has a generic JSON route through wallet persistence.
type Request struct {
	Version      string   `json:"version"`
	CircuitSetID string   `json:"circuit_set_id"`
	CircuitID    string   `json:"circuit_id"`
	ArtifactHash []byte   `json:"artifact_hash"`
	PublicInputs [][]byte `json:"public_inputs"`
	Witness      []byte   `json:"witness"`
}

// Response repeats all public binding material. A client must
// verify the binding and proof before it constructs or broadcasts a
// v2 message; framing equality alone is not proof verification.
type Response struct {
	Version      string   `json:"version"`
	CircuitSetID string   `json:"circuit_set_id"`
	CircuitID    string   `json:"circuit_id"`
	ArtifactHash []byte   `json:"artifact_hash"`
	PublicInputs [][]byte `json:"public_inputs"`
	Proof        []byte   `json:"proof"`
}

// Executor receives borrowed witness bytes for exactly one operation. Do not
// log, persist, reuse, or forward these bytes without specific user consent.
// Return an owned response. Implementations must stop accessing the request
// and response when the call returns.
type Executor interface {
	ProveAuditField(context.Context, Request) (*Response, error)
}

type ExecutorFunc func(context.Context, Request) (*Response, error)

func (fn ExecutorFunc) ProveAuditField(ctx context.Context, r Request) (*Response, error) {
	if fn == nil {
		return nil, errors.New("missing prover callback")
	}
	return fn(ctx, r)
}

func (Request) Format(s fmt.State, _ rune) { _, _ = s.Write([]byte("prover.Request(<redacted>)")) }
func (Request) LogValue() slog.Value       { return slog.StringValue("prover.Request(<redacted>)") }

// Reply copies public response fields for custom executors. The client
// independently checks both the binding and the Groth16 proof.
func (r Request) Reply(proof []byte) *Response {
	out := &Response{Version: ResponseVersion, CircuitSetID: r.CircuitSetID, CircuitID: r.CircuitID, ArtifactHash: bytes.Clone(r.ArtifactHash), PublicInputs: make([][]byte, len(r.PublicInputs)), Proof: bytes.Clone(proof)}
	for i, v := range r.PublicInputs {
		out.PublicInputs[i] = bytes.Clone(v)
	}
	return out
}

// BoundProof returns a detached proof after checking the public framing
// against trusted values. A verifier must still check the proof itself.
func (r *Response) BoundProof(set, id string, hash []byte, inputs [][]byte) ([]byte, error) {
	if r == nil || r.Version != ResponseVersion || r.CircuitSetID != set || r.CircuitID != id || len(hash) != 32 ||
		!bytes.Equal(r.ArtifactHash, hash) || len(inputs) != 23 || len(r.PublicInputs) != len(inputs) {
		return nil, errors.New("audit proof response identity mismatch")
	}
	for i, v := range inputs {
		if len(v) != 32 || !bytes.Equal(v, r.PublicInputs[i]) {
			return nil, errors.New("audit proof response public inputs mismatch")
		}
	}
	if err := proofcodec.ValidateCanonicalProofFramingBN254(r.Proof); err != nil {
		return nil, err
	}
	return bytes.Clone(r.Proof), nil
}

// DecodeResponseJSON is the V2 transport decoder. Hosts must bound the body
// before buffering. Never include the response body in an error report.
func DecodeResponseJSON(payload []byte) (*Response, error) {
	var response Response
	if len(payload) > 1<<20 || strictjson.Decode(payload, &response) != nil {
		return nil, errors.New("invalid audit-field proof response JSON")
	}
	return &response, nil
}
