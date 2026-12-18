// Package localprover proves and verifies the three Maroo v0.11.1 wallet
// circuits. Import it in a dedicated proving process/worker. It disables the
// process-wide gnark logger because solver errors can contain secret inputs.
package localprover

import (
	"bytes"
	"encoding/binary"
	"errors"
	"sync"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/internal/proofcodec"
	"github.com/consensys/gnark-crypto/ecc"
	"github.com/consensys/gnark-crypto/ecc/bn254/fr"
	tedwards "github.com/consensys/gnark-crypto/ecc/bn254/twistededwards"
	g16 "github.com/consensys/gnark/backend/groth16/bn254"
	"github.com/consensys/gnark/backend/witness"
	cs "github.com/consensys/gnark/constraint/bn254"
	"github.com/consensys/gnark/logger"
	_ "github.com/consensys/gnark/std/algebra/native/twistededwards" // Register circuit hints.
	_ "github.com/consensys/gnark/std/math/bits"
	"github.com/rs/zerolog"
)

const (
	publicCount     = 23
	PublicInputSize = publicCount * fr.Bytes
	ProofSize       = proofcodec.CanonicalBN254Groth16ProofSize
)

var (
	ErrWitness = errors.New("invalid witness or mismatched PI23")
	ErrProof   = errors.New("invalid proof or public inputs")
	ErrClosed  = errors.New("closed wallet prover")
)

func init() {
	logger.Disable()
	_ = tedwards.GetEdwardsCurve()
}

// Verifier is immutable. Verify accepts only the circuit passed to LoadVerifier.
type Verifier struct {
	id string
	vk *g16.VerifyingKey
}

func (v *Verifier) CircuitID() string { return v.id }

// Verify binds a canonical 164-byte proof to 23 independently computed big-endian fields.
func (v *Verifier) Verify(proof, expectedPI []byte) error {
	if v == nil || v.vk == nil || len(expectedPI) != PublicInputSize {
		return ErrProof
	}
	parsed, err := proofcodec.ReadCanonicalProofBN254(proof)
	if err != nil {
		return ErrProof
	}
	fields := make(fr.Vector, publicCount)
	for i := range fields {
		if err := fields[i].SetBytesCanonical(expectedPI[i*fr.Bytes : (i+1)*fr.Bytes]); err != nil {
			return ErrProof
		}
	}
	if err := g16.Verify(parsed, v.vk, fields); err != nil {
		return ErrProof
	}
	return nil
}

// Prover owns one R1CS and proving key. Do not copy it. Calls are serialized.
type Prover struct {
	mu       sync.Mutex
	r1cs     *cs.R1CS
	pk       *g16.ProvingKey
	verifier *Verifier
}

// Verifier returns the public part, which remains usable after Close.
func (p *Prover) Verifier() *Verifier { return p.verifier }

// Prove validates the witness header and independently supplied PI23 before
// invoking gnark. Both input buffers belong to the caller and must be kept
// immutable during this call. The caller should erase the witness afterwards.
func (p *Prover) Prove(encodedWitness, expectedPI []byte) ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.r1cs == nil {
		return nil, ErrClosed
	}
	// gnark v0.14 logs solver failures through the global logger even with
	// solver.WithLogger. Refuse to process private data if the host re-enabled it.
	if logger.Logger().GetLevel() != zerolog.Disabled {
		return nil, errors.New("gnark logging must be disabled for wallet proofs")
	}
	secret := p.r1cs.GetNbSecretVariables()
	total := publicCount + secret
	if p.r1cs.GetNbPublicVariables() != publicCount+1 || len(expectedPI) != PublicInputSize || len(encodedWitness) != 12+total*fr.Bytes {
		return nil, ErrWitness
	}
	u32 := binary.BigEndian.Uint32
	if u32(encodedWitness) != publicCount || int(u32(encodedWitness[4:])) != secret ||
		int(u32(encodedWitness[8:])) != total || !bytes.Equal(encodedWitness[12:12+PublicInputSize], expectedPI) {
		return nil, ErrWitness
	}
	full, err := witness.New(ecc.BN254.ScalarField())
	if err != nil {
		return nil, err
	}
	n, err := full.ReadFrom(bytes.NewReader(encodedWitness))
	fields := full.Vector().(fr.Vector)
	defer clear(fields)
	if err != nil || n != int64(len(encodedWitness)) || len(fields) != total {
		return nil, ErrWitness
	}
	proof, err := g16.Prove(p.r1cs, p.pk, full)
	if err != nil {
		return nil, errors.New("could not prove prepared witness")
	}
	if err := g16.Verify(proof, p.verifier.vk, fields[:publicCount:publicCount]); err != nil {
		return nil, ErrProof
	}
	var out bytes.Buffer
	if _, err := proof.WriteTo(&out); err != nil || out.Len() != ProofSize {
		return nil, ErrProof
	}
	return out.Bytes(), nil
}

// Close waits for a running proof and releases the large circuit and key.
func (p *Prover) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.r1cs, p.pk = nil, nil
}
