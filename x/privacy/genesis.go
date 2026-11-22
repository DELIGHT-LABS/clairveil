package privacy

import (
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/keeper"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/zk"
)

// InitGenesis initializes the module's state from a provided genesis state.
func InitGenesis(ctx sdk.Context, k keeper.Keeper, genState types.GenesisState) {
	validate := genState.Validate
	if k.AuditRuntimeEnabled() {
		validate = genState.ValidateAuditV4
	}
	if err := validate(); err != nil {
		panic(fmt.Errorf("invalid privacy genesis state: %w", err))
	}
	if genState.CircuitSetIdentity == nil {
		panic("invalid privacy genesis state: circuit_set_identity is required")
	}
	var verifierErr error
	if k.AuditRuntimeEnabled() {
		verifierErr = k.ValidateAuditGenesisVerifier(ctx, genState.CircuitSetIdentity)
	} else {
		verifierErr = zk.ValidateLocalVerifierIdentity(genState.CircuitSetIdentity)
	}
	if err := verifierErr; err != nil {
		panic(fmt.Errorf("privacy circuit identity preflight failed: %w", err))
	}
	if err := k.SetCircuitSetIdentity(ctx, genState.CircuitSetIdentity); err != nil {
		panic(fmt.Errorf("failed to initialize privacy circuit identity: %w", err))
	}
	if err := k.InitGenesisAssetRegistryV1(ctx, genState.AssetRegistry); err != nil {
		panic(fmt.Errorf("failed to initialize privacy asset registry: %w", err))
	}

	if err := k.InitGenesisCommitments(ctx, genState.Commitments); err != nil {
		panic(fmt.Errorf("failed to initialize privacy commitments: %w", err))
	}

	if err := k.InitGenesisHistoricalRoots(ctx, genState.HistoricalRoots); err != nil {
		panic(fmt.Errorf("failed to initialize privacy historical roots: %w", err))
	}
	if err := k.InitGenesisMerkleRootSnapshotsV1(ctx, genState.MerkleRootSnapshots); err != nil {
		panic(fmt.Errorf("failed to initialize privacy merkle root snapshots: %w", err))
	}

	if err := k.InitGenesisNullifiers(ctx, genState.Nullifiers); err != nil {
		panic(fmt.Errorf("failed to initialize privacy nullifiers: %w", err))
	}
	if err := k.InitGenesisReserveBalancesV1(ctx, genState.ReserveBalances); err != nil {
		panic(fmt.Errorf("failed to initialize privacy reserve balances: %w", err))
	}
	if err := k.InitGenesisPrivacyIndexV2(ctx, genState.PrivacyGlobalSequence, genState.PrivacyEvents, genState.PrivacyScanSummaries, genState.PrivacyScanOutputs); err != nil {
		panic(fmt.Errorf("failed to initialize privacy scan index: %w", err))
	}

	if err := k.SetAuditConfigV1(ctx, genState.AuditKeyId, genState.AuditKeyEpoch, genState.AuditMasterPubkey); err != nil {
		panic(fmt.Errorf("failed to initialize privacy audit config: %w", err))
	}
}

// ExportGenesis returns the module's exported genesis.
func ExportGenesis(ctx sdk.Context, k keeper.Keeper) *types.GenesisState {
	genesis, err := ExportGenesisChecked(ctx, k)
	if err != nil {
		panic(err)
	}
	return genesis
}

// ExportGenesisChecked returns store and validation errors to the caller.
func ExportGenesisChecked(ctx sdk.Context, k keeper.Keeper) (*types.GenesisState, error) {
	identity, found, err := k.GetCircuitSetIdentity(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to export privacy circuit identity: %w", err)
	}
	if !found {
		return nil, fmt.Errorf("failed to export privacy circuit identity: identity is missing")
	}
	genesis := types.DefaultGenesis(identity)

	commitments, err := k.ExportGenesisCommitments(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to export privacy commitments: %w", err)
	}

	historicalRoots, err := k.ExportGenesisHistoricalRoots(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to export privacy historical roots: %w", err)
	}

	nullifiers, err := k.ExportGenesisNullifiers(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to export privacy nullifiers: %w", err)
	}
	assetRegistry, err := k.ExportGenesisAssetRegistryV1(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to export privacy asset registry: %w", err)
	}
	rootSnapshots, err := k.ExportGenesisMerkleRootSnapshotsV1(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to export privacy merkle root snapshots: %w", err)
	}
	reserveBalances, err := k.ExportGenesisReserveBalancesV1(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to export privacy reserve balances: %w", err)
	}
	privacyEvents, err := k.ExportGenesisPrivacyEventsV1(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to export privacy events: %w", err)
	}
	privacyScanSummaries, privacyScanOutputs, err := k.ExportGenesisPrivacyScanV2(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to export privacy scan index: %w", err)
	}
	globalSequence, err := k.GetPrivacyGlobalSequence(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to export privacy global sequence: %w", err)
	}

	auditConfig, auditConfigured, err := k.GetAuditConfigV1(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to export privacy audit config: %w", err)
	}

	genesis.Commitments = commitments
	genesis.HistoricalRoots = historicalRoots
	genesis.Nullifiers = nullifiers
	if auditConfigured {
		genesis.AuditMasterPubkey = auditConfig.AuditTargetPubkey
		genesis.AuditKeyId = auditConfig.AuditKeyID
		genesis.AuditKeyEpoch = auditConfig.AuditKeyEpoch
	}
	genesis.AssetRegistry = assetRegistry
	genesis.MerkleRootSnapshots = rootSnapshots
	genesis.ReserveBalances = reserveBalances
	genesis.PrivacyEvents = privacyEvents
	genesis.PrivacyScanSummaries = privacyScanSummaries
	genesis.PrivacyScanOutputs = privacyScanOutputs
	genesis.PrivacyGlobalSequence = globalSequence
	validate := genesis.Validate
	if k.AuditRuntimeEnabled() {
		validate = genesis.ValidateAuditV4
	}
	if err := validate(); err != nil {
		return nil, fmt.Errorf("exported privacy genesis state is invalid: %w", err)
	}
	return genesis, nil
}
