package types

import (
	"testing"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/auditfield"
	"github.com/stretchr/testify/require"
)

func TestGenesisV4ExportRetainsAuditManagementState(t *testing.T) {
	identity := validTestCircuitSetIdentity()
	identity.CircuitSetId = AuditFieldCircuitSetID
	for index, circuitID := range RequiredAuditCircuitIdentityOrder {
		identity.Circuits[index].CircuitId = circuitID
	}
	state := DefaultGenesis(identity)
	initialKey := InitialAuditKeyV4{Epoch: 1, KeyID: make([]byte, 32), Suite: auditfield.AuditSuite, PublicKey: make([]byte, 64), PoP: make([]byte, 96)}
	genesis := GenesisStateV4{
		FormatVersion:      4,
		Mode:               "FRESH",
		NetworkNonce:       make([]byte, 32),
		InitialHeight:      1,
		RestartHeight:      11,
		InitialAuditKey:    initialKey,
		CircuitSetIdentity: identity,
		State:              state,
		AssetRegistry:      state.AssetRegistry,
		AuditKeyHistory: []*AuditKeyHistoryV4{{
			Epoch: 1, KeyID: make([]byte, 32), Suite: auditfield.AuditSuite, PublicKey: make([]byte, 64), PoP: make([]byte, 96),
			ActivationHeight: 0, RegisteredHeight: 0,
			Origin: &AuditOriginV4{Kind: 3, Anchor: make([]byte, 32), Height: 0},
		}},
		ActiveAuditEpoch: 1,
		PrivacyHalted:    true,
		TreeCapacity:     1 << 32,
	}
	require.NoError(t, genesis.Validate())

	t.Run("later registration starts at the first live height", func(t *testing.T) {
		candidate := genesis
		candidate.InitialHeight = 5
		first := *genesis.AuditKeyHistory[0]
		first.ActivationHeight, first.RegisteredHeight = 4, 4
		origin := *first.Origin
		origin.Height = 4
		first.Origin = &origin
		second := first
		second.Epoch = 2
		second.KeyID = make([]byte, 32)
		second.KeyID[0] = 1
		second.ActivationHeight = 9
		second.Origin = &AuditOriginV4{Kind: 1, Anchor: make([]byte, 32), Height: 4}
		candidate.AuditKeyHistory = []*AuditKeyHistoryV4{&first, &second}
		candidate.ActiveAuditEpoch = 2
		require.ErrorContains(t, candidate.Validate(), "registration height or origin for audit epoch 2")
		second.RegisteredHeight, second.Origin.Height = 5, 5
		require.NoError(t, candidate.Validate())
	})

	fresh := genesis
	fresh.State, fresh.RestartHeight = nil, 0
	require.ErrorContains(t, fresh.Validate(), "exported audit management state")
	fresh.AuditKeyHistory, fresh.ActiveAuditEpoch = nil, 0
	require.NoError(t, fresh.Validate(), "fresh genesis still supports setting the halt flag")
	fresh.InitialAuditKey.Epoch = 2
	require.ErrorContains(t, fresh.Validate(), "invalid initial audit key")

	genesis.InitialAuditKey.Suite = 2
	require.Error(t, genesis.Validate())
	genesis.InitialAuditKey.Suite = auditfield.AuditSuite
	genesis.AuditKeyHistory[0].Suite = 2
	require.Error(t, genesis.Validate())
	genesis.AuditKeyHistory[0].Suite = auditfield.AuditSuite

	genesis.RestartHeight = 0
	require.ErrorContains(t, genesis.Validate(), "restart height")
}

func TestAuditV4ProjectionValidationKeepsLegacyStrict(t *testing.T) {
	identity := validTestCircuitSetIdentity()
	identity.CircuitSetId = AuditFieldCircuitSetID
	for i, id := range RequiredAuditCircuitIdentityOrder {
		identity.Circuits[i].CircuitId = id
	}
	gs := DefaultGenesis(identity)
	require.NoError(t, gs.ValidateAuditV4())
	gs.PrivacyGlobalSequence = 1
	require.ErrorContains(t, gs.ValidateAuditV4(), "privacy_global_sequence")
	require.NoError(t, gs.Validate())
	commitment := make([]byte, 32)
	commitment[31] = 1
	gs.Commitments = [][]byte{commitment}
	gs.MerkleRootSnapshots = []*MerkleRootSnapshotV1{{Root: commitment, LeafCount: 1, Height: 3}}
	gs.PrivacyGlobalSequence = 1
	gs.PrivacyScanSummaries = []*PrivacyScanSummaryV2{{Height: 3, GlobalSequence: 1, EventType: EventTypeDeposit, OutputCount: 1, CircuitSetId: AuditFieldCircuitSetID, PayloadVersion: FixedPayloadVersionV1, ScanSchemaVersion: PrivacyScanSchemaVersionV2}}
	gs.PrivacyScanOutputs = []*PrivacyScanOutputV2{{Height: 3, GlobalSequence: 1, EventType: EventTypeDeposit, CircuitSetId: AuditFieldCircuitSetID, PayloadVersion: FixedPayloadVersionV1, ScanSchemaVersion: PrivacyScanSchemaVersionV2, Commitment: commitment, LeafIndexFound: true}}
	require.ErrorContains(t, gs.ValidateAuditV4(), "reserve_balances missing")
	gs.AssetRegistry = append(gs.AssetRegistry, defaultAssetRegistryEntryV1("uother"))
	gs.ReserveBalances = []*ReserveBalanceV1{{CanonicalDenom: "uclair", TotalDeposited: "0", TotalWithdrawn: "0"}}
	require.NoError(t, gs.ValidateAuditV4())
	require.ErrorContains(t, gs.Validate(), "matching privacy event is missing")
	gs.PrivacyEvents = []*PrivacyEventRecordV1{{Height: 3, GlobalSequence: 1, EventType: EventTypeDeposit}}
	require.NoError(t, gs.Validate())
	require.ErrorContains(t, gs.ValidateAuditV4(), "privacy_events must be empty")
	gs.PrivacyEvents = nil
	gs.Nullifiers = [][]byte{auditfield.Field32FromUint64(2).Bytes()}
	withdraw := &PrivacyScanSummaryV2{Height: 4, GlobalSequence: 2, EventType: EventTypeWithdraw, Nullifiers: gs.Nullifiers, CircuitSetId: AuditFieldCircuitSetID, PayloadVersion: FixedPayloadVersionV1, ScanSchemaVersion: PrivacyScanSchemaVersionV2}
	gs.PrivacyScanSummaries = append(gs.PrivacyScanSummaries, withdraw)
	gs.PrivacyGlobalSequence = 2
	gs.ReserveBalances[0].TotalDeposited, gs.ReserveBalances[0].TotalWithdrawn = "7", "7"
	require.NoError(t, gs.ValidateAuditV4())
	t.Run("snapshot heights follow leaf order", func(t *testing.T) {
		var candidate GenesisState
		require.NoError(t, candidate.Unmarshal(mustGenesisBytes(t, gs)))
		second := *candidate.PrivacyScanOutputs[0]
		second.Height, second.GlobalSequence, second.LeafIndex = 5, 3, 1
		second.Commitment = auditfield.Field32FromUint64(3).Bytes()
		summary := *candidate.PrivacyScanSummaries[0]
		summary.Height, summary.GlobalSequence = second.Height, second.GlobalSequence
		candidate.PrivacyGlobalSequence = summary.GlobalSequence
		candidate.PrivacyScanSummaries = append(candidate.PrivacyScanSummaries, &summary)
		candidate.PrivacyScanOutputs = append(candidate.PrivacyScanOutputs, &second)
		candidate.Commitments = append(candidate.Commitments, second.Commitment)
		// Root sort order is the reverse of insertion order for this fixture.
		candidate.MerkleRootSnapshots = []*MerkleRootSnapshotV1{
			{Root: commitment, LeafCount: 2, Height: second.Height},
			{Root: second.Commitment, LeafCount: 1, Height: gs.PrivacyScanOutputs[0].Height},
		}
		require.NoError(t, candidate.ValidateAuditV4())
		candidate.MerkleRootSnapshots[0].Height--
		require.ErrorContains(t, candidate.ValidateAuditV4(), "height differs from scan output")
		candidate.MerkleRootSnapshots[0].Height++
		candidate.Commitments[0], candidate.Commitments[1] = candidate.Commitments[1], candidate.Commitments[0]
		candidate.PrivacyScanOutputs[0].LeafIndex, second.LeafIndex = 1, 0
		require.ErrorContains(t, candidate.ValidateAuditV4(), "append order")
	})
	for _, mutate := range []func(*GenesisState){
		func(g *GenesisState) {
			g.PrivacyScanSummaries = g.PrivacyScanSummaries[1:]
			g.PrivacyScanOutputs = nil
		},
		func(g *GenesisState) {
			second := *g.PrivacyScanOutputs[0]
			second.OutputIndex = 1
			g.PrivacyScanOutputs = append(g.PrivacyScanOutputs, &second)
			g.PrivacyScanSummaries[0].OutputCount++
		},
		func(g *GenesisState) { g.Nullifiers = nil },
		func(g *GenesisState) { g.PrivacyScanSummaries = g.PrivacyScanSummaries[:1] },
		func(g *GenesisState) {
			repeated := *withdraw
			repeated.GlobalSequence = 3
			g.PrivacyScanSummaries = append(g.PrivacyScanSummaries, &repeated)
			g.PrivacyGlobalSequence = 3
		},
		func(g *GenesisState) { g.PrivacyGlobalSequence = 0 },
		func(g *GenesisState) { g.PrivacyGlobalSequence++ },
		func(g *GenesisState) {
			g.PrivacyScanSummaries[1].GlobalSequence++
			g.PrivacyGlobalSequence++
		},
		func(g *GenesisState) { g.PrivacyScanOutputs[0].LeafIndex = 1 },
		func(g *GenesisState) { g.PrivacyScanOutputs[0].OutputIndex = 1 },
		func(g *GenesisState) { g.PrivacyScanOutputs[0].EventType = EventTypeWithdraw },
		func(g *GenesisState) { g.PrivacyScanOutputs = nil },
		func(g *GenesisState) {
			g.PrivacyScanSummaries = append(g.PrivacyScanSummaries, g.PrivacyScanSummaries[0])
		},
		func(g *GenesisState) { g.CircuitSetIdentity = validTestCircuitSetIdentity() },
	} {
		var candidate GenesisState
		require.NoError(t, candidate.Unmarshal(mustGenesisBytes(t, gs)))
		mutate(&candidate)
		require.Error(t, candidate.ValidateAuditV4())
	}
}

func mustGenesisBytes(t *testing.T, gs *GenesisState) []byte {
	t.Helper()
	b, err := gs.Marshal()
	require.NoError(t, err)
	return b
}
