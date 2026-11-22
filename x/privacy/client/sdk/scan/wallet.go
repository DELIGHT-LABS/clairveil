package scan

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	privatefile "github.com/DELIGHT-LABS/clairveil/internal/privatefile"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
)

type LocalWalletData struct {
	Network         NetworkIdentity   `json:"network"`
	LastHeight      int64             `json:"last_height"`
	LastSequence    uint64            `json:"last_sequence,omitempty"`
	LastOutputIndex uint32            `json:"last_output_index,omitempty"`
	Notes           []SecretFoundNote `json:"notes"`
}

type LoadLocalWalletFileResult struct {
	Wallet                 *LocalWalletData
	Path                   string
	CorruptBackupPath      string
	CorruptBackupRenameErr error
}

func SummarizeSpendableNotes(notes []SecretFoundNote) ([]SecretFoundNote, *big.Int, error) {
	spendable := make([]SecretFoundNote, 0, len(notes))
	total := new(big.Int)

	for _, fn := range notes {
		if fn.IsSpent {
			continue
		}

		spendable = append(spendable, fn)
		total.Add(total, privacytypes.Amount128BigInt(fn.Note.Amount))
	}

	return spendable, total, nil
}

func NormalizeFoundNotes(notes []SecretFoundNote) ([]SecretFoundNote, bool) {
	if len(notes) == 0 {
		return []SecretFoundNote{}, false
	}

	seen := make(map[string]SecretFoundNote, len(notes))
	order := make([]string, 0, len(notes))
	for _, note := range notes {
		key := foundNoteIdentityKey(note)
		if first, exists := seen[key]; exists {
			first.IsSpent = first.IsSpent || note.IsSpent
			seen[key] = first
			continue
		}
		seen[key] = note
		order = append(order, key)
	}

	normalized := make([]SecretFoundNote, 0, len(order))
	for _, key := range order {
		normalized = append(normalized, seen[key])
	}

	sort.Slice(normalized, func(i, j int) bool {
		return foundNoteDisplayLess(normalized[i], normalized[j])
	})

	if len(normalized) != len(notes) {
		return normalized, true
	}
	for i := range normalized {
		if foundNoteIdentityKey(normalized[i]) != foundNoteIdentityKey(notes[i]) {
			return normalized, true
		}
	}

	return normalized, false
}

func WalletFilePath(homeDir string, userAddress string) string {
	filename := fmt.Sprintf("privacy_wallet_%s.json", userAddress)
	return filepath.Join(homeDir, filename)
}

// NetworkWalletFilePath derives the cache path for a verified network.
func NetworkWalletFilePath(homeDir, userAddress string, network NetworkIdentity) string {
	scope := sha256.Sum256([]byte(network.ChainID + "\x00" + network.GenesisHash))
	return filepath.Join(homeDir, fmt.Sprintf("privacy_wallet_%s_%x.json", userAddress, scope))
}

func LoadLocalWalletFile(homeDir, userAddress string) (*LoadLocalWalletFileResult, error) {
	return loadLocalWalletFile(WalletFilePath(homeDir, userAddress))
}

// LoadNetworkWalletFile reads the scoped wallet, or the original V3 file as
// migration input. SyncNotes rebuilds its cursor; saves target the scoped file.
func LoadNetworkWalletFile(homeDir, userAddress string, network NetworkIdentity) (*LoadLocalWalletFileResult, error) {
	if err := network.validate(); err != nil {
		return nil, err
	}
	path := NetworkWalletFilePath(homeDir, userAddress, network)
	result := &LoadLocalWalletFileResult{Path: path, Wallet: &LocalWalletData{Notes: []SecretFoundNote{}}}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		result, err = loadLocalWalletFile(path)
		if err != nil {
			return nil, err
		}
		if result.Wallet.Network != (NetworkIdentity{}) && result.Wallet.Network != network {
			return nil, fmt.Errorf("local wallet has an unexpected network identity")
		}
		if result.CorruptBackupPath == "" {
			return result, nil
		}
	}

	legacyPath := WalletFilePath(homeDir, userAddress)
	contents, err := os.ReadFile(legacyPath)
	if os.IsNotExist(err) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	// A scoped wallet would hide this file on the next load. Require a
	// successful decode before proceeding with migration.
	var legacy LocalWalletData
	if err := json.Unmarshal(contents, &legacy); err != nil {
		return nil, fmt.Errorf("decode legacy wallet %q: %w", legacyPath, err)
	}
	result.Wallet = &legacy
	return result, nil
}

func loadLocalWalletFile(dbPath string) (*LoadLocalWalletFileResult, error) {
	result := &LoadLocalWalletFileResult{
		Wallet: &LocalWalletData{
			LastHeight:   0,
			LastSequence: 0,
			Notes:        []SecretFoundNote{},
		},
		Path: dbPath,
	}

	if _, err := os.Stat(dbPath); os.IsNotExist(err) {
		return result, nil
	} else if err != nil {
		return nil, err
	}

	fileBytes, err := os.ReadFile(dbPath)
	if err != nil {
		return nil, err
	}

	if err := json.Unmarshal(fileBytes, result.Wallet); err != nil {
		backupPath := fmt.Sprintf("%s.corrupt-%d.bak", dbPath, time.Now().Unix())
		if renameErr := os.Rename(dbPath, backupPath); renameErr != nil {
			result.CorruptBackupRenameErr = renameErr
		} else {
			result.CorruptBackupPath = backupPath
		}
		result.Wallet = &LocalWalletData{
			LastHeight:   0,
			LastSequence: 0,
			Notes:        []SecretFoundNote{},
		}
	}

	return result, nil
}

func SaveLocalWalletFile(dbPath string, data *LocalWalletData) error {
	fileBytes, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	return privatefile.Write(dbPath, fileBytes)
}

func foundNoteIdentityKey(note SecretFoundNote) string {
	if trimmed := strings.ToLower(strings.TrimSpace(note.Nullifier)); trimmed != "" {
		return "nullifier:" + trimmed
	}

	commitment, err := privacytypes.SecretNoteCommitmentV1(note.Note)
	if err == nil {
		commitmentBytes := commitment.Bytes()
		return "commitment:" + fmt.Sprintf("%x", commitmentBytes[:])
	}

	return fmt.Sprintf(
		"fallback:%d:%s:%s",
		note.Height,
		strings.ToLower(strings.TrimSpace(note.TxHash)),
		note.Note.Amount.String(),
	)
}

func foundNoteDisplayLess(left, right SecretFoundNote) bool {
	if left.Height != right.Height {
		return left.Height < right.Height
	}

	leftTxHash := strings.ToLower(strings.TrimSpace(left.TxHash))
	rightTxHash := strings.ToLower(strings.TrimSpace(right.TxHash))
	if leftTxHash != rightTxHash {
		return leftTxHash < rightTxHash
	}

	leftNullifier := strings.ToLower(strings.TrimSpace(left.Nullifier))
	rightNullifier := strings.ToLower(strings.TrimSpace(right.Nullifier))
	if leftNullifier != rightNullifier {
		return leftNullifier < rightNullifier
	}

	return left.Note.Amount.Cmp(right.Note.Amount) < 0
}
