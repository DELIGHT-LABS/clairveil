package provertransport

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/auditfield"
	privacyzk "github.com/DELIGHT-LABS/clairveil/x/privacy/zk"
	"github.com/consensys/gnark-crypto/ecc"
	"github.com/consensys/gnark/backend/groth16"
	"github.com/consensys/gnark/backend/witness"
	"github.com/consensys/gnark/constraint"
	"github.com/consensys/gnark/frontend"
	"github.com/consensys/gnark/frontend/cs/r1cs"
	"github.com/stretchr/testify/require"
)

func auditWitnessRequestForTest(t *testing.T, id privacyzk.CircuitID) AuditFieldProofRequest {
	t.Helper()
	schema, err := auditFieldWitnessSchema(id)
	require.NoError(t, err)
	inputs := make([]auditfield.Field32, 23)
	values := make(chan any, len(inputs)+schema.NbSecret)
	for i := range inputs {
		inputs[i] = auditfield.Field32FromUint64(uint64(i + 1))
		values <- new(big.Int).SetBytes(inputs[i][:])
	}
	for range schema.NbSecret {
		values <- 0
	}
	close(values)
	full, err := witness.New(ecc.BN254.ScalarField())
	require.NoError(t, err)
	require.NoError(t, full.Fill(len(inputs), schema.NbSecret, values))
	var encoded bytes.Buffer
	_, err = full.WriteTo(&encoded)
	require.NoError(t, err)
	return AuditFieldProofRequest{
		Version: AuditFieldProofRequestVersion, CircuitSetID: privacyzk.AuditFieldCircuitSetID,
		CircuitID: string(id), ArtifactHash: bytes.Repeat([]byte{1}, 32),
		PublicInputs: fieldBytes(inputs), Witness: encoded.Bytes(),
	}
}

func TestDecodeAuditFieldProofWitnessBindsExactPI23(t *testing.T) {
	for _, id := range privacyzk.AuditFieldCircuitIDs() {
		t.Run(string(id), func(t *testing.T) {
			request := auditWitnessRequestForTest(t, id)
			decoded, err := DecodeAuditFieldProofWitness(request)
			require.NoError(t, err)
			require.NotNil(t, decoded)
			clearAuditWitness(decoded)
			request.PublicInputs[0] = auditfield.Field32FromUint64(99).Bytes()
			_, err = DecodeAuditFieldProofWitness(request)
			require.Error(t, err)
		})
	}
}

func TestDecodeAuditFieldProofWitnessRejectsMalformedFraming(t *testing.T) {
	setCount := func(offset int, count uint32) func([]byte) []byte {
		return func(raw []byte) []byte { binary.BigEndian.PutUint32(raw[offset:offset+4], count); return raw }
	}
	for _, tc := range []struct {
		name   string
		mutate func([]byte) []byte
	}{
		{"short header", func(raw []byte) []byte { return raw[:11] }},
		{"public count", setCount(0, 22)},
		{"public-only witness", setCount(4, 0)},
		{"secret count", setCount(4, 1)},
		{"vector count", setCount(8, 23)},
		{"maximum public count", setCount(0, ^uint32(0))},
		{"maximum secret count", setCount(4, ^uint32(0))},
		{"maximum vector count", setCount(8, ^uint32(0))},
		{"sum overflow", func(raw []byte) []byte {
			binary.BigEndian.PutUint32(raw[:4], 23)
			binary.BigEndian.PutUint32(raw[4:8], ^uint32(0))
			binary.BigEndian.PutUint32(raw[8:12], 22)
			return raw
		}},
		{"truncated vector", func(raw []byte) []byte { return raw[:len(raw)-1] }},
		{"trailing byte", func(raw []byte) []byte { return append(raw, 0) }},
		{"noncanonical field", func(raw []byte) []byte { ecc.BN254.ScalarField().FillBytes(raw[12:44]); return raw }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := auditWitnessRequestForTest(t, privacyzk.CircuitDepositAuditField)
			request.Witness = tc.mutate(request.Witness)
			_, err := DecodeAuditFieldProofWitness(request)
			require.Error(t, err)
		})
	}
}

// A deliberately mismatched, real R1CS checks the artifact boundary before a
// proving key is obtained or the runner is invoked.
type auditCountCircuit struct {
	Public []frontend.Variable `gnark:",public"`
	Secret []frontend.Variable
}

func (c *auditCountCircuit) Define(api frontend.API) error {
	for _, v := range append(append([]frontend.Variable{}, c.Public...), c.Secret...) {
		api.AssertIsEqual(v, 0)
	}
	return nil
}

type auditCountArtifacts struct {
	ccs       constraint.ConstraintSystem
	keyCalled bool
}

func (a *auditCountArtifacts) AuditFieldR1CS(privacyzk.CircuitID) (constraint.ConstraintSystem, error) {
	return a.ccs, nil
}
func (a *auditCountArtifacts) AuditFieldProvingKey(privacyzk.CircuitID) (groth16.ProvingKey, error) {
	a.keyCalled = true
	return nil, fmt.Errorf("test stops at proving key")
}

type auditCountRunner struct{ called bool }

func (r *auditCountRunner) ProveAuditField(constraint.ConstraintSystem, groth16.ProvingKey, witness.Witness) (groth16.Proof, error) {
	r.called = true
	return nil, fmt.Errorf("unexpected runner call")
}
func TestReferenceAuditFieldProverChecksR1CSCounts(t *testing.T) {
	request := auditWitnessRequestForTest(t, privacyzk.CircuitDepositAuditField)
	schema, err := auditFieldWitnessSchema(privacyzk.CircuitDepositAuditField)
	require.NoError(t, err)
	for _, tc := range []struct {
		name           string
		public, secret int
		matches        bool
	}{
		{"matching counts exclude constant wire", 23, schema.NbSecret, true},
		{"extra public", 24, schema.NbSecret, false},
		{"missing secret", 23, schema.NbSecret - 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ccs, err := frontend.Compile(ecc.BN254.ScalarField(), r1cs.NewBuilder, &auditCountCircuit{Public: make([]frontend.Variable, tc.public), Secret: make([]frontend.Variable, tc.secret)})
			require.NoError(t, err)
			artifacts := &auditCountArtifacts{ccs: ccs}
			runner := &auditCountRunner{}
			_, err = (ReferenceAuditFieldProver{Artifacts: artifacts, Runner: runner}).ProveAuditField(request)
			require.Error(t, err)
			require.Equal(t, tc.matches, artifacts.keyCalled)
			require.False(t, runner.called)
			if !tc.matches {
				require.ErrorContains(t, err, "R1CS witness counts")
			}
		})
	}
}

type rejectingAuditProver struct{ called bool }

func (p *rejectingAuditProver) ProveAuditField(AuditFieldProofRequest) (*AuditFieldProofResponse, error) {
	p.called = true
	return nil, fmt.Errorf("unexpected prover call")
}
func TestAuditFieldHTTPRejectsWitnessHeaderBeforeProver(t *testing.T) {
	request := auditWitnessRequestForTest(t, privacyzk.CircuitDepositAuditField)
	binary.BigEndian.PutUint32(request.Witness[:4], ^uint32(0))
	payload, err := json.Marshal(request)
	require.NoError(t, err)
	prover := &rejectingAuditProver{}
	handler := &HTTPHandler{AuditFieldProver: prover}
	req := httptest.NewRequest(http.MethodPost, AuditFieldProofPath, bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.False(t, prover.called)
}

func TestAuditFieldProofRequestJSONIsStrict(t *testing.T) {
	_, err := DecodeAuditFieldProofRequestJSON([]byte(`{"version":"v1","unexpected":true}`))
	require.Error(t, err)
	_, err = DecodeAuditFieldProofResponseJSON([]byte(`{"version":"v1","unexpected":true}`))
	require.Error(t, err)
}
