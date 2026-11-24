package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	privacyidentity "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/identity"
	privacyscan "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/scan"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
)

func TestSeedLocalnetNotesWritesGenesisWalletAndNotesOut(t *testing.T) {
	dir := t.TempDir()
	genesisPath := filepath.Join(dir, "genesis.json")
	walletHome := filepath.Join(dir, "home")
	notesPath := filepath.Join(dir, "alice-notes.json")
	reportPath := filepath.Join(dir, "seed-report.json")
	ownerAddress := "clair1owneraddress"
	require.NoError(t, os.WriteFile(genesisPath, []byte(`{"app_state":{"privacy":{"commitments":[]}}}`), 0o644))
	require.NoError(t, os.Chmod(genesisPath, 0o644))

	args := []string{
		"-genesis", genesisPath,
		"-wallet-home", walletHome,
		"-owner-address", ownerAddress,
		"-shielded-address", testSeedLocalnetShieldedAddress(t),
		"-count", "2",
		"-amount", "7",
		"-denom", "uclair",
		"-notes-out", notesPath,
		"-out", reportPath,
	}
	require.NoError(t, runSeedLocalnetNotes(args))

	var genesis map[string]any
	require.NoError(t, readJSONFile(genesisPath, &genesis))
	privacyState := genesis["app_state"].(map[string]any)["privacy"].(map[string]any)
	commitments := privacyState["commitments"].([]any)
	require.Len(t, commitments, 4)
	for _, value := range commitments {
		decoded, err := base64.StdEncoding.DecodeString(value.(string))
		require.NoError(t, err)
		require.Len(t, decoded, 32)
	}
	genesisInfo, err := os.Stat(genesisPath)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), genesisInfo.Mode().Perm())

	walletResult, err := privacyscan.LoadLocalWalletFile(walletHome, ownerAddress)
	require.NoError(t, err)
	require.Len(t, walletResult.Wallet.Notes, 4)

	var notes listNotesFile
	require.NoError(t, readJSONFile(notesPath, &notes))
	require.Len(t, notes.Notes, 4)
	require.Equal(t, "7", notes.Notes[0].Amount)
	require.Equal(t, "0", notes.Notes[1].Amount)
	templatePath, inputPath := filepath.Join(dir, "template.json"), filepath.Join(dir, "input.json")
	writePayrollInput(t, templatePath, validPrepareNotesPayload())
	require.NoError(t, runBuildInputFromNotes([]string{"-template", templatePath, "-notes", notesPath, "-out", inputPath}))
	var input prepareNotesFile
	require.NoError(t, readJSONFile(inputPath, &input))
	require.Len(t, input.TreasuryNotes, 4)
	for i, want := range []string{"7", "0", "7", "0"} {
		require.Equal(t, want, input.TreasuryNotes[i].Amount)
		require.Equal(t, notes.Notes[i].Nullifier, input.TreasuryNotes[i].NullifierLookupKey)
	}

	var report seedLocalnetNotesReport
	require.NoError(t, readJSONFile(reportPath, &report))
	require.Equal(t, 2, report.SeededItemCount)
	require.Equal(t, 4, report.SeededNoteCount)
	require.Equal(t, 4, report.CommitmentsAdded)

	originalGenesis, err := os.ReadFile(genesisPath)
	require.NoError(t, err)
	originalWallet, err := os.ReadFile(walletResult.Path)
	require.NoError(t, err)
	require.ErrorContains(t, runSeedLocalnetNotes(args), "seed wallet already exists")
	nowGenesis, err := os.ReadFile(genesisPath)
	require.NoError(t, err)
	nowWallet, err := os.ReadFile(walletResult.Path)
	require.NoError(t, err)
	require.Equal(t, originalGenesis, nowGenesis)
	require.Equal(t, originalWallet, nowWallet)

}

func TestSeedLocalnetNotesPreservesGenesisWhenWalletCannotBePublished(t *testing.T) {
	dir := t.TempDir()
	genesisPath := filepath.Join(dir, "genesis.json")
	original := []byte(`{"app_state":{"privacy":{"commitments":[]}}}`)
	require.NoError(t, os.WriteFile(genesisPath, original, 0o600))
	badParent := filepath.Join(dir, "not-a-directory")
	require.NoError(t, os.WriteFile(badParent, []byte("existing"), 0o600))
	args := []string{"-genesis", genesisPath, "-owner-address", "clair1owneraddress",
		"-shielded-address", testSeedLocalnetShieldedAddress(t), "-count", "1"}
	require.Error(t, runSeedLocalnetNotes(append(args, "-wallet", filepath.Join(badParent, "wallet.json"))))
	require.ErrorContains(t, runSeedLocalnetNotes(append(args, "-wallet", filepath.Join(dir, "wallet.json"), "-out", genesisPath)),
		"paths must be distinct")
	now, err := os.ReadFile(genesisPath)
	require.NoError(t, err)
	require.Equal(t, original, now)
}

func TestSeedLocalnetNotesPreservesV4Genesis(t *testing.T) {
	dir := t.TempDir()
	genesisPath := filepath.Join(dir, "genesis.json")
	walletPath := filepath.Join(dir, "wallet.json")
	original := []byte(`{"app_state":{"privacy":{"format_version":4,"state":{"commitments":[]}}}}`)
	require.NoError(t, os.WriteFile(genesisPath, original, 0o600))
	require.ErrorContains(t, runSeedLocalnetNotes([]string{
		"-genesis", genesisPath, "-wallet", walletPath, "-owner-address", "clair1owneraddress",
		"-shielded-address", testSeedLocalnetShieldedAddress(t), "-count", "1",
	}), "requires flat privacy genesis commitments")
	now, err := os.ReadFile(genesisPath)
	require.NoError(t, err)
	require.Equal(t, original, now)
	require.NoFileExists(t, walletPath)
}

func testSeedLocalnetShieldedAddress(t *testing.T) string {
	t.Helper()
	rootSeed := make([]byte, privacyidentity.RootSeedLength)
	for i := range rootSeed {
		rootSeed[i] = byte(i + 1)
	}
	_, spendPubKey, _, deriveErr := privacyidentity.DeriveSpendKeys(rootSeed)
	require.NoError(t, deriveErr)
	_, viewPubKey, _, deriveErr := privacyidentity.DeriveViewKeys(rootSeed)
	require.NoError(t, deriveErr)
	address, err := privacytypes.EncodeShieldedAddressWithView(spendPubKey, viewPubKey)
	require.NoError(t, err)
	return address
}

func readJSONFile(path string, out any) error {
	bz, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(bz, out)
}
