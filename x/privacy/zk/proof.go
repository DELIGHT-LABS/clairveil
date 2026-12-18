package zk

import (
	"fmt"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/internal/proofcodec"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	"github.com/consensys/gnark-crypto/ecc/bn254/fr"
	"github.com/consensys/gnark/backend/groth16"
	"github.com/consensys/gnark/backend/witness"
)

const CanonicalBN254Groth16ProofSize = proofcodec.CanonicalBN254Groth16ProofSize
const MaxBN254Groth16ProofSize = proofcodec.MaxBN254Groth16ProofSize

var compressedProofPointOffsets = proofcodec.CompressedPointOffsets()

func ValidateCanonicalProofFramingBN254(proofBytes []byte) error {
	return proofcodec.ValidateCanonicalProofFramingBN254(proofBytes)
}

func ReadCanonicalProofBN254(proofBytes []byte) (groth16.Proof, error) {
	proof, err := proofcodec.ReadCanonicalProofBN254(proofBytes)
	if err != nil {
		return nil, err
	}
	return proof, nil
}

func ValidateCanonicalProofBN254(proofBytes []byte) error {
	_, err := ReadCanonicalProofBN254(proofBytes)
	return err
}

// VerifyProof selects only this registry's exact circuit and expected identity.
// It does not derive public inputs from chain messages or retry another key/set.
func (r *ArtifactRegistry) VerifyProof(circuitID CircuitID, encoded []byte, public witness.Witness, expected *privacytypes.CircuitSetIdentity) error {
	proof, err := ReadCanonicalProofBN254(encoded)
	if err != nil {
		return err
	}
	if public == nil {
		return fmt.Errorf("public witness is required")
	}
	fields, err := PublicInputSchema(string(circuitID))
	if err != nil {
		return err
	}
	vector, ok := public.Vector().(fr.Vector)
	if !ok || len(vector) != len(fields) {
		return fmt.Errorf("public witness does not match circuit schema")
	}
	if err := r.CheckReadiness(ArtifactRoleValidator, []CircuitID{circuitID}, expected); err != nil {
		return err
	}
	vk, err := r.VerifyingKey(circuitID)
	if err != nil {
		return err
	}
	return groth16.Verify(proof, vk, public)
}
