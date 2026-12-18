// Package proofcodec implements the canonical BN254 Groth16 wire format.
package proofcodec

import (
	"bytes"
	"encoding/binary"
	"fmt"

	groth16 "github.com/consensys/gnark/backend/groth16/bn254"
)

const CanonicalBN254Groth16ProofSize = 164
const MaxBN254Groth16ProofSize = 4 << 10

func CompressedPointOffsets() [4]int { return [4]int{0, 32, 96, 132} }

func ValidateCanonicalProofFramingBN254(proofBytes []byte) error {
	if len(proofBytes) > MaxBN254Groth16ProofSize {
		return fmt.Errorf("proof exceeds 4 KiB hard cap")
	}
	if len(proofBytes) != CanonicalBN254Groth16ProofSize {
		return fmt.Errorf("proof must be exactly %d bytes", CanonicalBN254Groth16ProofSize)
	}
	for _, offset := range CompressedPointOffsets() {
		if proofBytes[offset]&0xc0 == 0 {
			return fmt.Errorf("proof point at offset %d is not compressed", offset)
		}
	}
	if binary.BigEndian.Uint32(proofBytes[128:132]) != 0 {
		return fmt.Errorf("proof commitments are not supported")
	}
	return nil
}

func ReadCanonicalProofBN254(proofBytes []byte) (*groth16.Proof, error) {
	if err := ValidateCanonicalProofFramingBN254(proofBytes); err != nil {
		return nil, err
	}

	proof := new(groth16.Proof)
	read, err := proof.ReadFrom(bytes.NewReader(proofBytes))
	if err != nil {
		return nil, err
	}
	if read != int64(len(proofBytes)) {
		return nil, fmt.Errorf("proof decoder did not consume the full canonical frame")
	}

	var canonical bytes.Buffer
	if _, err := proof.WriteTo(&canonical); err != nil {
		return nil, err
	}
	if !bytes.Equal(canonical.Bytes(), proofBytes) {
		return nil, fmt.Errorf("proof is not canonically encoded")
	}

	return proof, nil
}
