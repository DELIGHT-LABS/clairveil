package audit

import "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/internal/auditcore"

type KeyOrigin = auditcore.KeyOrigin
type KeyRecord = auditcore.KeyRecord

// ParseKeyRecord verifies the canonical V2 key record, KeyID and PoP.
func ParseKeyRecord(raw []byte, network [32]byte, initialHeight uint64) (KeyRecord, error) {
	return auditcore.ParseKeyRecord(raw, network, initialHeight)
}
