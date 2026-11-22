package keeper

import (
	"fmt"
	"math/big"
	"sort"
	"strings"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

func (k Keeper) InitGenesisCommitments(ctx sdk.Context, commitments [][]byte) error {
	if !k.allowsGenesisStateImport(ctx) {
		return fmt.Errorf("legacy state mutation is disabled")
	}
	if err := k.EnsureCanAppendCommitments(ctx, uint64(len(commitments))); err != nil {
		return fmt.Errorf("genesis commitments exceed merkle tree capacity: %w", err)
	}
	if err := types.ValidateDistinctCanonicalFieldElements("genesis commitment", commitments); err != nil {
		return fmt.Errorf("invalid genesis commitments: %w", err)
	}

	for i, commitment := range commitments {
		canonicalCommitment, err := validateFieldElementBytesStrict(commitment)
		if err != nil {
			return fmt.Errorf("genesis commitment at index %d is invalid: %w", i, err)
		}

		if err := k.appendCommitment(ctx, canonicalCommitment); err != nil {
			return fmt.Errorf("failed to append the genesis commitment at index %d: %w", i, err)
		}
	}

	return nil
}

func (k Keeper) InitGenesisHistoricalRoots(ctx sdk.Context, roots [][]byte) error {
	if !k.allowsGenesisStateImport(ctx) {
		return fmt.Errorf("legacy state mutation is disabled")
	}
	if err := types.ValidateDistinctCanonicalFieldElements("genesis historical root", roots); err != nil {
		return fmt.Errorf("invalid genesis historical roots: %w", err)
	}
	recomputedRoots, err := k.ExportGenesisHistoricalRoots(ctx)
	if err != nil {
		return fmt.Errorf("failed to read recomputed commitment prefix roots: %w", err)
	}
	if len(roots) != len(recomputedRoots) {
		return fmt.Errorf("genesis historical roots do not match commitment prefixes: got %d roots, recomputed %d", len(roots), len(recomputedRoots))
	}
	for i, root := range roots {
		canonicalRoot, err := validateFieldElementBytesStrict(root)
		if err != nil {
			return fmt.Errorf("genesis historical root at index %d is invalid: %w", i, err)
		}

		if !k.CheckHistoricalRoot(ctx, canonicalRoot) {
			return fmt.Errorf("genesis historical root at index %d does not match any commitment prefix root", i)
		}
	}

	return nil
}

func (k Keeper) InitGenesisNullifiers(ctx sdk.Context, nullifiers [][]byte) error {
	if !k.allowsGenesisStateImport(ctx) {
		return fmt.Errorf("legacy state mutation is disabled")
	}
	if err := types.ValidateDistinctCanonicalFieldElements("genesis nullifier", nullifiers); err != nil {
		return fmt.Errorf("invalid genesis nullifiers: %w", err)
	}
	for i, nullifier := range nullifiers {
		canonicalNullifier, err := validateFieldElementBytesStrict(nullifier)
		if err != nil {
			return fmt.Errorf("genesis nullifier at index %d is invalid: %w", i, err)
		}

		if err := k.setNullifier(ctx, canonicalNullifier); err != nil {
			return err
		}
	}

	return nil
}

func (k Keeper) ExportGenesisCommitments(ctx sdk.Context) ([][]byte, error) {
	count, err := k.GetLeafCountStrict(ctx)
	if err != nil {
		return nil, fmt.Errorf("cannot export genesis commitments from invalid merkle tree state: %w", err)
	}

	commitments := make([][]byte, 0, count)
	store := k.storeService.OpenKVStore(ctx)
	for i := uint64(0); i < count; i++ {
		leaf, err := store.Get(append([]byte("Leaf/"), sdk.Uint64ToBigEndian(i)...))
		if err != nil {
			return nil, fmt.Errorf("read commitment leaf at index %d: %w", i, err)
		}
		if len(leaf) == 0 {
			return nil, fmt.Errorf("commitment leaf at index %d is missing during genesis export", i)
		}

		canonicalLeaf, err := k.validateExportFieldBytes(leaf)
		if err != nil {
			return nil, fmt.Errorf("commitment leaf at index %d is non-canonical during genesis export: %w", i, err)
		}

		commitments = append(commitments, canonicalLeaf)
	}

	return commitments, nil
}

func (k Keeper) ExportGenesisHistoricalRoots(ctx sdk.Context) ([][]byte, error) {
	return k.exportFieldValuesByPrefix(ctx, types.KeyPrefixHistoricalRoot)
}

func (k Keeper) ExportGenesisNullifiers(ctx sdk.Context) ([][]byte, error) {
	return k.exportFieldValuesByPrefix(ctx, types.KeyPrefixNullifier)
}

func (k Keeper) InitGenesisReserveBalancesV1(ctx sdk.Context, balances []*types.ReserveBalanceV1) error {
	if !k.allowsGenesisStateImport(ctx) {
		return fmt.Errorf("legacy state mutation is disabled")
	}
	for i, balance := range balances {
		if balance == nil {
			return fmt.Errorf("genesis reserve balance %d is nil", i)
		}
		if err := sdk.ValidateDenom(balance.CanonicalDenom); err != nil || balance.CanonicalDenom != strings.TrimSpace(balance.CanonicalDenom) {
			return fmt.Errorf("genesis reserve balance %d denom is invalid", i)
		}
		_, registered, err := k.GetAssetByDenomV1(ctx, balance.CanonicalDenom)
		if err != nil {
			return fmt.Errorf("genesis reserve balance %d asset registry lookup failed: %w", i, err)
		}
		if !registered {
			return fmt.Errorf("genesis reserve balance %d denom %q is not registered", i, balance.CanonicalDenom)
		}
		deposited, err := parseReserveAmount(balance.TotalDeposited)
		if err != nil {
			return fmt.Errorf("genesis reserve balance %d total_deposited is invalid", i)
		}
		withdrawn, err := parseReserveAmount(balance.TotalWithdrawn)
		if err != nil {
			return fmt.Errorf("genesis reserve balance %d total_withdrawn is invalid", i)
		}
		liability := new(big.Int).Sub(deposited, withdrawn)
		if liability.Sign() < 0 || liability.BitLen() > 256 {
			return fmt.Errorf("genesis reserve balance %d liability is invalid", i)
		}
		if err := k.setReserveAmount(ctx, types.GetReserveDepositKey(balance.CanonicalDenom), deposited); err != nil {
			return err
		}
		if err := k.setReserveAmount(ctx, types.GetReserveWithdrawKey(balance.CanonicalDenom), withdrawn); err != nil {
			return err
		}
	}
	return nil
}

func (k Keeper) ExportGenesisReserveBalancesV1(ctx sdk.Context) ([]*types.ReserveBalanceV1, error) {
	denoms := make(map[string]struct{})
	if k.audit != nil {
		// V4 exports commit to a row for every registered denom, including
		// unused assets. The registry supplies the expected row set.
		assets, err := k.ExportGenesisAssetRegistryV1(ctx)
		if err != nil {
			return nil, err
		}
		for _, asset := range assets {
			denoms[asset.CanonicalDenom] = struct{}{}
		}
	}
	store := k.storeService.OpenKVStore(ctx)
	for _, prefix := range []byte{types.KeyPrefixReserveDeposit, types.KeyPrefixReserveWithdraw} {
		prefixBytes := []byte{prefix}
		iterator, err := store.Iterator(prefixBytes, storetypes.PrefixEndBytes(prefixBytes))
		if err != nil {
			return nil, err
		}
		for ; iterator.Valid(); iterator.Next() {
			key := iterator.Key()
			if len(key) <= 1 {
				iterator.Close()
				return nil, fmt.Errorf("reserve counter contains empty denom key")
			}
			denom := string(key[1:])
			if err := sdk.ValidateDenom(denom); err != nil {
				iterator.Close()
				return nil, fmt.Errorf("reserve counter contains invalid denom: %w", err)
			}
			denoms[denom] = struct{}{}
		}
		iterator.Close()
	}

	sortedDenoms := make([]string, 0, len(denoms))
	for denom := range denoms {
		sortedDenoms = append(sortedDenoms, denom)
	}
	sort.Strings(sortedDenoms)
	balances := make([]*types.ReserveBalanceV1, 0, len(sortedDenoms))
	for _, denom := range sortedDenoms {
		deposited, err := k.getReserveAmount(ctx, types.GetReserveDepositKey(denom))
		if err != nil {
			return nil, err
		}
		withdrawn, err := k.getReserveAmount(ctx, types.GetReserveWithdrawKey(denom))
		if err != nil {
			return nil, err
		}
		liability := new(big.Int).Sub(deposited, withdrawn)
		if liability.Sign() < 0 || liability.BitLen() > 256 {
			return nil, fmt.Errorf("reserve counter for %s is inconsistent", denom)
		}
		balances = append(balances, &types.ReserveBalanceV1{
			CanonicalDenom: denom,
			TotalDeposited: deposited.String(),
			TotalWithdrawn: withdrawn.String(),
		})
	}
	return balances, nil
}

func (k Keeper) exportFieldValuesByPrefix(ctx sdk.Context, prefix byte) ([][]byte, error) {
	store := k.storeService.OpenKVStore(ctx)
	prefixBytes := []byte{prefix}

	iterator, err := store.Iterator(prefixBytes, storetypes.PrefixEndBytes(prefixBytes))
	if err != nil {
		return nil, err
	}
	defer iterator.Close()

	values := make([][]byte, 0)
	for ; iterator.Valid(); iterator.Next() {
		key := iterator.Key()
		if len(key) <= 1 {
			return nil, fmt.Errorf("invalid genesis export key length for prefix 0x%x", prefix)
		}

		canonical, err := k.validateExportFieldBytes(key[1:])
		if err != nil {
			return nil, fmt.Errorf("non-canonical genesis export value for prefix 0x%x: %w", prefix, err)
		}

		values = append(values, canonical)
	}

	return values, nil
}

// Legacy stores may contain field elements written at a shorter width.
func (k Keeper) validateExportFieldBytes(raw []byte) ([]byte, error) {
	if k.audit == nil {
		var err error
		raw, err = canonicalizeFieldBytes(raw)
		if err != nil {
			return nil, err
		}
	}
	return validateFieldElementBytesStrict(raw)
}
