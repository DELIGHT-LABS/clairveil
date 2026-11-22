package types

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"

	"github.com/consensys/gnark-crypto/ecc/bn254/fr"
	sdk "github.com/cosmos/cosmos-sdk/types"

	clairveiltypes "github.com/DELIGHT-LABS/clairveil/types"
)

const genesisFieldElementByteSize = 32

const (
	CircuitSetIdentitySchemaVersion        = "v1"
	CircuitCurveBN254                      = "BN254"
	DefaultAuditKeyIDV1                    = "master"
	DefaultAuditKeyEpochV1          uint64 = 1
)

// AuditConfigV1 is the exact chain-level audit disclosure identity. The
// all-zero value means that audit disclosure is not configured; otherwise all
// fields must be present and canonical.
type AuditConfigV1 struct {
	AuditKeyID        string
	AuditKeyEpoch     uint64
	AuditTargetPubkey []byte
}

var RequiredCircuitIdentityOrder = []string{"deposit", "spend", "joinsplit", "batch-joinsplit-16x32-v1"}
var RequiredAuditCircuitIdentityOrder = []string{"deposit-audit-field-u128-v1", "spend-audit-field-u128-v1", "joinsplit-2x2-audit-field-u128-v1", "batch-joinsplit-16x32-audit-field-u128-v1"}

// DefaultGenesis returns the default genesis state for a specific circuit set.
func DefaultGenesis(identity *CircuitSetIdentity) *GenesisState {
	if identity == nil {
		panic("default privacy genesis requires circuit set identity")
	}
	return &GenesisState{
		Commitments:        [][]byte{},
		HistoricalRoots:    [][]byte{},
		Nullifiers:         [][]byte{},
		CircuitSetIdentity: CloneCircuitSetIdentity(identity),
		AssetRegistry: []*AssetRegistryEntryV1{
			defaultAssetRegistryEntryV1(clairveiltypes.DefaultDenom),
		},
		PrivacyEvents:        []*PrivacyEventRecordV1{},
		PrivacyScanSummaries: []*PrivacyScanSummaryV2{},
		PrivacyScanOutputs:   []*PrivacyScanOutputV2{},
		MerkleRootSnapshots:  []*MerkleRootSnapshotV1{},
		ReserveBalances:      []*ReserveBalanceV1{},
		StateVersion:         PrivacyStateVersionV2,
	}
}

// Validate performs basic genesis state validation returning an error upon any failure.
func (gs GenesisState) Validate() error {
	return gs.validate(false)
}

// ValidateAuditV4 validates the projection-only state used by the V4 audit
// runtime. The legacy entry point always retains its event/summary contract.
func (gs GenesisState) ValidateAuditV4() error {
	return gs.validate(true)
}

func (gs GenesisState) validate(auditV4 bool) error {
	if auditV4 && len(gs.PrivacyEvents) != 0 {
		return fmt.Errorf("audit V4 privacy_events must be empty")
	}
	if gs.StateVersion != PrivacyStateVersionV2 {
		return fmt.Errorf("state_version must be %d; legacy/mixed privacy state requires a fresh reset", PrivacyStateVersionV2)
	}
	for i, commitment := range gs.Commitments {
		if err := validateGenesisFieldElementBytes(commitment); err != nil {
			return fmt.Errorf("commitments[%d]: %w", i, err)
		}
		if isZeroGenesisField(commitment) {
			return fmt.Errorf("commitments[%d]: active commitment must not be zero", i)
		}
	}
	if err := ValidateDistinctCanonicalFieldElements("commitment", gs.Commitments); err != nil {
		return fmt.Errorf("commitments: %w", err)
	}

	for i, root := range gs.HistoricalRoots {
		if err := validateGenesisFieldElementBytes(root); err != nil {
			return fmt.Errorf("historical_roots[%d]: %w", i, err)
		}
	}
	if err := ValidateDistinctCanonicalFieldElements("historical root", gs.HistoricalRoots); err != nil {
		return fmt.Errorf("historical_roots: %w", err)
	}

	for i, nullifier := range gs.Nullifiers {
		if err := validateGenesisFieldElementBytes(nullifier); err != nil {
			return fmt.Errorf("nullifiers[%d]: %w", i, err)
		}
		if isZeroGenesisField(nullifier) {
			return fmt.Errorf("nullifiers[%d]: active nullifier must not be zero", i)
		}
	}
	if err := ValidateDistinctCanonicalFieldElements("nullifier", gs.Nullifiers); err != nil {
		return fmt.Errorf("nullifiers: %w", err)
	}

	if err := ValidateAuditConfigV1(AuditConfigV1{
		AuditKeyID:        gs.AuditKeyId,
		AuditKeyEpoch:     gs.AuditKeyEpoch,
		AuditTargetPubkey: gs.AuditMasterPubkey,
	}); err != nil {
		return err
	}
	if gs.CircuitSetIdentity == nil {
		return fmt.Errorf("circuit_set_identity: is required")
	}
	validateIdentity := ValidateCircuitSetIdentity
	if auditV4 || gs.CircuitSetIdentity.CircuitSetId == AuditFieldCircuitSetID {
		validateIdentity = ValidateAuditCircuitSetIdentity
	}
	if err := validateIdentity(gs.CircuitSetIdentity); err != nil {
		return fmt.Errorf("circuit_set_identity: %w", err)
	}
	if err := validateGenesisAssetRegistryV1(gs.AssetRegistry); err != nil {
		return fmt.Errorf("asset_registry: %w", err)
	}
	if err := validateGenesisPrivacyIndexV2(gs, auditV4); err != nil {
		return err
	}
	if err := validateGenesisRootSnapshotsV1(gs.MerkleRootSnapshots, uint64(len(gs.Commitments))); err != nil {
		return fmt.Errorf("merkle_root_snapshots: %w", err)
	}
	if auditV4 {
		// The validated scan outputs are in leaf append order; snapshots are root-sorted.
		for i, snapshot := range gs.MerkleRootSnapshots {
			if snapshot.Height != gs.PrivacyScanOutputs[snapshot.LeafCount-1].Height {
				return fmt.Errorf("merkle_root_snapshots[%d]: height differs from scan output for leaf %d", i, snapshot.LeafCount-1)
			}
		}
	}
	if err := validateGenesisReserveBalancesV1(gs.ReserveBalances, gs.AssetRegistry); err != nil {
		return fmt.Errorf("reserve_balances: %w", err)
	}

	return nil
}

// ValidateAuditConfigV1 accepts exactly an all-zero configuration or a fully
// populated canonical audit identity.
func ValidateAuditConfigV1(config AuditConfigV1) error {
	hasID := config.AuditKeyID != ""
	hasEpoch := config.AuditKeyEpoch != 0
	hasTarget := len(config.AuditTargetPubkey) != 0
	if !hasID && !hasEpoch && !hasTarget {
		return nil
	}
	if !hasID || !hasEpoch || !hasTarget {
		return fmt.Errorf("audit config must be all-zero or include audit_key_id, positive audit_key_epoch, and audit_master_pubkey")
	}
	if err := ValidateAuditKeyIDV1(config.AuditKeyID); err != nil {
		return fmt.Errorf("audit_key_id: %w", err)
	}
	if _, err := decodePublicKey(config.AuditTargetPubkey); err != nil {
		return fmt.Errorf("audit_master_pubkey: %w", err)
	}
	return nil
}

func defaultAssetRegistryEntryV1(canonicalDenom string) *AssetRegistryEntryV1 {
	assetID := make([]byte, genesisFieldElementByteSize)
	ComputeAssetIDV1(canonicalDenom).FillBytes(assetID)
	return &AssetRegistryEntryV1{CanonicalDenom: canonicalDenom, AssetId: assetID}
}

func isZeroGenesisField(value []byte) bool {
	return bytes.Equal(value, make([]byte, genesisFieldElementByteSize))
}

func validateGenesisAssetRegistryV1(entries []*AssetRegistryEntryV1) error {
	seenDenoms := make(map[string]struct{}, len(entries))
	seenIDs := make(map[string]string, len(entries))
	previousDenom := ""
	for i, entry := range entries {
		if entry == nil {
			return fmt.Errorf("entry %d is nil", i)
		}
		if entry.CanonicalDenom != strings.TrimSpace(entry.CanonicalDenom) {
			return fmt.Errorf("entry %d denom has surrounding whitespace", i)
		}
		if err := sdk.ValidateDenom(entry.CanonicalDenom); err != nil {
			return fmt.Errorf("entry %d denom is invalid: %w", i, err)
		}
		if i > 0 && entry.CanonicalDenom <= previousDenom {
			return fmt.Errorf("entries must be strictly sorted by canonical denom")
		}
		previousDenom = entry.CanonicalDenom
		if err := validateGenesisFieldElementBytes(entry.AssetId); err != nil {
			return fmt.Errorf("entry %d asset_id: %w", i, err)
		}
		expected := defaultAssetRegistryEntryV1(entry.CanonicalDenom).AssetId
		if !bytes.Equal(expected, entry.AssetId) {
			return fmt.Errorf("entry %d asset_id does not match canonical denom", i)
		}
		if _, exists := seenDenoms[entry.CanonicalDenom]; exists {
			return fmt.Errorf("entry %d duplicates denom", i)
		}
		seenDenoms[entry.CanonicalDenom] = struct{}{}
		if otherDenom, exists := seenIDs[string(entry.AssetId)]; exists {
			return fmt.Errorf("entry %d asset_id collides with denom %q", i, otherDenom)
		}
		seenIDs[string(entry.AssetId)] = entry.CanonicalDenom
	}
	return nil
}

type genesisScanEventKey struct {
	height   int64
	sequence uint64
}

func validateGenesisPrivacyIndexV2(gs GenesisState, auditV4 bool) error {
	maxSequence := uint64(0)
	sequenceHeights := make(map[uint64]int64)
	eventKeys := make(map[genesisScanEventKey]*PrivacyEventRecordV1, len(gs.PrivacyEvents))
	var previousEvent genesisScanEventKey
	for i, event := range gs.PrivacyEvents {
		if event == nil || event.Height < 0 || event.GlobalSequence == 0 || event.EventType == "" || event.EventType != strings.TrimSpace(event.EventType) {
			return fmt.Errorf("privacy_events[%d]: invalid event identity", i)
		}
		if len(event.TxHash) != 0 && len(event.TxHash) != 32 {
			return fmt.Errorf("privacy_events[%d]: tx_hash must be empty or 32 bytes", i)
		}
		key := genesisScanEventKey{height: event.Height, sequence: event.GlobalSequence}
		if i > 0 && !genesisEventKeyLess(previousEvent, key) {
			return fmt.Errorf("privacy_events must be strictly cursor-sorted")
		}
		previousEvent = key
		if _, duplicate := eventKeys[key]; duplicate {
			return fmt.Errorf("privacy_events[%d]: duplicate cursor", i)
		}
		eventKeys[key] = event
		for j, attr := range event.Attributes {
			if attr == nil || attr.Key == "" {
				return fmt.Errorf("privacy_events[%d].attributes[%d]: invalid attribute", i, j)
			}
		}
		if err := registerGenesisGlobalSequence(sequenceHeights, event.GlobalSequence, event.Height); err != nil {
			return fmt.Errorf("privacy_events[%d]: %w", i, err)
		}
		if event.GlobalSequence > maxSequence {
			maxSequence = event.GlobalSequence
		}
	}

	// Each audit spend writes its nullifier and scan summary in the same transaction.
	var unmatchedNullifiers map[[genesisFieldElementByteSize]byte]struct{}
	if auditV4 {
		unmatchedNullifiers = make(map[[genesisFieldElementByteSize]byte]struct{}, len(gs.Nullifiers))
		for _, nullifier := range gs.Nullifiers {
			unmatchedNullifiers[[genesisFieldElementByteSize]byte(nullifier)] = struct{}{}
		}
	}
	summaries := make(map[genesisScanEventKey]*PrivacyScanSummaryV2, len(gs.PrivacyScanSummaries))
	var previousSummary genesisScanEventKey
	for i, summary := range gs.PrivacyScanSummaries {
		if summary == nil || summary.Height < 0 || summary.GlobalSequence == 0 || summary.EventType == "" || summary.EventType != strings.TrimSpace(summary.EventType) {
			return fmt.Errorf("privacy_scan_summaries[%d]: invalid summary identity", i)
		}
		if summary.OutputCount > 32 {
			return fmt.Errorf("privacy_scan_summaries[%d]: output_count exceeds 32", i)
		}
		if (summary.CircuitSetId != ActiveCircuitSetID && summary.CircuitSetId != AuditFieldCircuitSetID) || summary.PayloadVersion != FixedPayloadVersionV1 || summary.ScanSchemaVersion != PrivacyScanSchemaVersionV2 {
			return fmt.Errorf("privacy_scan_summaries[%d]: unsupported version identity", i)
		}
		if auditV4 && summary.CircuitSetId != AuditFieldCircuitSetID {
			return fmt.Errorf("privacy_scan_summaries[%d]: audit V4 circuit set is required", i)
		}
		if auditV4 && summary.GlobalSequence != uint64(i)+1 {
			return fmt.Errorf("privacy_scan_summaries[%d]: expected global sequence %d", i, i+1)
		}
		// Even a zero deposit writes a reserve counter. The scan omits its denom.
		if auditV4 && len(gs.ReserveBalances) == 0 && (summary.EventType == EventTypeDeposit || summary.EventType == EventTypeWithdraw) {
			return fmt.Errorf("reserve_balances missing for %s at privacy_scan_summaries[%d]", summary.EventType, i)
		}
		if len(summary.TxHash) != 0 && len(summary.TxHash) != 32 {
			return fmt.Errorf("privacy_scan_summaries[%d]: tx_hash must be empty or 32 bytes", i)
		}
		if err := ValidateDistinctCanonicalFieldElements("privacy scan nullifier", summary.Nullifiers); err != nil {
			return fmt.Errorf("privacy_scan_summaries[%d]: %w", i, err)
		}
		for j, nullifier := range summary.Nullifiers {
			if isZeroGenesisField(nullifier) {
				return fmt.Errorf("privacy_scan_summaries[%d].nullifiers[%d]: active nullifier must not be zero", i, j)
			}
			if auditV4 {
				key := [genesisFieldElementByteSize]byte(nullifier)
				if _, ok := unmatchedNullifiers[key]; !ok {
					return fmt.Errorf("privacy_scan_summaries[%d].nullifiers[%d]: nullifier absent from spent set or repeated in scan history", i, j)
				}
				delete(unmatchedNullifiers, key)
			}
		}
		key := genesisScanEventKey{height: summary.Height, sequence: summary.GlobalSequence}
		if i > 0 && !genesisEventKeyLess(previousSummary, key) {
			return fmt.Errorf("privacy_scan_summaries must be strictly cursor-sorted")
		}
		previousSummary = key
		if _, duplicate := summaries[key]; duplicate {
			return fmt.Errorf("privacy_scan_summaries[%d]: duplicate cursor", i)
		}
		summaries[key] = summary
		if !auditV4 {
			event, found := eventKeys[key]
			if !found {
				return fmt.Errorf("privacy_scan_summaries[%d]: matching privacy event is missing", i)
			}
			if event.EventType != summary.EventType || !bytes.Equal(event.TxHash, summary.TxHash) {
				return fmt.Errorf("privacy_scan_summaries[%d]: identity does not match privacy event", i)
			}
		}
		if err := registerGenesisGlobalSequence(sequenceHeights, summary.GlobalSequence, summary.Height); err != nil {
			return fmt.Errorf("privacy_scan_summaries[%d]: %w", i, err)
		}
		if summary.GlobalSequence > maxSequence {
			maxSequence = summary.GlobalSequence
		}
	}
	if len(unmatchedNullifiers) != 0 {
		return fmt.Errorf("spent nullifiers missing from privacy_scan_summaries: %d", len(unmatchedNullifiers))
	}
	if !auditV4 && len(summaries) != len(eventKeys) {
		return fmt.Errorf("privacy scan summaries and privacy events must be 1:1")
	}

	commitmentIndices := make(map[string]uint64, len(gs.Commitments))
	for i, commitment := range gs.Commitments {
		commitmentIndices[string(commitment)] = uint64(i)
	}
	outputCounts := make(map[genesisScanEventKey]uint32, len(summaries))
	var previousOutput *PrivacyScanCursorV1
	for i, output := range gs.PrivacyScanOutputs {
		if output == nil || output.Height < 0 || output.GlobalSequence == 0 {
			return fmt.Errorf("privacy_scan_outputs[%d]: invalid cursor", i)
		}
		cursor := &PrivacyScanCursorV1{Height: output.Height, GlobalSequence: output.GlobalSequence, OutputIndex: output.OutputIndex}
		if previousOutput != nil && compareGenesisScanCursor(previousOutput, cursor) >= 0 {
			return fmt.Errorf("privacy_scan_outputs must be strictly cursor-sorted")
		}
		previousOutput = cursor
		key := genesisScanEventKey{height: output.Height, sequence: output.GlobalSequence}
		summary, found := summaries[key]
		if !found {
			return fmt.Errorf("privacy_scan_outputs[%d]: matching summary is missing", i)
		}
		expectedIndex := outputCounts[key]
		if output.OutputIndex != expectedIndex || output.OutputIndex >= summary.OutputCount {
			return fmt.Errorf("privacy_scan_outputs[%d]: output_index is not a contiguous prefix", i)
		}
		outputCounts[key]++
		if output.EventType != summary.EventType || !bytes.Equal(output.TxHash, summary.TxHash) || !bytes.Equal(output.EffectId, summary.EffectId) {
			return fmt.Errorf("privacy_scan_outputs[%d]: identity does not match summary", i)
		}
		if output.CircuitSetId != summary.CircuitSetId || output.PayloadVersion != summary.PayloadVersion || output.ScanSchemaVersion != summary.ScanSchemaVersion {
			return fmt.Errorf("privacy_scan_outputs[%d]: version does not match summary", i)
		}
		if output.AuditKeyId != summary.AuditKeyId || output.AuditKeyEpoch != summary.AuditKeyEpoch || !bytes.Equal(output.AuditTargetPubkey, summary.AuditTargetPubkey) {
			return fmt.Errorf("privacy_scan_outputs[%d]: audit identity does not match summary", i)
		}
		if err := validateGenesisFieldElementBytes(output.Commitment); err != nil || isZeroGenesisField(output.Commitment) {
			return fmt.Errorf("privacy_scan_outputs[%d]: active commitment is invalid", i)
		}
		leafIndex, found := commitmentIndices[string(output.Commitment)]
		if !found || !output.LeafIndexFound || leafIndex != output.LeafIndex {
			return fmt.Errorf("privacy_scan_outputs[%d]: leaf index does not match commitments", i)
		}
		if auditV4 {
			if leafIndex != uint64(i) {
				return fmt.Errorf("privacy_scan_outputs[%d]: leaf index differs from append order", i)
			}
			delete(commitmentIndices, string(output.Commitment))
		}
		if len(output.ViewTag) != 0 && len(output.ViewTag) != 2 {
			return fmt.Errorf("privacy_scan_outputs[%d]: view_tag must be empty or 2 bytes", i)
		}
	}
	if auditV4 && len(commitmentIndices) != 0 {
		return fmt.Errorf("%d commitments missing from privacy_scan_outputs", len(commitmentIndices))
	}
	for key, summary := range summaries {
		if outputCounts[key] != summary.OutputCount {
			return fmt.Errorf("privacy scan summary at %d/%d has incomplete outputs", key.height, key.sequence)
		}
	}
	if gs.PrivacyGlobalSequence < maxSequence {
		return fmt.Errorf("privacy_global_sequence is behind indexed records")
	}
	if auditV4 && gs.PrivacyGlobalSequence != maxSequence {
		return fmt.Errorf("privacy_global_sequence differs from last indexed sequence %d", maxSequence)
	}
	return nil
}

func registerGenesisGlobalSequence(heights map[uint64]int64, sequence uint64, height int64) error {
	if existingHeight, exists := heights[sequence]; exists && existingHeight != height {
		return fmt.Errorf("global sequence %d is reused at another height", sequence)
	}
	heights[sequence] = height
	return nil
}

func genesisEventKeyLess(left, right genesisScanEventKey) bool {
	return left.height < right.height || (left.height == right.height && left.sequence < right.sequence)
}

func compareGenesisScanCursor(left, right *PrivacyScanCursorV1) int {
	if left.Height < right.Height {
		return -1
	}
	if left.Height > right.Height {
		return 1
	}
	if left.GlobalSequence < right.GlobalSequence {
		return -1
	}
	if left.GlobalSequence > right.GlobalSequence {
		return 1
	}
	if left.OutputIndex < right.OutputIndex {
		return -1
	}
	if left.OutputIndex > right.OutputIndex {
		return 1
	}
	return 0
}

func validateGenesisRootSnapshotsV1(snapshots []*MerkleRootSnapshotV1, commitmentCount uint64) error {
	if uint64(len(snapshots)) != commitmentCount {
		return fmt.Errorf("must contain every commitment prefix: got %d want %d", len(snapshots), commitmentCount)
	}
	seenRoots := make(map[string]struct{}, len(snapshots))
	seenCounts := make(map[uint64]struct{}, len(snapshots))
	previousRoot := []byte(nil)
	for i, snapshot := range snapshots {
		if snapshot == nil || snapshot.Height < 0 || snapshot.LeafCount == 0 || snapshot.LeafCount > commitmentCount {
			return fmt.Errorf("snapshot %d has invalid metadata", i)
		}
		if err := validateGenesisFieldElementBytes(snapshot.Root); err != nil {
			return fmt.Errorf("snapshot %d root: %w", i, err)
		}
		if i > 0 && bytes.Compare(previousRoot, snapshot.Root) >= 0 {
			return fmt.Errorf("snapshots must be strictly root-sorted")
		}
		previousRoot = snapshot.Root
		if _, exists := seenRoots[string(snapshot.Root)]; exists {
			return fmt.Errorf("snapshot %d duplicates root", i)
		}
		seenRoots[string(snapshot.Root)] = struct{}{}
		if _, exists := seenCounts[snapshot.LeafCount]; exists {
			return fmt.Errorf("snapshot %d duplicates leaf_count", i)
		}
		seenCounts[snapshot.LeafCount] = struct{}{}
	}
	return nil
}

func validateGenesisReserveBalancesV1(balances []*ReserveBalanceV1, assets []*AssetRegistryEntryV1) error {
	registeredDenoms := make(map[string]struct{}, len(assets))
	for _, asset := range assets {
		if asset != nil {
			registeredDenoms[asset.CanonicalDenom] = struct{}{}
		}
	}
	previousDenom := ""
	for i, balance := range balances {
		if balance == nil || balance.CanonicalDenom != strings.TrimSpace(balance.CanonicalDenom) {
			return fmt.Errorf("balance %d has invalid denom", i)
		}
		if err := sdk.ValidateDenom(balance.CanonicalDenom); err != nil {
			return fmt.Errorf("balance %d denom: %w", i, err)
		}
		if _, registered := registeredDenoms[balance.CanonicalDenom]; !registered {
			return fmt.Errorf("balance %d denom %q is not registered in asset_registry", i, balance.CanonicalDenom)
		}
		if i > 0 && balance.CanonicalDenom <= previousDenom {
			return fmt.Errorf("balances must be strictly denom-sorted")
		}
		previousDenom = balance.CanonicalDenom
		deposited, ok := new(big.Int).SetString(balance.TotalDeposited, 10)
		if !ok || deposited.Sign() < 0 || deposited.String() != balance.TotalDeposited {
			return fmt.Errorf("balance %d total_deposited is invalid", i)
		}
		withdrawn, ok := new(big.Int).SetString(balance.TotalWithdrawn, 10)
		if !ok || withdrawn.Sign() < 0 || withdrawn.String() != balance.TotalWithdrawn {
			return fmt.Errorf("balance %d total_withdrawn is invalid", i)
		}
		liability := new(big.Int).Sub(deposited, withdrawn)
		if liability.Sign() < 0 {
			return fmt.Errorf("balance %d withdrawals exceed deposits", i)
		}
		if liability.BitLen() > 256 {
			return fmt.Errorf("balance %d liability exceeds uint256", i)
		}
	}
	return nil
}

func ValidateCircuitSetIdentity(identity *CircuitSetIdentity) error {
	return validateCircuitSetIdentity(identity, RequiredCircuitIdentityOrder, false)
}

func ValidateAuditCircuitSetIdentity(identity *CircuitSetIdentity) error {
	return validateCircuitSetIdentity(identity, RequiredAuditCircuitIdentityOrder, true)
}

func validateCircuitSetIdentity(identity *CircuitSetIdentity, order []string, auditOnly bool) error {
	if identity == nil {
		return fmt.Errorf("is required")
	}
	if identity.SchemaVersion != CircuitSetIdentitySchemaVersion {
		return fmt.Errorf("schema_version must be %q", CircuitSetIdentitySchemaVersion)
	}
	if (auditOnly && identity.CircuitSetId != AuditFieldCircuitSetID) || (!auditOnly && identity.CircuitSetId != ActiveCircuitSetID && identity.CircuitSetId != AuditFieldCircuitSetID) {
		return fmt.Errorf("unsupported circuit_set_id %q", identity.CircuitSetId)
	}
	if identity.Curve != CircuitCurveBN254 {
		return fmt.Errorf("curve must be %q", CircuitCurveBN254)
	}
	if len(identity.Circuits) != len(order) {
		return fmt.Errorf("must contain exactly %d circuits", len(order))
	}
	for i, expectedID := range order {
		circuit := identity.Circuits[i]
		if circuit == nil {
			return fmt.Errorf("circuits[%d] is required", i)
		}
		if circuit.CircuitId != expectedID {
			return fmt.Errorf("circuits[%d].circuit_id must be %q", i, expectedID)
		}
		if err := validateLowercaseSHA256(circuit.VerifyingKeySha256); err != nil {
			return fmt.Errorf("circuits[%d].verifying_key_sha256: %w", i, err)
		}
		if err := validateLowercaseSHA256(circuit.PublicInputSchemaSha256); err != nil {
			return fmt.Errorf("circuits[%d].public_input_schema_sha256: %w", i, err)
		}
	}
	return nil
}

func CloneCircuitSetIdentity(identity *CircuitSetIdentity) *CircuitSetIdentity {
	if identity == nil {
		return nil
	}
	cloned := &CircuitSetIdentity{
		SchemaVersion: identity.SchemaVersion,
		CircuitSetId:  identity.CircuitSetId,
		Curve:         identity.Curve,
		Circuits:      make([]*CircuitIdentity, len(identity.Circuits)),
	}
	for i, circuit := range identity.Circuits {
		if circuit == nil {
			continue
		}
		copyCircuit := *circuit
		cloned.Circuits[i] = &copyCircuit
	}
	return cloned
}

func validateLowercaseSHA256(value string) error {
	if len(value) != 64 || value != strings.ToLower(value) {
		return fmt.Errorf("must be a lowercase 64-character hex string")
	}
	decoded, err := hex.DecodeString(value)
	if err != nil || len(decoded) != 32 {
		return fmt.Errorf("must be a lowercase 64-character hex string")
	}
	return nil
}

func validateGenesisFieldElementBytes(bz []byte) error {
	if len(bz) != genesisFieldElementByteSize {
		return fmt.Errorf("must be %d bytes", genesisFieldElementByteSize)
	}

	var elem fr.Element
	if err := elem.SetBytesCanonical(bz); err != nil {
		return fmt.Errorf("must be canonical field bytes")
	}

	return nil
}
