package wallet

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/internal/auditcore"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/localprover"
	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/auditfield"
)

// ChainState holds authenticated V2 AuditConfiguration, AuditKeySchedule
// and AuditKey responses queried at the same height. Keep the three returned
// heights separate so a provider that ignored height pinning is detected.
type ChainState struct {
	NetworkNonce, CircuitIdentity []byte
	InitialHeight                 uint64
	ConfigurationHeight           int64
	ActiveEpoch                   uint64
	Halted                        bool
	ScheduleHeight                int64
	KeyRecord                     []byte
	KeyHeight                     int64
}

// SHA-256 of the v0.6.1 keeper's exact CircuitSetIdentity.Marshal() bytes.
// wallet-verify compares this pin to the original registry and VK set.
const circuitIdentitySHA256 = "eb58020ebc1df1be81649528dffd8302d9c8d16a6b8af704de23a1bea641cb18"

// ActiveSnapshot validates the release identity, schedule and key possession
// proof. Authentication of chainID and the state queries is the caller's job.
// A valid proof of possession alone cannot authenticate a chain.
func ActiveSnapshot(chainID string, state ChainState) (Snapshot, error) {
	h := state.ConfigurationHeight
	if h <= 0 || state.InitialHeight == 0 || uint64(h) < state.InitialHeight || state.ScheduleHeight != h || state.KeyHeight != h ||
		state.ActiveEpoch == 0 || state.Halted || len(state.NetworkNonce) != 32 {
		return Snapshot{}, errors.New("inconsistent or halted audit state")
	}
	id := sha256.Sum256(state.CircuitIdentity)
	if hex.EncodeToString(id[:]) != circuitIdentitySHA256 {
		return Snapshot{}, errors.New("unexpected circuit identity")
	}
	network, err := auditfield.NetworkDigest(chainID, [32]byte(state.NetworkNonce))
	if err != nil {
		return Snapshot{}, err
	}
	record, err := auditcore.ParseKeyRecord(state.KeyRecord, network, state.InitialHeight)
	if err != nil {
		return Snapshot{}, err
	}
	if record.Epoch != state.ActiveEpoch || record.ActivationHeight > uint64(h) {
		return Snapshot{}, errors.New("audit key is not active")
	}
	return record.Snapshot(network, h, localprover.ManifestHash())
}
