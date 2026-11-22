package field

import (
	"encoding/hex"
	"fmt"
	"math/big"
)

// DecodeMerkleProof validates an RPC or saved path before assigning it to a witness.
func DecodeMerkleProof(path []string, pathHelper []uint32, depth int) ([]*big.Int, []int, error) {
	if len(path) != depth || len(pathHelper) != depth {
		return nil, nil, fmt.Errorf("merkle path requires %d siblings and helper bits; got %d siblings and %d helper bits", depth, len(path), len(pathHelper))
	}

	nodes := make([]*big.Int, depth)
	helpers := make([]int, depth)
	for i, sibling := range path {
		if pathHelper[i] > 1 {
			return nil, nil, fmt.Errorf("path helper %d must be 0 or 1; got %d", i, pathHelper[i])
		}
		if len(sibling) != 2*ByteSize {
			return nil, nil, fmt.Errorf("merkle sibling %d must encode exactly %d bytes", i, ByteSize)
		}
		var raw [ByteSize]byte
		if _, err := hex.Decode(raw[:], []byte(sibling)); err != nil {
			return nil, nil, fmt.Errorf("merkle sibling %d has invalid hex: %w", i, err)
		}
		if err := ValidateCanonicalBytes32(raw[:]); err != nil {
			return nil, nil, fmt.Errorf("invalid merkle sibling %d: %w", i, err)
		}
		nodes[i] = new(big.Int).SetBytes(raw[:])
		helpers[i] = int(pathHelper[i])
	}
	return nodes, helpers, nil
}
