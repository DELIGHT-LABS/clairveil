package provertransport

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	privacyaudit "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/audit"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/auditfield"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	privacyv2 "github.com/DELIGHT-LABS/clairveil/x/privacy/types/v2"
	privacyzk "github.com/DELIGHT-LABS/clairveil/x/privacy/zk"
	"github.com/consensys/gnark-crypto/ecc"
	bn254fr "github.com/consensys/gnark-crypto/ecc/bn254/fr"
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
		values <- 7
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

func TestReadAuditWitnessClearsPrivateCopyOnError(t *testing.T) {
	for _, failure := range []string{"PI23 mismatch", "partial decode"} {
		t.Run(failure, func(t *testing.T) {
			request := auditWitnessRequestForTest(t, privacyzk.CircuitDepositAuditField)
			inputs, err := validateAuditFieldProofRequest(request)
			require.NoError(t, err)
			if failure == "PI23 mismatch" {
				inputs[0] = auditfield.Field32FromUint64(99)
			} else {
				ecc.BN254.ScalarField().FillBytes(request.Witness[len(request.Witness)-32:])
			}
			original := bytes.Clone(request.Witness)
			full, err := witness.New(ecc.BN254.ScalarField())
			require.NoError(t, err)
			decoded, err := readAuditWitness(full, request.Witness, inputs)
			require.Error(t, err)
			require.Nil(t, decoded)
			values := full.Vector().(bn254fr.Vector)
			require.Greater(t, len(values), len(inputs))
			for i := range values {
				require.True(t, values[i].IsZero())
			}
			require.Equal(t, original, request.Witness)
		})
	}
}

type auditWitnessWriteFunc func(io.Writer) (int64, error)

func (f auditWitnessWriteFunc) WriteTo(dst io.Writer) (int64, error) {
	return f(dst)
}

func TestEncodeAuditFieldProofRequestUsesFixedStorage(t *testing.T) {
	for _, tc := range []struct{ name, wantErr string }{
		{"gnark writes", ""},
		{"PI23 mismatch", "public input 22 mismatch"},
		{"writer error", io.ErrUnexpectedEOF.Error()},
		{"short encoding", "encoded size"},
		{"incorrect count", "encoded size"},
		{"ignored overflow", "encoded size"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := auditWitnessRequestForTest(t, privacyzk.CircuitDepositAuditField)
			full, err := DecodeAuditFieldProofWitness(request)
			require.NoError(t, err)
			defer clearAuditWitness(full)
			wire := request.Witness
			request.Witness = nil
			if tc.name == "PI23 mismatch" {
				request.PublicInputs[22] = auditfield.Field32FromUint64(99).Bytes()
			}

			var storage []byte
			write := func(dst io.Writer) (int64, error) {
				storage = dst.(*auditWitnessWriter).remaining
				require.Equal(t, len(wire), len(storage))
				require.Equal(t, len(wire), cap(storage))
				if tc.name == "short encoding" || tc.name == "writer error" {
					_, err := dst.Write(wire[:len(wire)-1])
					require.NoError(t, err)
					if tc.name == "writer error" {
						return int64(len(wire) - 1), io.ErrUnexpectedEOF
					}
					return int64(len(wire)), nil
				}
				n, err := full.WriteTo(dst)
				require.NoError(t, err)
				require.Equal(t, wire, storage)
				switch tc.name {
				case "incorrect count":
					return n - 1, nil
				case "ignored overflow":
					written, err := dst.Write([]byte{1})
					require.Zero(t, written)
					require.ErrorIs(t, err, io.ErrShortWrite)
				}
				return n, nil
			}
			got, err := encodeAuditFieldProofRequest(request, auditWitnessWriteFunc(write))
			if tc.wantErr == "" {
				require.NoError(t, err)
				require.Same(t, &storage[0], &got.Witness[0])
				require.Equal(t, wire, got.Witness)
				clear(got.Witness)
			} else {
				require.ErrorContains(t, err, tc.wantErr)
				require.Nil(t, got)
				require.Equal(t, make([]byte, len(wire)), storage)
			}
			original, err := full.MarshalBinary()
			require.NoError(t, err)
			require.Equal(t, wire, original)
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
	ccs        constraint.ConstraintSystem
	r1csCalled bool
	keyCalled  bool
}

func (a *auditCountArtifacts) AuditFieldManifestHash() ([32]byte, error) {
	return [32]byte(bytes.Repeat([]byte{1}, 32)), nil
}

func (a *auditCountArtifacts) AuditFieldR1CS(privacyzk.CircuitID) (constraint.ConstraintSystem, error) {
	a.r1csCalled = true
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

func TestReferenceAuditFieldProverRejectsArtifactMismatchBeforeLoadingKeys(t *testing.T) {
	request := auditWitnessRequestForTest(t, privacyzk.CircuitDepositAuditField)
	request.ArtifactHash[0] ^= 1
	artifacts := &auditCountArtifacts{}
	runner := &auditCountRunner{}
	response, err := (ReferenceAuditFieldProver{Artifacts: artifacts, Runner: runner}).ProveAuditField(request)
	require.ErrorContains(t, err, "artifact identity mismatch")
	require.Nil(t, response)
	require.False(t, artifacts.r1csCalled)
	require.False(t, artifacts.keyCalled)
	require.False(t, runner.called)
}

func TestAuditFieldHTTPReportsArtifactMismatch(t *testing.T) {
	request := auditWitnessRequestForTest(t, privacyzk.CircuitDepositAuditField)
	request.ArtifactHash[0] ^= 1
	payload, err := json.Marshal(request)
	require.NoError(t, err)
	artifacts := &auditCountArtifacts{}
	runner := &auditCountRunner{}
	handler := &HTTPHandler{AuditFieldProver: ReferenceAuditFieldProver{Artifacts: artifacts, Runner: runner}}
	req := httptest.NewRequest(http.MethodPost, AuditFieldProofPath, bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)
	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.Contains(t, recorder.Body.String(), "artifact identity mismatch")
	require.False(t, artifacts.r1csCalled)
	require.False(t, runner.called)
}

func TestProvePreparedAuditFieldClearsOnMissingInputs(t *testing.T) {
	t.Run("missing prepared", func(t *testing.T) {
		request := auditWitnessRequestForTest(t, privacyzk.CircuitDepositAuditField)
		full, err := DecodeAuditFieldProofWitness(request)
		require.NoError(t, err)
		_, err = ProvePreparedAuditFieldAt(t.Context(), HTTPProverClient{}, nil, full, nil, nil, nil, nil)
		require.ErrorContains(t, err, "prepared audit transaction is required")
		for _, field := range full.Vector().(bn254fr.Vector) {
			require.True(t, field.IsZero())
		}
	})
	t.Run("missing witness", func(t *testing.T) {
		prepared := auditPreparedForTest(t, time.Unix(100, 0))
		_, err := ProvePreparedAuditFieldAt(t.Context(), HTTPProverClient{}, prepared, nil, nil, nil, nil, nil)
		require.ErrorContains(t, err, "full witness")
		_, err = prepared.ProverScalarBE32()
		require.ErrorContains(t, err, "cleared")
	})
	t.Run("missing snapshot source", func(t *testing.T) {
		prepared := auditPreparedForTest(t, time.Unix(100, 0))
		request := auditWitnessRequestForTest(t, privacyzk.CircuitDepositAuditField)
		full, err := DecodeAuditFieldProofWitness(request)
		require.NoError(t, err)
		_, err = ProvePreparedAuditFieldAt(t.Context(), HTTPProverClient{}, prepared, full, nil, nil, nil, nil)
		require.ErrorContains(t, err, "snapshot source")
		_, err = prepared.ProverScalarBE32()
		require.ErrorContains(t, err, "cleared")
		for _, field := range full.Vector().(bn254fr.Vector) {
			require.True(t, field.IsZero())
		}
	})
}

type auditFieldProveFunc func(AuditFieldProofRequest) (*AuditFieldProofResponse, error)

func (f auditFieldProveFunc) ProveAuditField(r AuditFieldProofRequest) (*AuditFieldProofResponse, error) {
	return f(r)
}

func TestProvePreparedAuditFieldUsesInjectedExpiryClock(t *testing.T) {
	expiry := time.Unix(100, 0)
	for _, tc := range []struct {
		name  string
		after time.Time
		want  string
	}{
		{"just before expiry reaches local proof verifier", expiry.Add(-time.Nanosecond), "requires registry and identity"},
		{"at expiry stops before proof verification", expiry, "stale after proving"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prepared := auditPreparedForTest(t, expiry)
			snapshot := prepared.Snapshot()
			wire := auditWitnessRequestForTest(t, privacyzk.CircuitDepositAuditField)
			wire.ArtifactHash = snapshot.ArtifactHash[:]
			wire.PublicInputs = fieldBytes(prepared.PublicInputs())
			for i, field := range wire.PublicInputs {
				copy(wire.Witness[12+i*32:], field)
			}
			full, err := DecodeAuditFieldProofWitness(wire)
			require.NoError(t, err)
			var proof bytes.Buffer
			_, err = groth16.NewProof(ecc.BN254).WriteTo(&proof)
			require.NoError(t, err)
			handler := &HTTPHandler{AuditFieldProver: auditFieldProveFunc(func(r AuditFieldProofRequest) (*AuditFieldProofResponse, error) {
				return NewAuditFieldProofResponse(r, snapshot.ArtifactHash, proof.Bytes())
			})}
			server := httptest.NewServer(handler)
			defer server.Close()
			snapshots := 0
			_, err = ProvePreparedAuditFieldAt(t.Context(),
				HTTPProverClient{BaseURL: server.URL, Client: server.Client()}, prepared, full,
				func(context.Context) (privacyaudit.Snapshot, error) {
					snapshots++
					return snapshot, nil
				}, nil, nil,
				func() time.Time {
					if snapshots == 1 {
						return expiry.Add(-time.Nanosecond)
					}
					return tc.after
				})
			require.ErrorContains(t, err, tc.want)
			require.Equal(t, 2, snapshots)
		})
	}
}

func auditPreparedForTest(t *testing.T, expiry time.Time) *privacyaudit.Prepared {
	t.Helper()
	seed := [32]byte{31: 7}
	secret, err := privacycrypto.ImportAuditSecretKeyBE32(seed[:])
	require.NoError(t, err)
	key, err := privacycrypto.AuditKeyFromSecret(secret)
	require.NoError(t, err)
	assetBytes := privacytypes.ComputeAssetIDV1("uclair").FillBytes(make([]byte, 32))
	asset, err := auditfield.ParseField32(assetBytes)
	require.NoError(t, err)
	size, err := privacytypes.EncryptedEnvelopeV1Size(privacytypes.EnvelopeDepositNoteV1)
	require.NoError(t, err)
	ciphertext, err := privacytypes.WrapEncryptedEnvelopeV1(privacytypes.EnvelopeDepositNoteV1, make([]byte, size-privacytypes.EncryptedEnvelopeV1HeaderSize))
	require.NoError(t, err)
	prepared, err := privacyaudit.Prepare(privacyaudit.PrepareInput{
		Snapshot: privacyaudit.Snapshot{Network: [32]byte{1}, Epoch: 1, Key: key, ArtifactHash: [32]byte{2}},
		Kind:     auditfield.KindDeposit, Creator: "clair1prepareddeposit", Amount: "7uclair",
		ExpiresAtUnix: expiry.Unix(), Principal: bytes.Repeat([]byte{2}, 20), PublicAsset: assetBytes,
		Outputs: []*privacyv2.OutputEffect{{Commitment: auditfield.Field32FromUint64(7).Bytes(), Ciphertext: ciphertext}},
		Plaintext: []auditfield.Field32{asset, auditfield.Field32FromUint64(7), auditfield.Field32FromUint64(1),
			auditfield.Field32FromUint64(2), auditfield.Field32FromUint64(3), auditfield.Field32FromUint64(4)},
	})
	require.NoError(t, err)
	t.Cleanup(prepared.Clear)
	return prepared
}
