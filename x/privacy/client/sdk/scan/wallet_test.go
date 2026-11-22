package scan

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"testing"

	privacyamount "github.com/DELIGHT-LABS/clairveil/x/privacy/amount"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	"github.com/stretchr/testify/require"

	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
)

func TestSummarizeSpendableNotes(t *testing.T) {
	notes := []SecretFoundNote{
		{Note: privacytypes.SecretNoteV1{Amount: privacyamount.FromUint64(5)}, IsSpent: false},
		{Note: privacytypes.SecretNoteV1{Amount: privacyamount.FromUint64(7)}, IsSpent: true},
		{Note: privacytypes.SecretNoteV1{Amount: privacyamount.FromUint64(11)}, IsSpent: false},
	}

	spendable, total, err := SummarizeSpendableNotes(notes)
	require.NoError(t, err)

	require.Len(t, spendable, 2)
	require.Equal(t, privacyamount.FromUint64(5), spendable[0].Note.Amount)
	require.Equal(t, privacyamount.FromUint64(11), spendable[1].Note.Amount)
	require.Equal(t, big.NewInt(16), total)
}

func TestNormalizeFoundNotesDeduplicatesAndSorts(t *testing.T) {
	duplicate := SecretFoundNote{Note: privacytypes.SecretNoteV1{Amount: privacyamount.FromUint64(7)}, Nullifier: "bb", Height: 7, TxHash: "B2"}
	notes := []SecretFoundNote{
		{Note: privacytypes.SecretNoteV1{Amount: privacyamount.FromUint64(11)}, Nullifier: "cc", Height: 11, TxHash: "C3"},
		duplicate, duplicate,
		{Note: privacytypes.SecretNoteV1{Amount: privacyamount.FromUint64(5)}, Nullifier: "aa", Height: 3, TxHash: "A1"},
	}
	normalized, changed := NormalizeFoundNotes(notes)
	require.True(t, changed)
	require.Len(t, normalized, 3)
	require.Equal(t, "aa", normalized[0].Nullifier)
	require.Equal(t, "bb", normalized[1].Nullifier)
	require.Equal(t, "cc", normalized[2].Nullifier)
}

func TestLoadLocalWalletFileMovesCorruptedCacheAside(t *testing.T) {
	tempDir := t.TempDir()
	userAddress := "clair1testwallet"
	dbPath := WalletFilePath(tempDir, userAddress)

	require.NoError(t, os.WriteFile(dbPath, []byte("{not-json"), 0600))

	result, err := LoadLocalWalletFile(tempDir, userAddress)
	require.NoError(t, err)
	require.Equal(t, dbPath, result.Path)
	require.NotNil(t, result.Wallet)
	require.Equal(t, int64(0), result.Wallet.LastHeight)
	require.Empty(t, result.Wallet.Notes)
	require.Empty(t, result.CorruptBackupRenameErr)

	backups, err := filepath.Glob(dbPath + ".corrupt-*.bak")
	require.NoError(t, err)
	require.Len(t, backups, 1)
	require.Equal(t, backups[0], result.CorruptBackupPath)
}

func TestLoadNetworkWalletFileStopsMigrationUntilLegacyWalletIsRepaired(t *testing.T) {
	home := t.TempDir()
	address := "clair1legacyrestore"
	network := testScanNetwork.Identity
	legacy := WalletFilePath(home, address)
	scoped := NetworkWalletFilePath(home, address, network)

	loaded, err := LoadNetworkWalletFile(home, address, network)
	require.NoError(t, err)
	require.Equal(t, scoped, loaded.Path)
	require.Empty(t, loaded.Wallet.Notes)
	require.NoFileExists(t, scoped)

	for _, raw := range []string{`{invalid`, `{"version":3,"notes":[{"note":{}}]}`} {
		require.NoError(t, os.WriteFile(legacy, []byte(raw), 0o600))
		loaded, err = LoadNetworkWalletFile(home, address, network)
		require.ErrorContains(t, err, "decode legacy wallet")
		require.Nil(t, loaded)
		require.NoFileExists(t, scoped)
		original, readErr := os.ReadFile(legacy)
		require.NoError(t, readErr)
		require.Equal(t, raw, string(original))
	}

	note, tx := newScanServiceDepositTx(t, []byte("legacy-wallet-repair"), big.NewInt(7), "uclair", 9)
	repaired := mustSecretFoundNoteFromLegacy(t, BuildFoundNote(note, tx))
	require.NoError(t, SaveLocalWalletFile(legacy, &LocalWalletData{LastHeight: 9, Notes: []SecretFoundNote{repaired}}))
	loaded, err = LoadNetworkWalletFile(home, address, network)
	require.NoError(t, err)
	require.Equal(t, scoped, loaded.Path)
	require.Equal(t, []SecretFoundNote{repaired}, loaded.Wallet.Notes)
}

func TestSaveLocalWalletFileRoundTrip(t *testing.T) {
	tempDir := t.TempDir()
	userAddress := "clair1roundtrip"
	dbPath := WalletFilePath(tempDir, userAddress)

	legacyNote, txRes := newScanServiceDepositTx(t, []byte("wallet-roundtrip"), big.NewInt(9), "uclair", 23)
	found := mustSecretFoundNoteFromLegacy(t, BuildFoundNote(legacyNote, txRes))
	found.AuditKeyID, found.AuditKeyEpoch = "audit-key-id", 2
	original := &LocalWalletData{LastHeight: 23, Notes: []SecretFoundNote{found}}

	require.NoError(t, os.WriteFile(dbPath, []byte("old"), 0o644))
	require.NoError(t, os.Chmod(dbPath, 0o644))
	require.NoError(t, SaveLocalWalletFile(dbPath, original))
	info, err := os.Stat(dbPath)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	result, err := LoadLocalWalletFile(tempDir, userAddress)
	require.NoError(t, err)
	require.Equal(t, int64(23), result.Wallet.LastHeight)
	require.Len(t, result.Wallet.Notes, 1)
	require.Equal(t, original.Notes[0].Nullifier, result.Wallet.Notes[0].Nullifier)
	require.Equal(t, privacyamount.FromUint64(9), result.Wallet.Notes[0].Note.Amount)
	require.Equal(t, "audit-key-id", result.Wallet.Notes[0].AuditKeyID)
	require.Equal(t, uint64(2), result.Wallet.Notes[0].AuditKeyEpoch)
}

func TestWalletRejectsOldVersions(t *testing.T) {
	for _, raw := range []string{`{"notes":[]}`, `{"version":2,"notes":[]}`} {
		var wallet LocalWalletData
		require.Error(t, json.Unmarshal([]byte(raw), &wallet))
	}
}

func TestWalletRejectsUnknownVersionWithoutMutation(t *testing.T) {
	wallet := LocalWalletData{LastHeight: 123}
	err := json.Unmarshal([]byte(`{"version":4,"notes":[]}`), &wallet)
	require.Error(t, err)
	require.Equal(t, int64(123), wallet.LastHeight)
}

func TestWalletPersistsAndSummarizesTwoMaximumNotes(t *testing.T) {
	value, err := privacyamount.Parse("340282366920938463463374607431768211455")
	require.NoError(t, err)
	legacy, _ := newScanServiceDepositTx(t, []byte("large-wallet"), big.NewInt(21), "uclair", 31)
	note := mustSecretFoundNoteFromLegacy(t, FoundNote{Note: *legacy}).Note
	note.Amount = value
	second := note
	second.Randomness = privacycrypto.FieldValueFromUint64(987654321)
	require.NotEqual(t, note.Randomness, second.Randomness)
	firstCommitment, err := note.CommitmentV1()
	require.NoError(t, err)
	secondCommitment, err := second.CommitmentV1()
	require.NoError(t, err)
	require.NotEqual(t, firstCommitment, secondCommitment)
	firstNullifier, err := note.NullifierV1()
	require.NoError(t, err)
	secondNullifier, err := second.NullifierV1()
	require.NoError(t, err)
	require.NotEqual(t, firstNullifier, secondNullifier)
	wallet := LocalWalletData{Notes: []SecretFoundNote{{Note: note, Commitment: walletTestFieldHex(firstCommitment), Nullifier: walletTestFieldHex(firstNullifier)}, {Note: second, Commitment: walletTestFieldHex(secondCommitment), Nullifier: walletTestFieldHex(secondNullifier)}}}
	encoded, err := json.Marshal(wallet)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"version":3`)
	require.Contains(t, string(encoded), `"amount":"340282366920938463463374607431768211455"`)
	var restored LocalWalletData
	require.NoError(t, json.Unmarshal(encoded, &restored))
	_, total, err := SummarizeSpendableNotes(restored.Notes)
	require.NoError(t, err)
	require.Equal(t, "680564733841876926926749214863536422910", total.String())
	malformed := bytes.Replace(encoded, []byte(`"amount":"340282366920938463463374607431768211455"`), []byte(`"amount":1`), 1)
	require.Error(t, json.Unmarshal(malformed, &restored))
}

func walletTestFieldHex(value privacycrypto.FieldValue) string {
	raw := value.Bytes()
	return hex.EncodeToString(raw[:])
}
