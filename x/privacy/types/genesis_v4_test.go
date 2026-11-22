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

	fresh := genesis
	fresh.State, fresh.RestartHeight = nil, 0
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
	commitment := make([]byte, 32)
	commitment[31] = 1
	gs.Commitments = [][]byte{commitment}
	gs.MerkleRootSnapshots = []*MerkleRootSnapshotV1{{Root: commitment, LeafCount: 1, Height: 3}}
	gs.PrivacyGlobalSequence = 1
	gs.PrivacyScanSummaries = []*PrivacyScanSummaryV2{{Height: 3, GlobalSequence: 1, EventType: EventTypeDeposit, OutputCount: 1, CircuitSetId: AuditFieldCircuitSetID, PayloadVersion: FixedPayloadVersionV1, ScanSchemaVersion: PrivacyScanSchemaVersionV2}}
	gs.PrivacyScanOutputs = []*PrivacyScanOutputV2{{Height: 3, GlobalSequence: 1, EventType: EventTypeDeposit, CircuitSetId: AuditFieldCircuitSetID, PayloadVersion: FixedPayloadVersionV1, ScanSchemaVersion: PrivacyScanSchemaVersionV2, Commitment: commitment, LeafIndexFound: true}}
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
	require.NoError(t, gs.ValidateAuditV4())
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
