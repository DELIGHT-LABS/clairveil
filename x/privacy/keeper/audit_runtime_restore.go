package keeper

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/DELIGHT-LABS/clairveil/internal/auditinit"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// ErrAuditRuntimeMetadataMissing lets an upgrading host recognize its last
// pre-initialization block using its own authenticated upgrade plan.
var ErrAuditRuntimeMetadataMissing = errors.New("audit runtime metadata is missing")

// Key and wire format are shared with Maroo's already committed audit_runtime store.
var auditRuntimeMetadataKey = []byte{1}

func (k Keeper) persistAuditRuntime(ctx sdk.Context) error {
	if k.audit.runtimeStore == nil {
		return nil
	}
	var record [41]byte
	record[0] = 1
	copy(record[1:33], k.audit.nonce[:])
	binary.BigEndian.PutUint64(record[33:], k.audit.initialHeight)
	return k.audit.runtimeStore.OpenKVStore(ctx).Set(auditRuntimeMetadataKey, record[:])
}

// RestoreAuditRuntime configures an uninitialized keeper from a committed DB
// or a completed snapshot. Supply the host's trusted circuit and epoch-1 key
// pins in config. NetworkNonce and InitialHeight come from RuntimeStore.
// Run before serving requests, with a fresh context at the committed height.
func (k *Keeper) RestoreAuditRuntime(ctx sdk.Context, config AuditRuntimeConfig) error {
	if k.AuditRuntimeEnabled() {
		return fmt.Errorf("audit runtime is immutable once configured")
	}
	if config.RuntimeStore == nil || ctx.ChainID() == "" || ctx.BlockHeight() < 1 {
		return fmt.Errorf("audit runtime restore requires the metadata store, chain ID and committed height")
	}
	raw, err := config.RuntimeStore.OpenKVStore(ctx).Get(auditRuntimeMetadataKey)
	if err != nil {
		return err
	}
	if raw == nil {
		return ErrAuditRuntimeMetadataMissing
	}
	if len(raw) != 41 || raw[0] != 1 {
		return fmt.Errorf("invalid audit runtime metadata")
	}
	config.InitialHeight = binary.BigEndian.Uint64(raw[33:])
	if config.InitialHeight == 0 || config.InitialHeight > uint64(ctx.BlockHeight()) {
		return fmt.Errorf("invalid loaded audit initial height")
	}
	copy(config.NetworkNonce[:], raw[1:33])

	// Keep registered services unconfigured if any check fails. Restore only
	// reads the committed stores, including when retrying a rejected snapshot.
	// Only the immutable host dependencies are needed to validate this view.
	candidate := NewKeeper(k.cdc, k.storeService, k.paramstore, k.bankKeeper)
	if err := candidate.ConfigureAuditRuntime(config); err != nil {
		return err
	}
	if err := candidate.ValidateLoadedAuditIdentity(ctx); err != nil {
		return err
	}
	history, err := candidate.exportAuditManagementState(ctx)
	if err != nil {
		return err
	}
	history.RestartHeight = uint64(ctx.BlockHeight()) + 1
	if err := history.ValidateAuditManagementState(); err != nil {
		return err
	}
	anchor, err := auditinit.GenesisAnchor(ctx.ChainID(), config.NetworkNonce[:], config.InitialHeight)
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
	return k.publishAuditRuntime(candidate.audit)
}
