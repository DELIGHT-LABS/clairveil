package types

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/auditfield"
)

// ReserveRestoreCheckpoint hashes the validated, denom-sorted reserve rows
// and asset registry, bound to their source network and snapshot height.
// The caller must obtain the expected digest independently of the candidate.
func (g GenesisStateV4) ReserveRestoreCheckpoint(chainID string) ([32]byte, error) {
	if g.State == nil || g.RestartHeight == 0 {
		return [32]byte{}, fmt.Errorf("reserve checkpoint requires an exported privacy state")
	}
	if len(g.NetworkNonce) != 32 {
		return [32]byte{}, fmt.Errorf("reserve checkpoint requires a 32-byte network nonce")
	}
	network, err := auditfield.NetworkDigest(chainID, [32]byte(g.NetworkNonce))
	if err != nil {
		return [32]byte{}, err
	}
	// Use explicit fields and slice order so file whitespace, key ordering
	// and omitted versus empty source arrays do not change the digest.
	projection := struct {
		Domain        string                  `json:"domain"`
		Network       [32]byte                `json:"network"`
		InitialHeight uint64                  `json:"initial_height"`
		RestartHeight uint64                  `json:"restart_height"`
		Assets        []*AssetRegistryEntryV1 `json:"assets,omitempty"`
		Reserves      []*ReserveBalanceV1     `json:"reserves,omitempty"`
	}{
		Domain:        "clairveil/v4/reserve-restore/checkpoint/v1",
		Network:       network,
		InitialHeight: g.InitialHeight,
		RestartHeight: g.RestartHeight,
		Assets:        g.AssetRegistry,
		Reserves:      g.State.ReserveBalances,
	}
	raw, err := json.Marshal(projection)
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(raw), nil
}

// ValidateReserveRestore applies the restore policy after Validate has checked
// row uniqueness, denomination registration and matching asset registries.
func (g GenesisStateV4) ValidateReserveRestore(chainID string, trustedCheckpoint []byte) error {
	if g.State == nil {
		return nil
	}
	if len(trustedCheckpoint) != 0 {
		checkpoint, err := g.ReserveRestoreCheckpoint(chainID)
		if err != nil {
			return err
		}
		if !bytes.Equal(trustedCheckpoint, checkpoint[:]) {
			return fmt.Errorf("privacy reserve restore checkpoint does not match the trusted source")
		}
		return nil
	}
	if len(g.State.ReserveBalances) != len(g.AssetRegistry) {
		return fmt.Errorf("privacy reserve rows must cover every registered denom. A legacy sparse export requires a trusted reserve restore checkpoint")
	}
	return nil
}
