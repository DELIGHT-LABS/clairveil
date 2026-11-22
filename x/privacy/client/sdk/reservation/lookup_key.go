package reservation

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
)

func NullifierLookupKey(indexKey []byte, nullifier []byte) (string, error) {
	if len(indexKey) == 0 {
		return "", fmt.Errorf("index key is required")
	}
	if len(nullifier) == 0 {
		return "", fmt.Errorf("nullifier is required")
	}

	mac := hmac.New(sha256.New, indexKey)
	if _, err := mac.Write(nullifier); err != nil {
		return "", err
	}
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func NullifierLookupKeyFromHex(indexKey []byte, nullifierHex string) (string, error) {
	nullifier, err := hex.DecodeString(nullifierHex)
	if err != nil {
		return "", fmt.Errorf("nullifier must be hex: %w", err)
	}
	return NullifierLookupKey(indexKey, nullifier)
}

// NullifierLookupKeys holds index keys by version. RawKeyIDs identifies
// historical raw indexes imported before the raw representation was recorded.
type NullifierLookupKeys struct {
	IndexKeys map[string][]byte `json:"index_keys"`
	RawKeyIDs []string          `json:"raw_key_ids,omitempty"`
}

func ReadNullifierLookupKeys(path string) (NullifierLookupKeys, error) {
	var keys NullifierLookupKeys
	if strings.TrimSpace(path) == "" {
		return keys, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return keys, err
	}
	if err := json.Unmarshal(data, &keys); err != nil {
		return NullifierLookupKeys{}, fmt.Errorf("invalid nullifier lookup key file: %w", err)
	}
	return keys, nil
}

// Matcher compares a reservation index with a raw chain nullifier.
func (keys NullifierLookupKeys) Matcher(reservation NoteReservation) (func(string) bool, error) {
	lookup := normalizeObservedNullifier(reservation.NullifierLookupKey)
	keyID := strings.TrimSpace(reservation.NullifierLookupKeyID)
	indexKey, configured := keys.IndexKeys[keyID]
	if reservation.NullifierLookupKeyIsRaw || slices.Contains(keys.RawKeyIDs, keyID) ||
		(!configured && (keyID == "" || keyID == "localnet-scan" || len(lookup) != sha256.Size*2)) {
		return func(observed string) bool {
			return lookup != "" && lookup == normalizeObservedNullifier(observed)
		}, nil
	}
	if len(indexKey) == 0 {
		return nil, fmt.Errorf("nullifier lookup key version %q is required for reservation %s", keyID, reservation.ReservationID)
	}
	return func(observed string) bool {
		key, err := NullifierLookupKeyFromHex(indexKey, normalizeObservedNullifier(observed))
		return err == nil && hmac.Equal([]byte(key), []byte(lookup))
	}, nil
}

func normalizeObservedNullifier(value string) string {
	return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(value)), "0x")
}
