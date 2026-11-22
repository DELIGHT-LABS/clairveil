package field

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDecodeMerkleProofRequiresExactCanonicalPath(t *testing.T) {
	left, right := fmt.Sprintf("%064x", 1), fmt.Sprintf("%064x", 2)
	nodes, helpers, err := DecodeMerkleProof([]string{left, right}, []uint32{1, 0}, 2)
	require.NoError(t, err)
	require.Equal(t, int64(1), nodes[0].Int64())
	require.Equal(t, int64(2), nodes[1].Int64())
	require.Equal(t, []int{1, 0}, helpers)

	for _, tc := range []struct {
		name    string
		path    []string
		helpers []uint32
		err     string
	}{
		{name: "short path", path: []string{left}, helpers: []uint32{1, 0}, err: "requires 2 siblings and helper bits"},
		{name: "extra path", path: []string{left, right, left}, helpers: []uint32{1, 0}, err: "requires 2 siblings and helper bits"},
		{name: "short helpers", path: []string{left, right}, helpers: []uint32{1}, err: "requires 2 siblings and helper bits"},
		{name: "non-bit helper", path: []string{left, right}, helpers: []uint32{1, 2}, err: "must be 0 or 1"},
		{name: "short sibling", path: []string{left, "02"}, helpers: []uint32{1, 0}, err: "must encode exactly 32 bytes"},
		{name: "invalid sibling hex", path: []string{left, strings.Repeat("z", 64)}, helpers: []uint32{1, 0}, err: "invalid hex"},
		{name: "sibling exceeds field modulus", path: []string{left, strings.Repeat("f", 64)}, helpers: []uint32{1, 0}, err: "field element is not canonical"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			nodes, helpers, err := DecodeMerkleProof(tc.path, tc.helpers, 2)
			require.ErrorContains(t, err, tc.err)
			require.Nil(t, nodes)
			require.Nil(t, helpers)
		})
	}
}
