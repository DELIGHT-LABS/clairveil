package types

import (
	"bytes"
	"encoding/hex"
	"fmt"

	"github.com/DELIGHT-LABS/clairveil/internal/strictjson"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/auditfield"
)

type InitialAuditKeyV4 struct {
	Epoch     uint64 `json:"epoch"`
	KeyID     []byte `json:"key_id"`
	Suite     uint16 `json:"suite"`
	PublicKey []byte `json:"public_key"`
	PoP       []byte `json:"pop"`
}

// AuditOriginV4 retains provenance for governance-managed audit-key state.
// It is deliberately separate from privacy transaction provenance, which is
// represented only by the privacy scan and event indexes.
type AuditOriginV4 struct {
	Kind   uint8  `json:"kind"`
	Anchor []byte `json:"anchor"`
	Height uint64 `json:"height"`
}

type AuditKeyHistoryV4 struct {
	Epoch            uint64         `json:"epoch"`
	KeyID            []byte         `json:"key_id"`
	Suite            uint16         `json:"suite"`
	PublicKey        []byte         `json:"public_key"`
	PoP              []byte         `json:"pop"`
	ActivationHeight uint64         `json:"activation_height"`
	RegisteredHeight uint64         `json:"registered_height"`
	Origin           *AuditOriginV4 `json:"origin"`
}

type AuditKeyActivationV4 struct {
	Epoch            uint64 `json:"epoch"`
	ActivationHeight uint64 `json:"activation_height"`
}

type AuditKeyCancellationV4 struct {
	Epoch           uint64         `json:"epoch"`
	Origin          *AuditOriginV4 `json:"origin"`
	CancelledHeight uint64         `json:"cancelled_height"`
}

type GenesisStateV4 struct {
	FormatVersion      uint32                    `json:"format_version"`
	Mode               string                    `json:"mode"`
	NetworkNonce       []byte                    `json:"network_nonce32"`
	InitialHeight      uint64                    `json:"initial_height"`
	RestartHeight      uint64                    `json:"restart_height,omitempty"`
	InitialAuditKey    InitialAuditKeyV4         `json:"initial_audit_key"`
	CircuitSetIdentity *CircuitSetIdentity       `json:"circuit_set_identity"`
	State              *GenesisState             `json:"state,omitempty"`
	AssetRegistry      []*AssetRegistryEntryV1   `json:"asset_registry"`
	AuditKeyHistory    []*AuditKeyHistoryV4      `json:"audit_key_history,omitempty"`
	ActiveAuditEpoch   uint64                    `json:"active_audit_epoch,omitempty"`
	PendingAuditKey    *AuditKeyActivationV4     `json:"pending_audit_key,omitempty"`
	AuditCancellations []*AuditKeyCancellationV4 `json:"audit_cancellations,omitempty"`
	PrivacyHalted      bool                      `json:"privacy_halted"`
	TreeCapacity       uint64                    `json:"tree_capacity"`
}

func ParseFreshGenesisV4(data []byte) (GenesisStateV4, error) {
	var g GenesisStateV4
	if err := strictjson.Decode(data, &g); err != nil {
		return g, err
	}
	return g, g.Validate()
}

func (g GenesisStateV4) Validate() error {
	if g.FormatVersion != 4 || g.Mode != "FRESH" || len(g.NetworkNonce) != 32 || g.InitialHeight == 0 || g.InitialHeight > 1<<63-1 || g.TreeCapacity != 1<<32 {
		return fmt.Errorf("invalid FRESH genesis identity/mode/capacity")
	}
	if err := ValidateAuditCircuitSetIdentity(g.CircuitSetIdentity); err != nil {
		return fmt.Errorf("invalid FRESH circuit identity: %w", err)
	}
	if g.State != nil {
		if g.RestartHeight == 0 {
			return fmt.Errorf("FRESH exported restart height is required")
		}
		if err := g.State.ValidateAuditV4(); err != nil {
			return fmt.Errorf("invalid FRESH privacy state: %w", err)
		}
		encoded, _ := g.CircuitSetIdentity.Marshal()
		stateIdentity, _ := g.State.CircuitSetIdentity.Marshal()
		if string(encoded) != string(stateIdentity) {
			return fmt.Errorf("FRESH privacy state circuit identity differs from audit identity")
		}
		if err := validateGenesisAssetRegistryV1(g.AssetRegistry); err != nil {
			return fmt.Errorf("FRESH audit asset registry: %w", err)
		}
		if err := validateGenesisAssetRegistryV1(g.State.AssetRegistry); err != nil {
			return fmt.Errorf("FRESH exported asset registry: %w", err)
		}
		if !sameGenesisAssetRegistry(g.AssetRegistry, g.State.AssetRegistry) {
			return fmt.Errorf("FRESH exported asset registry differs from audit asset registry")
		}
		if err := g.ValidateAuditManagementState(); err != nil {
			return err
		}
		if err := g.validateScanAuditKeys(); err != nil {
			return err
		}
	}
	if g.State == nil {
		if g.RestartHeight != 0 {
			return fmt.Errorf("FRESH initial genesis must not set restart height")
		}
		if len(g.AuditKeyHistory) != 0 || g.ActiveAuditEpoch != 0 || g.PendingAuditKey != nil || len(g.AuditCancellations) != 0 {
			return fmt.Errorf("FRESH initial genesis cannot set exported audit management state")
		}
	}
	key := g.InitialAuditKey
	if key.Epoch != 1 || key.Suite != auditfield.AuditSuite || len(key.KeyID) != 32 || len(key.PublicKey) != 64 || len(key.PoP) != 96 {
		return fmt.Errorf("invalid initial audit key")
	}
	return validateGenesisAssetRegistryV1(g.AssetRegistry)
}

// Scan summaries and activated keys are each in chronological order after validation.
func (g GenesisStateV4) validateScanAuditKeys() error {
	if len(g.State.PrivacyScanSummaries) == 0 {
		return nil
	}
	cancelled := make(map[uint64]bool, len(g.AuditCancellations))
	for _, c := range g.AuditCancellations {
		cancelled[c.Epoch] = true
	}
	active := g.AuditKeyHistory[0]
	keyID := hex.EncodeToString(active.KeyID)
	later := g.AuditKeyHistory[1:g.ActiveAuditEpoch]
	for i, summary := range g.State.PrivacyScanSummaries {
		height := uint64(summary.Height)
		if height < g.InitialHeight || height >= g.RestartHeight {
			return fmt.Errorf("privacy_scan_summaries[%d]: height outside exported chain history", i)
		}
		for len(later) > 0 {
			key := later[0]
			if !cancelled[key.Epoch] {
				if key.ActivationHeight > height {
					break
				}
				active = key
				keyID = hex.EncodeToString(key.KeyID)
			}
			later = later[1:]
		}
		if summary.AuditKeyEpoch != active.Epoch || summary.AuditKeyId != keyID || !bytes.Equal(summary.AuditTargetPubkey, active.PublicKey) {
			return fmt.Errorf("privacy_scan_summaries[%d]: audit key does not match active epoch %d at height %d", i, active.Epoch, height)
		}
	}
	return nil
}

// ValidateAuditManagementState checks the epoch history at the boundary before RestartHeight.
func (g GenesisStateV4) ValidateAuditManagementState() error {
	if len(g.AuditKeyHistory) == 0 || g.ActiveAuditEpoch == 0 {
		return fmt.Errorf("FRESH exported audit key history and active epoch are required")
	}
	lastEpoch := uint64(len(g.AuditKeyHistory))
	cancelled := make(map[uint64]uint64, len(g.AuditCancellations))
	for _, cancellation := range g.AuditCancellations {
		if cancellation == nil || cancellation.Epoch <= 1 || cancellation.Epoch > lastEpoch || cancellation.Origin == nil || cancellation.Origin.Kind < 1 || cancellation.Origin.Kind > 2 || len(cancellation.Origin.Anchor) != 32 || cancellation.Origin.Height != cancellation.CancelledHeight {
			return fmt.Errorf("invalid exported audit cancellation")
		}
		if _, exists := cancelled[cancellation.Epoch]; exists {
			return fmt.Errorf("duplicate exported audit cancellation")
		}
		if g.PendingAuditKey != nil && g.PendingAuditKey.Epoch == cancellation.Epoch {
			return fmt.Errorf("exported pending audit key epoch %d is already cancelled", cancellation.Epoch)
		}
		cancelled[cancellation.Epoch] = cancellation.CancelledHeight
	}
	pending := g.PendingAuditKey
	if pending != nil && pending.Epoch != lastEpoch {
		return fmt.Errorf("invalid exported pending audit activation")
	}
	// The snapshot ends before the first BeginBlock at RestartHeight.
	seenIDs := make(map[[32]byte]struct{}, len(g.AuditKeyHistory))
	var activeEpoch, resolvedHeight uint64
	for i, key := range g.AuditKeyHistory {
		if key == nil || key.Epoch != uint64(i)+1 || key.Suite != auditfield.AuditSuite || len(key.KeyID) != 32 || len(key.PublicKey) != 64 || len(key.PoP) != 96 || key.Origin == nil || key.Origin.Kind < 1 || key.Origin.Kind > 3 || len(key.Origin.Anchor) != 32 || key.Origin.Height != key.RegisteredHeight {
			return fmt.Errorf("invalid exported audit key history")
		}
		id := [32]byte(key.KeyID)
		if _, exists := seenIDs[id]; exists {
			return fmt.Errorf("audit key ID cannot be reused at epoch %d", key.Epoch)
		}
		seenIDs[id] = struct{}{}
		if key.Epoch == 1 && (g.InitialHeight == 0 || key.Origin.Kind != 3 || key.RegisteredHeight != g.InitialHeight-1 || key.ActivationHeight != key.RegisteredHeight) {
			return fmt.Errorf("invalid genesis registration for audit epoch 1")
		}
		if key.Epoch > 1 && (key.Origin.Kind == 3 || key.RegisteredHeight < g.InitialHeight || key.ActivationHeight <= key.RegisteredHeight) {
			return fmt.Errorf("invalid registration height or origin for audit epoch %d", key.Epoch)
		}
		if key.RegisteredHeight < resolvedHeight || key.RegisteredHeight >= g.RestartHeight {
			return fmt.Errorf("invalid registration height for audit epoch %d", key.Epoch)
		}
		if height, ok := cancelled[key.Epoch]; ok {
			if height < key.RegisteredHeight || height >= key.ActivationHeight || height >= g.RestartHeight {
				return fmt.Errorf("invalid cancellation height for audit epoch %d", key.Epoch)
			}
			resolvedHeight = height
			continue
		}
		if pending != nil && pending.Epoch == key.Epoch {
			if key.ActivationHeight != pending.ActivationHeight || key.ActivationHeight < g.RestartHeight {
				return fmt.Errorf("invalid exported pending audit activation")
			}
			continue
		}
		if key.ActivationHeight >= g.RestartHeight {
			return fmt.Errorf("missing pending audit activation for epoch %d", key.Epoch)
		}
		activeEpoch = key.Epoch
		resolvedHeight = key.ActivationHeight
	}
	if activeEpoch != g.ActiveAuditEpoch {
		return fmt.Errorf("exported active audit epoch %d does not match history (expected %d)", g.ActiveAuditEpoch, activeEpoch)
	}
	return nil
}

func sameGenesisAssetRegistry(left, right []*AssetRegistryEntryV1) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] == nil || right[i] == nil || left[i].CanonicalDenom != right[i].CanonicalDenom || string(left[i].AssetId) != string(right[i].AssetId) {
			return false
		}
	}
	return true
}
