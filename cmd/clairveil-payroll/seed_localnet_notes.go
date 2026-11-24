package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"

	"math/big"
	"os"
	"path/filepath"
	"strings"

	"github.com/DELIGHT-LABS/clairveil/internal/notejson"
	privatefile "github.com/DELIGHT-LABS/clairveil/internal/privatefile"
	privacyamount "github.com/DELIGHT-LABS/clairveil/x/privacy/amount"
	privacyscan "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/scan"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
)

type seedLocalnetNotesReport struct {
	SchemaVersion       string `json:"schema_version"`
	GenesisPath         string `json:"genesis_path"`
	WalletPath          string `json:"wallet_path"`
	NotesOutPath        string `json:"notes_out_path,omitempty"`
	OwnerAddress        string `json:"owner_address"`
	SeededItemCount     int    `json:"seeded_item_count"`
	SeededNoteCount     int    `json:"seeded_note_count"`
	AmountNoteCount     int    `json:"amount_note_count"`
	ZeroDummyCount      int    `json:"zero_dummy_count"`
	Amount              string `json:"amount"`
	Denom               string `json:"denom"`
	CommitmentsAdded    int    `json:"commitments_added"`
	ExistingCommitments int    `json:"existing_commitments"`
}

func runSeedLocalnetNotes(args []string) error {
	flags := flag.NewFlagSet("seed-localnet-notes", flag.ContinueOnError)
	var genesisPath string
	var walletHome string
	var walletPath string
	var ownerAddress string
	var shieldedAddress string
	var count int
	var amountString string
	var denom string
	var notesOutPath string
	var outPath string
	flags.StringVar(&genesisPath, "genesis", "", "localnet genesis.json path to append seeded privacy commitments")
	flags.StringVar(&walletHome, "wallet-home", "", "clairveild home directory used to derive the local wallet cache path")
	flags.StringVar(&walletPath, "wallet", "", "optional explicit local privacy wallet cache path")
	flags.StringVar(&ownerAddress, "owner-address", "", "transparent account address that owns the local wallet cache")
	flags.StringVar(&shieldedAddress, "shielded-address", "", "shielded address whose spend/view public keys receive the seeded notes")
	flags.IntVar(&count, "count", 0, "number of payroll items to seed")
	flags.StringVar(&amountString, "amount", "1", "amount for each seeded payroll amount note")
	flags.StringVar(&denom, "denom", "uclair", "denom for seeded notes")
	flags.StringVar(&notesOutPath, "notes-out", "", "optional list-notes-compatible JSON path")
	flags.StringVar(&outPath, "out", "", "optional seed report JSON path; stdout when empty")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(genesisPath) == "" {
		return fmt.Errorf("-genesis is required")
	}
	if strings.TrimSpace(ownerAddress) == "" {
		return fmt.Errorf("-owner-address is required")
	}
	if strings.TrimSpace(shieldedAddress) == "" {
		return fmt.Errorf("-shielded-address is required")
	}
	if count <= 0 {
		return fmt.Errorf("-count must be positive")
	}
	amount, ok := new(big.Int).SetString(strings.TrimSpace(amountString), 10)
	if !ok || amount.Sign() <= 0 {
		return fmt.Errorf("-amount must be a positive base-10 integer")
	}
	denom = strings.TrimSpace(denom)
	if denom == "" {
		return fmt.Errorf("-denom is required")
	}
	if strings.TrimSpace(walletPath) == "" {
		if strings.TrimSpace(walletHome) == "" {
			return fmt.Errorf("-wallet-home or -wallet is required")
		}
		walletPath = privacyscan.WalletFilePath(walletHome, ownerAddress)
	}

	if _, err := os.Lstat(walletPath); err == nil {
		return fmt.Errorf("seed wallet already exists: %s", walletPath)
	} else if !os.IsNotExist(err) {
		return err
	}

	// Serialize updates by genesis path, including commands targeting different wallets.
	resolvedGenesis, err := filepath.EvalSymlinks(genesisPath)
	if err != nil {
		return err
	}
	lockPath := resolvedGenesis + ".seed.lock"
	if err := validateSeedPaths(resolvedGenesis, lockPath, walletPath, notesOutPath, outPath); err != nil {
		return err
	}
	lock, err := os.OpenFile(lockPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("reserve genesis for seeding: %w", err)
	}
	defer os.Remove(lockPath)
	if err := lock.Close(); err != nil {
		return err
	}

	notes, commitments, err := buildSeededPayrollNotes(shieldedAddress, count, amount, denom)
	if err != nil {
		return err
	}
	genesis, existingCommitments, err := genesisWithSeedCommitments(resolvedGenesis, commitments)
	if err != nil {
		return err
	}
	// Commit the only copy of the note plaintext before publishing commitments.
	if err := writeSeededWallet(walletPath, notes); err != nil {
		return fmt.Errorf("write new seed wallet: %w", err)
	}
	if err := privatefile.Write(resolvedGenesis, genesis); err != nil {
		return fmt.Errorf("publish seeded genesis (seed notes preserved at %s): %w", walletPath, err)
	}
	if err := validateSeedPaths(resolvedGenesis, lockPath, walletPath, notesOutPath, outPath); err != nil {
		return fmt.Errorf("seeded genesis and wallet were saved, validate report destinations: %w", err)
	}
	if strings.TrimSpace(notesOutPath) != "" {
		if err := writeSeededListNotes(notesOutPath, notes); err != nil {
			return fmt.Errorf("seeded genesis and wallet were saved, write notes list: %w", err)
		}
	}

	report := seedLocalnetNotesReport{
		SchemaVersion:       "clairveil.payroll_localnet_seed.v1",
		GenesisPath:         genesisPath,
		WalletPath:          walletPath,
		NotesOutPath:        strings.TrimSpace(notesOutPath),
		OwnerAddress:        ownerAddress,
		SeededItemCount:     count,
		SeededNoteCount:     len(notes),
		AmountNoteCount:     count,
		ZeroDummyCount:      count,
		Amount:              amount.String(),
		Denom:               denom,
		CommitmentsAdded:    len(commitments),
		ExistingCommitments: existingCommitments,
	}
	if err := writeJSONOutput(outPath, report); err != nil {
		return fmt.Errorf("seeded genesis and wallet were saved, write seed report: %w", err)
	}
	return nil
}

func buildSeededPayrollNotes(shieldedAddress string, count int, amount *big.Int, denom string) ([]privacyscan.SecretFoundNote, [][]byte, error) {
	bundle, err := privacytypes.DecodeShieldedAddressBundle(strings.TrimSpace(shieldedAddress))
	if err != nil {
		return nil, nil, fmt.Errorf("invalid -shielded-address: %w", err)
	}
	if err := privacytypes.ValidateShieldedAmount("seed amount", amount); err != nil {
		return nil, nil, err
	}
	spendX, spendY, err := privacycrypto.PublicPointFieldValues(*bundle.SpendPubKey)
	if err != nil {
		return nil, nil, err
	}
	viewX, viewY, err := privacycrypto.PublicPointFieldValues(*bundle.ViewPubKey)
	if err != nil {
		return nil, nil, err
	}
	assetRaw := privacytypes.ComputeAssetIDV1(denom).FillBytes(make([]byte, 32))
	asset, err := privacycrypto.ParseFieldValueBE32(assetRaw)
	if err != nil {
		return nil, nil, err
	}
	notes := make([]privacyscan.SecretFoundNote, 0, count*2)
	commitments := make([][]byte, 0, count*2)
	nativeAmount, err := privacytypes.Amount128FromBigInt(amount)
	if err != nil {
		return nil, nil, err
	}
	for i := 0; i < count; i++ {
		for _, value := range []privacyamount.Amount128{nativeAmount, {}} {
			note, err := privacytypes.NewRandomSecretNoteV1(rand.Reader, spendX, spendY, viewX, viewY, value, asset, fmt.Sprintf("localnet payroll seed %d", len(notes)+1))
			if err != nil {
				return nil, nil, err
			}
			c, err := note.CommitmentV1()
			if err != nil {
				return nil, nil, err
			}
			n, err := note.NullifierV1()
			if err != nil {
				return nil, nil, err
			}
			cb, nb := c.Bytes(), n.Bytes()
			notes = append(notes, privacyscan.SecretFoundNote{Note: *note, Nullifier: hex.EncodeToString(nb[:]), Commitment: hex.EncodeToString(cb[:]), TxHash: fmt.Sprintf("LOCALNET-SEED-%06d", len(notes)+1)})
			commitments = append(commitments, append([]byte(nil), cb[:]...))
		}
	}

	return notes, commitments, nil
}

func validateSeedPaths(paths ...string) error {
	seen := make(map[string]struct{}, len(paths))
	existingFiles := make([]os.FileInfo, 0, len(paths))
	for _, path := range paths {
		if strings.TrimSpace(path) == "" {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		parent, err := filepath.EvalSymlinks(filepath.Dir(path))
		if err != nil {
			return err
		}
		absolute, err := filepath.Abs(filepath.Join(parent, filepath.Base(path)))
		if err != nil {
			return err
		}
		if _, exists := seen[absolute]; exists {
			return fmt.Errorf("seed genesis, wallet and output paths must be distinct")
		}
		seen[absolute] = struct{}{}
		info, err := os.Lstat(absolute)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		for _, existing := range existingFiles {
			if os.SameFile(info, existing) {
				return fmt.Errorf("seed genesis, wallet and output paths must be distinct")
			}
		}
		existingFiles = append(existingFiles, info)
	}
	return nil
}

func genesisWithSeedCommitments(genesisPath string, commitments [][]byte) ([]byte, int, error) {
	bz, err := os.ReadFile(genesisPath)
	if err != nil {
		return nil, 0, err
	}
	var genesis map[string]json.RawMessage
	if err := json.Unmarshal(bz, &genesis); err != nil {
		return nil, 0, err
	}
	var appState map[string]json.RawMessage
	if err := json.Unmarshal(genesis["app_state"], &appState); err != nil || appState == nil {
		return nil, 0, fmt.Errorf("genesis app_state is missing or invalid")
	}
	var privacyState map[string]json.RawMessage
	if err := json.Unmarshal(appState["privacy"], &privacyState); err != nil || privacyState == nil {
		return nil, 0, fmt.Errorf("genesis app_state.privacy is missing or invalid")
	}
	if _, versioned := privacyState["format_version"]; versioned {
		return nil, 0, fmt.Errorf("seed-localnet-notes requires flat privacy genesis commitments")
	}
	var existing []string
	if raw, exists := privacyState["commitments"]; exists {
		if err := json.Unmarshal(raw, &existing); err != nil {
			return nil, 0, fmt.Errorf("decode existing genesis commitments: %w", err)
		}
	}
	existingCount := len(existing)
	for _, commitment := range commitments {
		existing = append(existing, base64.StdEncoding.EncodeToString(commitment))
	}
	privacyState["commitments"], err = json.Marshal(existing)
	if err != nil {
		return nil, 0, err
	}
	appState["privacy"], err = json.Marshal(privacyState)
	if err != nil {
		return nil, 0, err
	}
	genesis["app_state"], err = json.Marshal(appState)
	if err != nil {
		return nil, 0, err
	}
	out, err := json.MarshalIndent(genesis, "", "  ")
	if err != nil {
		return nil, 0, err
	}
	return append(out, '\n'), existingCount, nil
}

func writeSeededWallet(walletPath string, notes []privacyscan.SecretFoundNote) error {
	wallet := &privacyscan.LocalWalletData{Notes: notes}
	contents, err := json.MarshalIndent(wallet, "", "  ")
	if err != nil {
		return err
	}
	return privatefile.WriteNew(walletPath, contents)
}

func writeSeededListNotes(path string, notes []privacyscan.SecretFoundNote) error {
	payload := listNotesFile{Notes: make([]listNotesFileNote, 0, len(notes))}
	for i, note := range notes {
		payload.Notes = append(payload.Notes, listNotesFileNote{
			Index:     i + 1,
			Status:    "spendable",
			Amount:    note.Note.Amount.String(),
			Note:      notejson.FromSecret(note.Note),
			Nullifier: note.Nullifier,
			TxHash:    note.TxHash,
			Height:    note.Height,
		})
	}
	return writeJSONOutput(path, payload)
}
