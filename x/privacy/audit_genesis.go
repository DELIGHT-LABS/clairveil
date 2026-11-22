package privacy

import (
	"fmt"

	"github.com/DELIGHT-LABS/clairveil/internal/auditinit"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// RunAuditGenesis exposes the trusted application-owned V4 genesis boundary
// without exposing the internal context marker or its representation.
func RunAuditGenesis(ctx sdk.Context, initialize func(sdk.Context) error) error {
	if initialize == nil {
		return fmt.Errorf("audit genesis initializer is required")
	}
	return auditinit.Run(ctx, initialize)
}

// ComputeAuditGenesisAnchor derives the stable first-chain provenance anchor
// used by fresh and exported V4 genesis state.
func ComputeAuditGenesisAnchor(chainID string, networkNonce []byte, initialHeight uint64) ([32]byte, error) {
	return auditinit.GenesisAnchor(chainID, networkNonce, initialHeight)
}
