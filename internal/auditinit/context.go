package auditinit

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

type key struct{}

func Active(ctx context.Context) bool { v, _ := ctx.Value(key{}).(bool); return v }

// Run keeps the initialization marker inside the application-owned callback.
func Run(ctx sdk.Context, initialize func(sdk.Context) error) error {
	if Active(ctx) {
		return fmt.Errorf("nested audit initialization")
	}
	return initialize(ctx.WithValue(key{}, true))
}

// GenesisAnchor binds initial key provenance to the network and its original height.
func GenesisAnchor(chainID string, networkNonce []byte, initialHeight uint64) ([32]byte, error) {
	if len(networkNonce) != 32 {
		return [32]byte{}, fmt.Errorf("audit network nonce must be 32 bytes")
	}
	if initialHeight == 0 || initialHeight > 1<<63-1 {
		return [32]byte{}, fmt.Errorf("audit initial height is invalid")
	}
	var height [8]byte
	binary.BigEndian.PutUint64(height[:], initialHeight)
	prefix := []byte("clairveil/privacy/genesis-anchor/v1")
	input := make([]byte, 0, len(prefix)+len(chainID)+len(networkNonce)+len(height))
	input = append(input, prefix...)
	input = append(input, chainID...)
	input = append(input, networkNonce...)
	input = append(input, height[:]...)
	return sha256.Sum256(input), nil
}
