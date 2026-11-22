package keeper

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// The singleton holds the last registered epoch. The same prefix with a
// 32-byte key ID suffix holds the epoch that first registered that ID.
const auditKeyIndexPrefix byte = 0x1f

func auditKeyIDIndexKey(id []byte) []byte {
	return append([]byte{auditKeyIndexPrefix}, id...)
}

func addAuditKeyIndexEntries(entries map[string][]byte, history []*types.AuditKeyHistoryV4) {
	for _, key := range history {
		entries[string(auditKeyIDIndexKey(key.KeyID))] = sdk.Uint64ToBigEndian(key.Epoch)
	}
	entries[string([]byte{auditKeyIndexPrefix})] = sdk.Uint64ToBigEndian(uint64(len(history)))
}

// Committed stores from before the index are upgraded by the first successful
// management write. The caller must pass its unpublished transaction cache.
func (k Keeper) ensureAuditKeyIndex(ctx sdk.Context) (uint64, error) {
	store := k.storeService.OpenKVStore(ctx)
	last, err := store.Get([]byte{auditKeyIndexPrefix})
	if err != nil {
		return 0, err
	}
	if last != nil {
		if len(last) != 8 || binary.BigEndian.Uint64(last) == 0 {
			return 0, fmt.Errorf("invalid audit key index epoch")
		}
		return binary.BigEndian.Uint64(last), nil
	}

	history, err := k.exportAuditManagementState(ctx)
	if err != nil {
		return 0, err
	}
	history.InitialHeight = k.audit.initialHeight
	history.RestartHeight = uint64(ctx.BlockHeight()) + 1
	if err := history.ValidateAuditManagementState(); err != nil {
		return 0, err
	}
	if err := k.validateAuditKeyIndex(ctx, history.AuditKeyHistory); err != nil {
		return 0, err
	}
	entries := make(map[string][]byte, len(history.AuditKeyHistory)+1)
	addAuditKeyIndexEntries(entries, history.AuditKeyHistory)
	for _, key := range sortedAuditKeys(entries) {
		if err := store.Set([]byte(key), entries[key]); err != nil {
			return 0, err
		}
	}
	return uint64(len(history.AuditKeyHistory)), nil
}

// Recompute the index from the verified history at restart. An entirely absent
// index is valid for old databases, but a partial or inconsistent index fails.
func (k Keeper) validateAuditKeyIndex(ctx sdk.Context, history []*types.AuditKeyHistoryV4) (returnErr error) {
	store := k.storeService.OpenKVStore(ctx)
	it, err := store.Iterator([]byte{auditKeyIndexPrefix}, []byte{auditKeyIndexPrefix + 1})
	if err != nil {
		return err
	}
	defer func() { returnErr = errors.Join(returnErr, it.Close()) }()
	if !it.Valid() {
		return nil
	}

	expected := make(map[string][]byte, len(history)+1)
	addAuditKeyIndexEntries(expected, history)
	for ; it.Valid(); it.Next() {
		key := string(it.Key())
		want, exists := expected[key]
		if !exists || !bytes.Equal(want, it.Value()) {
			return fmt.Errorf("audit key index does not match history")
		}
		delete(expected, key)
	}
	if len(expected) != 0 {
		return fmt.Errorf("audit key index is incomplete")
	}
	return nil
}
