package keeper

import (
	"bytes"
	"fmt"
	"reflect"

	"github.com/DELIGHT-LABS/clairveil/internal/auditinit"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// ValidateLoadedAuditState checks a committed DB, including its complete key
// lifecycle. InitChain uses ValidateLoadedAuditIdentity instead: its context
// may precede the immutable first-chain height and is not a committed block.
func (k Keeper) ValidateLoadedAuditState(ctx sdk.Context) error {
	if err := k.ValidateLoadedAuditIdentity(ctx); err != nil {
		return err
	}
	if ctx.ChainID() == "" || ctx.BlockHeight() < 1 || k.audit.initialHeight > uint64(ctx.BlockHeight()) {
		return fmt.Errorf("invalid loaded audit initial height")
	}
	history, err := k.exportAuditManagementState(ctx)
	if err != nil {
		return err
	}
	history.InitialHeight = k.audit.initialHeight
	history.RestartHeight = uint64(ctx.BlockHeight()) + 1
	if err := history.ValidateAuditManagementState(); err != nil {
		return err
	}
	if err := k.validateAuditKeyIndex(ctx, history.AuditKeyHistory); err != nil {
		return err
	}
	anchor, err := auditinit.GenesisAnchor(ctx.ChainID(), k.audit.nonce[:], k.audit.initialHeight)
	if err != nil {
		return err
	}
	stored, err := k.storeService.OpenKVStore(ctx).Get([]byte{0x1b})
	if err != nil {
		return err
	}
	origin := history.AuditKeyHistory[0].Origin
	if origin.Kind != 3 || !bytes.Equal(origin.Anchor, anchor[:]) || !bytes.Equal(stored, anchor[:]) {
		return fmt.Errorf("loaded initial audit key provenance mismatch")
	}
	return nil
}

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
