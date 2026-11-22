package keeper

import (
	"bytes"
	"fmt"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"reflect"
)

func (k Keeper) ValidateLoadedAuditIdentity(ctx sdk.Context) error {
	if k.audit == nil {
		return fmt.Errorf("audit runtime missing")
	}
	identity, found, err := k.GetCircuitSetIdentity(ctx)
	if err != nil {
		return err
	}
	if !found || !reflect.DeepEqual(identity, k.audit.identity) {
		return fmt.Errorf("loaded audit circuit identity mismatch")
	}
	// Initial key PoP binds the stored state to the configured chain/nonce and
	// original initial height even when no private transition has occurred.
	key, _, err := k.getAuditKey(ctx, 1)
	if err != nil {
		return err
	}
	if !k.audit.matchesInitialKey(key.Epoch, key.Suite, key.KeyID[:], key.PK) {
		return fmt.Errorf("loaded initial audit key mismatch")
	}
	return nil
}

// The configured pin covers the key. Each stored PoP is verified against the network separately.
func (r *auditRuntime) matchesInitialKey(epoch uint64, suite uint16, id, public []byte) bool {
	pin := r.initialKey
	return pin.Epoch == epoch && pin.Suite == suite && bytes.Equal(pin.KeyID, id) && bytes.Equal(pin.PublicKey, public)
}
