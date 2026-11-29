package main

import (
	"context"
	"encoding/json"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/DELIGHT-LABS/clairveil/internal/notejson"
	privacypayroll "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/payroll"
	privacyreservation "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/reservation"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
)

func TestPrepareNotesCommandWritesReport(t *testing.T) {
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "payroll.json")
	outPath := filepath.Join(dir, "report.json")
	writePayrollInput(t, inputPath, validPrepareNotesPayload())

	err := runPrepareNotes([]string{"-input", inputPath, "-out", outPath})
	require.NoError(t, err)

	reportBytes, err := os.ReadFile(outPath)
	require.NoError(t, err)
	var report privacypayroll.NotePreparationReport
	require.NoError(t, json.Unmarshal(reportBytes, &report))
	require.Equal(t, 1, report.ReadyItems)
	require.Equal(t, 0, report.BlockedItems)
	require.Equal(t, 1, report.EstimatedMessageChunks)
}

func TestWriteJSONOutputReplacesPermissiveMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "payroll-private.json")
	require.NoError(t, os.WriteFile(path, []byte("old"), 0o644))
	require.NoError(t, os.Chmod(path, 0o644))

	require.NoError(t, writeJSONOutput(path, map[string]string{"employee_id": "private"}))

	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestValidateCommandWritesReport(t *testing.T) {
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "payroll.json")
	outPath := filepath.Join(dir, "validation.json")
	writePayrollInput(t, inputPath, validPrepareNotesPayload())

	err := runValidate([]string{"-input", inputPath, "-out", outPath})
	require.NoError(t, err)

	reportBytes, err := os.ReadFile(outPath)
	require.NoError(t, err)
	var report validationReport
	require.NoError(t, json.Unmarshal(reportBytes, &report))
	require.True(t, report.Valid)
	require.NotNil(t, report.NotePreparation)
	require.Equal(t, 1, report.NotePreparation.ReadyItems)
}

func TestBuildInputFromNotesCommandImportsSpendableNotes(t *testing.T) {
	dir := t.TempDir()
	templatePath := filepath.Join(dir, "template.json")
	notesPath := filepath.Join(dir, "notes.json")
	outPath := filepath.Join(dir, "payroll.json")
	template := validPrepareNotesPayload()
	template.TreasuryNotes = nil
	writePayrollInput(t, templatePath, template)
	asset := notejson.DecimalField(privacytypes.ComputeSecretAssetIDV1("uclair"))
	notes := listNotesFile{Notes: []listNotesFileNote{
		{Index: 1, Status: "spendable", Amount: "70", Nullifier: "lookup-70", Note: notejson.Note{Asset: asset, Amount: "70"}},
		{Index: 2, Status: "spent", Amount: "10", Nullifier: "lookup-spent"},
		{Index: 3, Status: "spendable", Amount: "0", Nullifier: "lookup-zero", Note: notejson.Note{Asset: asset, Amount: "0"}},
		{Index: 4, Status: "spendable", Amount: "70", Nullifier: "other-asset", Note: notejson.Note{Asset: notejson.DecimalField(privacytypes.ComputeSecretAssetIDV1("uatom")), Amount: "70"}},
	}}
	bz, err := json.Marshal(notes)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(notesPath, bz, 0o600))

	require.NoError(t, runBuildInputFromNotes([]string{"-template", templatePath, "-notes", notesPath, "-owner-key-id", "owner-a", "-lookup-key-id", "lookup-v1", "-out", outPath}))
	outBytes, err := os.ReadFile(outPath)
	require.NoError(t, err)
	var payload prepareNotesFile
	require.NoError(t, json.Unmarshal(outBytes, &payload))
	require.Len(t, payload.TreasuryNotes, 2)
	require.Equal(t, "lookup-zero", payload.TreasuryNotes[1].NullifierLookupKey)
	require.Equal(t, "scan-001", payload.TreasuryNotes[0].NoteID)
	require.Equal(t, "lookup-70", payload.TreasuryNotes[0].NullifierLookupKey)
	require.Equal(t, "owner-a", payload.TreasuryNotes[0].OwnerKeyID)
	require.Equal(t, "lookup-v1", payload.TreasuryNotes[0].NullifierLookupKeyID)
}

func TestReadListNotesFileUsesCLITransactionHashField(t *testing.T) {
	dir := t.TempDir()
	notesPath := filepath.Join(dir, "notes.json")
	require.NoError(t, os.WriteFile(notesPath, []byte(`{
  "notes": [
    {
      "index": 1,
      "status": "spendable",
      "amount": "70",
      "nullifier": "recipient-note",
      "tx_hash": "LIVE_TX_HASH",
      "height": 9
    }
  ]
}`), 0o600))

	notes, err := readListNotesFileAtFlag(notesPath, "-notes")
	require.NoError(t, err)
	require.Len(t, notes.Notes, 1)
	require.Equal(t, "LIVE_TX_HASH", notes.Notes[0].TxHash)
}

func TestPlanStatusAndExportReportCommands(t *testing.T) {
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "payroll.json")
	planPath := filepath.Join(dir, "plan.json")
	statusPath := filepath.Join(dir, "status.json")
	exportPath := filepath.Join(dir, "export.json")
	writePayrollInput(t, inputPath, validPrepareNotesPayload())

	require.NoError(t, runPlan([]string{"-input", inputPath, "-out", planPath}))

	planBytes, err := os.ReadFile(planPath)
	require.NoError(t, err)
	var plan privacypayroll.PayrollPlan
	require.NoError(t, json.Unmarshal(planBytes, &plan))
	require.Equal(t, privacypayroll.PlanStatusDraft, plan.Status)
	require.Len(t, plan.Items, 1)
	require.Equal(t, privacypayroll.ItemStatusPlanned, plan.Items[0].Status)
	require.Len(t, plan.Items[0].InputNotes, 2)

	require.NoError(t, runStatus([]string{"-plan", planPath, "-out", statusPath}))
	statusBytes, err := os.ReadFile(statusPath)
	require.NoError(t, err)
	var status privacypayroll.PlanReport
	require.NoError(t, json.Unmarshal(statusBytes, &status))
	require.Equal(t, 1, status.TotalItems)
	require.Equal(t, 1, status.PlannedItems)

	require.NoError(t, runExportReport([]string{"-plan", planPath, "-out", exportPath}))
	exportBytes, err := os.ReadFile(exportPath)
	require.NoError(t, err)
	var exported payrollExportReport
	require.NoError(t, json.Unmarshal(exportBytes, &exported))
	require.Equal(t, "payroll-a", exported.PayrollID)
	require.Equal(t, 1, exported.Summary.TotalItems)
	require.Equal(t, "70", exported.Items[0].Amount)
}

func TestPlanCommandCanWriteFileArtifactStore(t *testing.T) {
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "payroll.json")
	outPath := filepath.Join(dir, "plan.json")
	storeDir := filepath.Join(dir, "store")
	writePayrollInput(t, inputPath, validPrepareNotesPayload())

	require.NoError(t, runPlan([]string{"-input", inputPath, "-out", outPath, "-store-dir", storeDir}))

	store := privacypayroll.FileArtifactStore{Dir: storeDir}
	planFiles, err := filepath.Glob(filepath.Join(storeDir, "plans", "company-a.payroll-a.batch-a.*.json"))
	require.NoError(t, err)
	require.Len(t, planFiles, 1)
	artifactID := strings.TrimSuffix(filepath.Base(planFiles[0]), ".json")
	plan, err := store.ReadPayrollPlan(context.Background(), artifactID)
	require.NoError(t, err)
	require.Equal(t, "payroll-a", plan.PayrollID)
	require.Len(t, plan.Items, 1)
}

func TestRunStatusAndReconcileCommandsUseDurableState(t *testing.T) {
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "payroll.json")
	planPath := filepath.Join(dir, "plan.json")
	confirmedPath := filepath.Join(dir, "confirmed-plan.json")
	statePath := filepath.Join(dir, "reservation-state.json")
	statusPath := filepath.Join(dir, "state-status.json")
	evidencePath := filepath.Join(dir, "evidence.json")
	reconcilePath := filepath.Join(dir, "reconcile.json")
	exportPath := filepath.Join(dir, "export.json")
	payload := validPrepareNotesPayload()
	userDigest := strings.Repeat("0", 63) + "1"
	auditDigest := strings.Repeat("0", 63) + "2"
	selfViewDigest := strings.Repeat("0", 63) + "3"
	payload.Items[0].DisclosurePolicy = &disclosurePolicyFile{
		UserPrivacyPolicy:                "amount",
		UserDisclosureMode:               "public",
		ExpectedUserDisclosureDigest:     userDigest,
		ExpectedAuditDisclosureDigest:    auditDigest,
		ExpectedSelfViewDisclosureDigest: selfViewDigest,
	}
	payload.Items[0].ExpectedOutputCommitment = "commitment-a"
	payload.Items[0].ExpectedDisclosureDigest = auditDigest
	writePayrollInput(t, inputPath, payload)
	require.NoError(t, runPlan([]string{"-input", inputPath, "-out", planPath}))

	require.NoError(t, runRun([]string{"-plan", planPath, "-state", statePath, "-out", confirmedPath}))
	require.NoError(t, runRun([]string{"-plan", planPath, "-state", statePath, "-out", filepath.Join(dir, "confirmed-again.json")}))

	confirmedBytes, err := os.ReadFile(confirmedPath)
	require.NoError(t, err)
	var confirmed privacypayroll.PayrollPlan
	require.NoError(t, json.Unmarshal(confirmedBytes, &confirmed))
	require.Equal(t, privacypayroll.PlanStatusConfirmed, confirmed.Status)
	require.Equal(t, privacypayroll.ItemStatusReserved, confirmed.Items[0].Status)
	require.Len(t, confirmed.Items[0].InputNotes, 2)
	require.NotEmpty(t, confirmed.Items[0].InputNotes[0].ReservationID)

	require.NoError(t, runStatus([]string{"-state", statePath, "-out", statusPath}))
	statusBytes, err := os.ReadFile(statusPath)
	require.NoError(t, err)
	var status stateStatusReport
	require.NoError(t, json.Unmarshal(statusBytes, &status))
	require.Equal(t, 2, status.ReservationTotal)
	require.Equal(t, 1, status.OperationTotal)
	require.Equal(t, 2, status.ReservationsByStatus[string(privacyreservation.StatusReserved)])

	markConfirmedPlanSubmitted(t, statePath, confirmed)
	evidence := reconcileEvidenceFile{Evidence: []reconcileEvidenceItemFile{{
		ReservationID:            confirmed.Items[0].InputNotes[0].ReservationID,
		TxHash:                   "txhash",
		OutputCommitment:         "commitment-a",
		DisclosureDigest:         auditDigest,
		UserDisclosureDigest:     userDigest,
		AuditDisclosureDigest:    auditDigest,
		SelfViewDisclosureDigest: selfViewDigest,
		RecipientHash:            confirmed.Items[0].ExpectedRecipientHash,
		AmountHash:               confirmed.Items[0].ExpectedAmountHash,
		Denom:                    "uclair",
		NullifierSpent:           new(true),
		BatchItemIndex:           0,
		BatchItemIndexKnown:      true,
		TxSucceeded:              true,
	}}}
	first := evidence.Evidence[0]
	sdkReport := privacypayroll.EvidenceScanReport{Evidence: []privacypayroll.ScannedOperationEvidence{
		{ReservationID: first.ReservationID, Evidence: first.toSDK()},
	}}
	writeJSONForTest(t, evidencePath, sdkReport)

	require.NoError(t, runReconcile([]string{"-state", statePath, "-evidence", evidencePath, "-out", reconcilePath}))
	reconcileBytes, err := os.ReadFile(reconcilePath)
	require.NoError(t, err)
	var report reconcileReport
	require.NoError(t, json.Unmarshal(reconcileBytes, &report))
	require.Equal(t, 1, report.Total)
	require.Equal(t, 0, report.RequiresReview)
	require.Equal(t, privacyreservation.StatusConfirmedSpent, report.Results[0].ReservationStatus)
	require.Equal(t, privacyreservation.OperationStatusSucceeded, report.Results[0].OperationStatus)

	assertExportStatus := func(status privacypayroll.ItemStatus) {
		t.Helper()
		require.NoError(t, runExportReport([]string{"-plan", planPath, "-state", statePath, "-out", exportPath}))
		exportBytes, err := os.ReadFile(exportPath)
		require.NoError(t, err)
		var exported payrollExportReport
		require.NoError(t, json.Unmarshal(exportBytes, &exported))
		require.Equal(t, status, exported.Items[0].Status)
	}
	assertExportStatus(privacypayroll.ItemStatusSubmitted)

	partialState, err := os.ReadFile(statePath)
	require.NoError(t, err)
	// A sibling's conflicting evidence must survive a replay of the earlier receipt.
	second := evidence.Evidence[0]
	second.ReservationID = confirmed.Items[0].InputNotes[1].ReservationID
	second.OutputCommitment = "different-commitment"
	writeJSONForTest(t, evidencePath, reconcileEvidenceFile{Evidence: []reconcileEvidenceItemFile{second}})
	require.NoError(t, runReconcile([]string{"-state", statePath, "-evidence", evidencePath, "-out", reconcilePath}))
	assertExportStatus(privacypayroll.ItemStatusManualReview)

	second.OutputCommitment = evidence.Evidence[0].OutputCommitment
	writeJSONForTest(t, evidencePath, reconcileEvidenceFile{Evidence: []reconcileEvidenceItemFile{second}})
	require.NoError(t, runReconcile([]string{"-state", statePath, "-evidence", evidencePath, "-out", reconcilePath}))
	assertExportStatus(privacypayroll.ItemStatusManualReview)

	// Continue the attribution and migration checks with an undisputed payment.
	require.NoError(t, os.WriteFile(statePath, partialState, 0o600))
	require.NoError(t, runReconcile([]string{"-state", statePath, "-evidence", evidencePath, "-out", reconcilePath}))
	assertExportStatus(privacypayroll.ItemStatusConfirmed)

	originalEmployee := confirmed.Items[0].EmployeeID
	confirmed.Items[0].EmployeeID = "different-employee"
	writeJSONForTest(t, confirmedPath, confirmed)
	require.ErrorContains(t, runExportReport([]string{"-plan", confirmedPath, "-state", statePath, "-out", exportPath}), "does not match stored operation")
	require.ErrorContains(t, runRun([]string{"-plan", confirmedPath, "-state", statePath, "-out", exportPath}), "does not match stored operation")
	confirmed.Items[0].EmployeeID = originalEmployee

	// Report the original amount only when it matches the stored evidence.
	confirmed.Items[0].Amount = big.NewInt(71)
	writeJSONForTest(t, confirmedPath, confirmed)
	require.ErrorContains(t, runExportReport([]string{"-plan", confirmedPath, "-state", statePath, "-out", exportPath}), "does not match stored operation")
	require.ErrorContains(t, runRun([]string{"-plan", confirmedPath, "-state", statePath, "-out", exportPath}), "does not match stored operation")

	confirmed.Items[0].Amount = big.NewInt(70)
	confirmed.Items[0].InputNotes = confirmed.Items[0].InputNotes[:1]
	writeJSONForTest(t, confirmedPath, confirmed)
	require.ErrorContains(t, runExportReport([]string{"-plan", confirmedPath, "-state", statePath, "-out", exportPath}), "does not include all operation inputs")

	store, err := privacyreservation.OpenDurableFileStore(statePath)
	require.NoError(t, err)
	snapshot, err := store.Snapshot(context.Background())
	require.NoError(t, err)

	// Live state written without the employee binding cannot confirm attribution.
	employeeHash := snapshot.Operations[0].ExpectedEmployeeIDHash
	require.NotEmpty(t, employeeHash)
	snapshot.Operations[0].ExpectedEmployeeIDHash = ""
	writeJSONForTest(t, statePath, snapshot)
	assertExportStatus(privacypayroll.ItemStatusManualReview)

	// A legacy file cannot confirm payment even when it has all evidence fields.
	snapshot.Operations[0].ExpectedEmployeeIDHash = employeeHash
	snapshot.PayrollMode = ""
	writeJSONForTest(t, statePath, snapshot)
	assertExportStatus(privacypayroll.ItemStatusManualReview)
	exportBytes, err := os.ReadFile(exportPath)
	require.NoError(t, err)
	var exported payrollExportReport
	require.NoError(t, json.Unmarshal(exportBytes, &exported))
	require.Equal(t, "unclassified", exported.StateMode)
	require.Zero(t, exported.Summary.ConfirmedItems)
	require.ErrorContains(t, runRun([]string{"-plan", planPath, "-state", statePath, "-out", exportPath}), "unclassified payroll state")
}

func TestScanEvidenceCommandAppliesTxObservation(t *testing.T) {
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "payroll.json")
	planPath := filepath.Join(dir, "plan.json")
	confirmedPath := filepath.Join(dir, "confirmed-plan.json")
	statePath := filepath.Join(dir, "reservation-state.json")
	txPath := filepath.Join(dir, "tx-query.json")
	scanPath := filepath.Join(dir, "scan.json")
	payload := validPrepareNotesPayload()
	userDigest := strings.Repeat("0", 63) + "1"
	auditDigest := strings.Repeat("0", 63) + "2"
	selfViewDigest := strings.Repeat("0", 63) + "3"
	payload.Items[0].DisclosurePolicy = &disclosurePolicyFile{
		UserPrivacyPolicy:                "amount",
		UserDisclosureMode:               "public",
		ExpectedUserDisclosureDigest:     userDigest,
		ExpectedAuditDisclosureDigest:    auditDigest,
		ExpectedSelfViewDisclosureDigest: selfViewDigest,
	}
	payload.Items[0].ExpectedOutputCommitment = "commitment-a"
	payload.Items[0].ExpectedDisclosureDigest = auditDigest
	writePayrollInput(t, inputPath, payload)
	require.NoError(t, runPlan([]string{"-input", inputPath, "-out", planPath}))
	require.NoError(t, runRun([]string{"-plan", planPath, "-state", statePath, "-out", confirmedPath}))

	confirmedBytes, err := os.ReadFile(confirmedPath)
	require.NoError(t, err)
	var confirmed privacypayroll.PayrollPlan
	require.NoError(t, json.Unmarshal(confirmedBytes, &confirmed))
	markConfirmedPlanSubmitted(t, statePath, confirmed)
	writeJSONForTest(t, txPath, map[string]any{"txhash": "txhash", "height": "10", "code": 0})
	require.NoError(t, runScanEvidence([]string{"-plan", planPath, "-state", statePath, "-tx-query", txPath, "-out", scanPath}))
	reconcilePath := filepath.Join(dir, "deferred.json")
	require.NoError(t, runReconcile([]string{"-state", statePath, "-evidence", scanPath, "-out", reconcilePath}))
	var empty reconcileReport
	require.NoError(t, readJSONFile(reconcilePath, &empty))
	require.Empty(t, empty.Results)

	writeJSONForTest(t, txPath, map[string]any{
		"tx_response": map[string]any{
			"txhash": "txhash",
			"height": "10",
			"code":   0,
			"events": []map[string]any{{
				"type": "shielded_transfer",
				"attributes": []map[string]string{
					{"key": "nullifier_1", "value": "lookup-large"},
					{"key": "nullifier_2", "value": "lookup-zero"},
					{"key": "commitment_1", "value": "commitment-a"},
					{"key": "user_disclosure_digest", "value": userDigest},
					{"key": "audit_disclosure_digest", "value": auditDigest},
					{"key": "self_view_disclosure_digest", "value": selfViewDigest},
				},
			}},
		},
	})

	require.NoError(t, runScanEvidence([]string{"-plan", planPath, "-state", statePath, "-tx-query", txPath, "-apply", "-out", scanPath}))
	scanBytes, err := os.ReadFile(scanPath)
	require.NoError(t, err)
	var scan scanEvidenceReport
	require.NoError(t, json.Unmarshal(scanBytes, &scan))
	require.True(t, scan.TxSucceeded)
	require.Len(t, scan.Evidence, 2)
	require.Equal(t, userDigest, scan.Evidence[0].UserDisclosureDigest)
	require.Equal(t, auditDigest, scan.Evidence[0].AuditDisclosureDigest)
	require.Equal(t, selfViewDigest, scan.Evidence[0].SelfViewDisclosureDigest)
	require.NotNil(t, scan.Reconcile)
	require.Equal(t, 0, scan.Reconcile.RequiresReview)

	store, err := privacyreservation.OpenDurableFileStore(statePath)
	require.NoError(t, err)
	operation, err := store.GetOperation(context.Background(), confirmed.Items[0].OperationID)
	require.NoError(t, err)
	require.Equal(t, privacyreservation.OperationStatusSucceeded, operation.Status)
}

func TestSelectPlanItemsForSettlementSupportsChunkRanges(t *testing.T) {
	plan := privacypayroll.PayrollPlan{
		Items: []privacypayroll.PayrollPlanItem{
			{ItemID: "item-1", Amount: big.NewInt(1), Denom: "uclair"},
			{ItemID: "item-2", Amount: big.NewInt(2), Denom: "uclair"},
			{ItemID: "item-3", Amount: big.NewInt(3), Denom: "uclair"},
		},
	}

	items, err := selectPlanItemsForSettlement(plan, 1, 1)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "item-2", items[0].ItemID)

	err = validateTransferBatchResult(items, transferBatchResultFile{
		TxHash:       "txhash",
		MessageCount: 1,
		Amounts:      []string{"2uclair"},
		Items: []transferBatchResultItemFile{{
			Amount:                "2uclair",
			Nullifiers:            []string{"lookup-2"},
			OutputCommitment:      "commitment-2",
			AuditDisclosureDigest: testAuditDigest,
		}},
	})
	require.NoError(t, err)
}

func TestSelectPlanItemsForSettlementClampsLargeLimit(t *testing.T) {
	items := []privacypayroll.PayrollPlanItem{{ItemID: "first"}, {ItemID: "last"}}
	selected, err := selectPlanItemsForSettlement(privacypayroll.PayrollPlan{Items: items}, 1, math.MaxInt)
	require.NoError(t, err)
	require.Equal(t, items[1:], selected)
}

func TestDefaultPayrollArtifactIDUsesOriginalPlanIdentity(t *testing.T) {
	first := privacypayroll.PayrollPlan{CompanyID: "a.b", PayrollID: "c", BatchID: "d"}
	second := privacypayroll.PayrollPlan{CompanyID: "a", PayrollID: "b.c", BatchID: "d"}
	require.NotEqual(t, defaultPayrollArtifactID(first), defaultPayrollArtifactID(second))
	first.CompanyID, second.CompanyID = "급여", "회사"
	first.PayrollID = second.PayrollID
	require.NotEqual(t, defaultPayrollArtifactID(first), defaultPayrollArtifactID(second))
}

func TestValidateSettlementRecipientScopeRejectsMixedRecipients(t *testing.T) {
	items := []privacypayroll.PayrollPlanItem{
		{RecipientAddress: testPayrollRecipientAddress()},
		{RecipientAddress: "clairs1uwnerzqjukcmg56pqwe509jmfvsvdnd8j4k657d8c839f5rthu0q6d9yk3vda5wyhmvggjgkj94axzegkchypz0h3nx577vw3th7lpq7mwjed"},
	}

	require.Error(t, validateSettlementRecipientScope(items))
}

func TestSettleTransferBatchRequiresRecipientDeltaEvidence(t *testing.T) {
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "payroll.json")
	planPath := filepath.Join(dir, "plan.json")
	confirmedPath := filepath.Join(dir, "confirmed-plan.json")
	statePath := filepath.Join(dir, "reservation-state.json")
	txPath := filepath.Join(dir, "transfer-batch.json")
	payload := validPrepareNotesPayload()
	payload.TreasuryNotes[0].Amount = "70"
	writePayrollInput(t, inputPath, payload)
	require.NoError(t, runPlan([]string{"-input", inputPath, "-out", planPath}))
	require.NoError(t, runRun([]string{"-plan", planPath, "-state", statePath, "-out", confirmedPath}))
	confirmedBytes, err := os.ReadFile(confirmedPath)
	require.NoError(t, err)
	var confirmed privacypayroll.PayrollPlan
	require.NoError(t, json.Unmarshal(confirmedBytes, &confirmed))
	writeJSONForTest(t, txPath, settlementTxResultForItem("LIVE_TX_HASH", confirmed.Items[0], testRecipientCommitment, testAuditDigest))

	err = runSettleTransferBatch([]string{
		"-plan", planPath,
		"-state", statePath,
		"-tx", txPath,
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "-recipient-before")
}

func TestSettleTransferBatchCommandConfirmsDurableState(t *testing.T) {
	t.Run("raw", func(t *testing.T) { testSettleTransferBatchCommandConfirmsDurableState(t, false) })
	t.Run("keyed", func(t *testing.T) { testSettleTransferBatchCommandConfirmsDurableState(t, true) })
}

func testSettleTransferBatchCommandConfirmsDurableState(t *testing.T, keyed bool) {
	t.Helper()
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "payroll.json")
	planPath := filepath.Join(dir, "plan.json")
	confirmedPath := filepath.Join(dir, "confirmed-plan.json")
	statePath := filepath.Join(dir, "reservation-state.json")
	txPath := filepath.Join(dir, "transfer-batch.json")
	beforePath := filepath.Join(dir, "recipient-before.json")
	afterPath := filepath.Join(dir, "recipient-after.json")
	settlePath := filepath.Join(dir, "settle.json")
	exportPath := filepath.Join(dir, "export.json")
	payload := validPrepareNotesPayload()
	payload.TreasuryNotes[0].Amount = "70"
	var lookupFlag []string
	if keyed {
		payload.Items[0].ExpectedDisclosureDigest = strings.ToUpper(testAuditDigest)
		raw := []string{"1234", "abcd"}
		key := []byte("fixture-index-key")
		for i := range payload.TreasuryNotes {
			lookup, err := privacyreservation.NullifierLookupKeyFromHex(key, raw[i])
			require.NoError(t, err)
			payload.TreasuryNotes[i].NullifierLookupKey = lookup
			payload.TreasuryNotes[i].NullifierLookupKeyID = "v1"
		}
		keysPath := filepath.Join(dir, "lookup-keys.json")
		writeJSONForTest(t, keysPath, privacyreservation.NullifierLookupKeys{IndexKeys: map[string][]byte{"v1": key}})
		lookupFlag = []string{"-nullifier-lookup-keys", keysPath}
	}
	writePayrollInput(t, inputPath, payload)
	require.NoError(t, runPlan([]string{"-input", inputPath, "-out", planPath}))
	require.NoError(t, runRun([]string{"-plan", planPath, "-state", statePath, "-out", confirmedPath}))
	confirmedBytes, err := os.ReadFile(confirmedPath)
	require.NoError(t, err)
	var confirmed privacypayroll.PayrollPlan
	require.NoError(t, json.Unmarshal(confirmedBytes, &confirmed))

	if keyed {
		// A persisted plan may inherit the item denomination from its top level.
		inherited := confirmed
		inherited.Items = append([]privacypayroll.PayrollPlanItem(nil), confirmed.Items...)
		inherited.Items[0].Denom = ""
		writeJSONForTest(t, planPath, inherited)
		txPath = "../../x/privacy/client/cli/testdata/transfer_batch_v2.json"
	} else {
		writeJSONForTest(t, txPath, settlementTxResultForItem("LIVE_TX_HASH", confirmed.Items[0], testRecipientCommitment, testAuditDigest))
	}
	writeJSONForTest(t, beforePath, listNotesFile{Notes: []listNotesFileNote{}})
	writeJSONForTest(t, afterPath, listNotesFile{Notes: []listNotesFileNote{testRecipientScanNote(t)}})

	var settle settleTransferBatchReport
	settlePayment := func() {
		t.Helper()
		require.NoError(t, runSettleTransferBatch(append([]string{
			"-plan", planPath, "-state", statePath, "-tx", txPath,
			"-recipient-before", beforePath, "-recipient-after", afterPath, "-out", settlePath,
		}, lookupFlag...)))
		require.NoError(t, readJSONFile(settlePath, &settle))
	}
	settlePayment()
	require.Equal(t, "LIVE_TX_HASH", settle.TxHash)
	require.Equal(t, 2, settle.TotalReservations)
	require.Equal(t, 0, settle.RequiresReview)

	require.NoError(t, runExportReport([]string{"-plan", planPath, "-state", statePath, "-out", exportPath}))
	exportBytes, err := os.ReadFile(exportPath)
	require.NoError(t, err)
	var exported payrollExportReport
	require.NoError(t, json.Unmarshal(exportBytes, &exported))
	require.Equal(t, privacypayroll.PlanStatusConfirmed, exported.Status)
	require.Equal(t, privacypayroll.ItemStatusConfirmed, exported.Items[0].Status)

	settlePayment()
	require.Equal(t, 2, settle.TotalReservations)
	require.Equal(t, 0, settle.RequiresReview)

	if !keyed {
		store, err := privacyreservation.OpenDurableFileStore(statePath)
		require.NoError(t, err)
		snapshot, err := store.Snapshot(t.Context())
		require.NoError(t, err)
		partial := reconcileEvidenceItemFile{ReservationID: snapshot.Reservations[1].ReservationID, TxHash: "LIVE_TX_HASH", BatchItemIndexKnown: true, TxSucceeded: true}
		dispute := partial
		dispute.ReservationID = snapshot.Reservations[0].ReservationID
		dispute.AuditDisclosureDigest = strings.Repeat("12", 32)
		for _, rows := range [][]reconcileEvidenceItemFile{{partial, dispute}, {dispute, partial}} {
			writeJSONForTest(t, statePath, snapshot)
			for range 2 {
				report, err := reconcileEvidenceItems(t.Context(), store, rows)
				require.NoError(t, err)
				require.Equal(t, 2, report.RequiresReview)
			}
		}
		snapshot.Reservations[1].Status = privacyreservation.StatusSubmitted
		writeJSONForTest(t, statePath, snapshot)
		_, err = reconcileEvidenceItems(t.Context(), store, []reconcileEvidenceItemFile{dispute})
		require.NoError(t, err)
		require.NoError(t, runExportReport([]string{"-plan", planPath, "-state", statePath, "-out", exportPath}))
		require.NoError(t, readJSONFile(exportPath, &exported))
		require.Equal(t, privacypayroll.ItemStatusManualReview, exported.Items[0].Status)
		snapshot.Reservations[1].Status = privacyreservation.StatusConfirmedSpent
		snapshot.Operations[0].ExpectedAuditDisclosureDigest = "legacy-invalid"
		writeJSONForTest(t, statePath, snapshot)
		settlePayment()
		require.Equal(t, 2, settle.RequiresReview)
		require.NoError(t, runExportReport([]string{"-plan", planPath, "-state", statePath, "-out", exportPath}))
		require.NoError(t, readJSONFile(exportPath, &exported))
		require.Equal(t, privacypayroll.ItemStatusManualReview, exported.Items[0].Status)
	}
}

func TestSettleTransferBatchRejectsRecipientDeltaFromDifferentTx(t *testing.T) {
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "payroll.json")
	planPath := filepath.Join(dir, "plan.json")
	confirmedPath := filepath.Join(dir, "confirmed-plan.json")
	statePath := filepath.Join(dir, "reservation-state.json")
	txPath := filepath.Join(dir, "transfer-batch.json")
	beforePath := filepath.Join(dir, "recipient-before.json")
	afterPath := filepath.Join(dir, "recipient-after.json")
	payload := validPrepareNotesPayload()
	payload.TreasuryNotes[0].Amount = "70"
	writePayrollInput(t, inputPath, payload)
	require.NoError(t, runPlan([]string{"-input", inputPath, "-out", planPath}))
	require.NoError(t, runRun([]string{"-plan", planPath, "-state", statePath, "-out", confirmedPath}))
	confirmedBytes, err := os.ReadFile(confirmedPath)
	require.NoError(t, err)
	var confirmed privacypayroll.PayrollPlan
	require.NoError(t, json.Unmarshal(confirmedBytes, &confirmed))

	writeJSONForTest(t, txPath, settlementTxResultForItem("LIVE_TX_HASH", confirmed.Items[0], testRecipientCommitment, testAuditDigest))
	writeJSONForTest(t, beforePath, listNotesFile{Notes: []listNotesFileNote{}})
	writeJSONForTest(t, afterPath, listNotesFile{Notes: []listNotesFileNote{{Index: 1, Status: "spendable", Amount: "70", Nullifier: "recipient-note", TxHash: "OTHER_TX_HASH"}}})

	err = runSettleTransferBatch([]string{
		"-plan", planPath,
		"-state", statePath,
		"-tx", txPath,
		"-recipient-before", beforePath,
		"-recipient-after", afterPath,
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "LIVE_TX_HASH")
}

func TestRecipientNoteDeltaBindsRecipientAndOutput(t *testing.T) {
	dir := t.TempDir()
	before, after := filepath.Join(dir, "before.json"), filepath.Join(dir, "after.json")
	note := testRecipientScanNote(t)
	snapshot := listNotesFile{Notes: []listNotesFileNote{note}}
	writeJSONForTest(t, before, listNotesFile{})
	writeJSONForTest(t, after, snapshot)
	item := privacypayroll.PayrollPlanItem{RecipientAddress: testPayrollRecipientAddress(), Denom: "uclair", Amount: big.NewInt(70)}
	tx := settlementTxResultForItem(note.TxHash, item, testRecipientCommitment, "audit")
	check := func() error {
		_, err := verifyRecipientNoteDeltas([]privacypayroll.PayrollPlanItem{item}, tx, before, after)
		return err
	}
	require.NoError(t, check())
	item.RecipientAddress = "clairs1uwnerzqjukcmg56pqwe509jmfvsvdnd8j4k657d8c839f5rthu0q6d9yk3vda5wyhmvggjgkj94axzegkchypz0h3nx577vw3th7lpq7mwjed"
	require.ErrorContains(t, check(), "missing new recipient note")
	item.RecipientAddress = testPayrollRecipientAddress()
	writeJSONForTest(t, before, snapshot)
	require.ErrorContains(t, check(), "missing new recipient note")
	snapshot.Notes[0].Status = "spent"
	writeJSONForTest(t, before, snapshot)
	require.ErrorContains(t, check(), "missing new recipient note")
	writeJSONForTest(t, before, listNotesFile{})
	writeJSONForTest(t, after, snapshot)
	require.NoError(t, check())
	snapshot.Notes[0].Status = "spendable"
	snapshot.Notes[0].Note.Randomness = "2"
	writeJSONForTest(t, after, snapshot)
	require.ErrorContains(t, check(), "missing new recipient note")
}

func TestSettleTransferBatchRejectsInvalidEvidenceBeforeSettlement(t *testing.T) {
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "payroll.json")
	planPath := filepath.Join(dir, "plan.json")
	confirmedPath := filepath.Join(dir, "confirmed-plan.json")
	statePath := filepath.Join(dir, "reservation-state.json")
	txPath := filepath.Join(dir, "transfer-batch.json")
	payload := validPrepareNotesPayload()
	payload.TreasuryNotes[0].Amount = "70"
	writePayrollInput(t, inputPath, payload)
	require.NoError(t, runPlan([]string{"-input", inputPath, "-out", planPath}))
	require.NoError(t, runRun([]string{"-plan", planPath, "-state", statePath, "-out", confirmedPath}))
	confirmedBytes, err := os.ReadFile(confirmedPath)
	require.NoError(t, err)
	var confirmed privacypayroll.PayrollPlan
	require.NoError(t, json.Unmarshal(confirmedBytes, &confirmed))
	tx := settlementTxResultForItem("LIVE_TX_HASH", confirmed.Items[0], testRecipientCommitment, testAuditDigest)
	args := []string{"-plan", planPath, "-state", statePath, "-tx", txPath}
	for _, invalid := range []string{"", "ab", strings.Repeat("g", 64)} {
		tx.Items[0].AuditDisclosureDigest = invalid
		writeJSONForTest(t, txPath, tx)
		require.ErrorContains(t, runSettleTransferBatch(args), "audit_disclosure_digest")
	}
	tx.Items[0].AuditDisclosureDigest = testAuditDigest
	tx.Items[0].Nullifiers = []string{"different-nullifier"}
	writeJSONForTest(t, txPath, tx)

	require.ErrorContains(t, runSettleTransferBatch(args), "missing nullifier evidence")

	store, err := privacyreservation.OpenDurableFileStore(statePath)
	require.NoError(t, err)
	for _, note := range confirmed.Items[0].InputNotes {
		reservation, err := store.GetReservation(context.Background(), note.ReservationID)
		require.NoError(t, err)
		require.Equal(t, privacyreservation.StatusReserved, reservation.Status)
	}
}

func TestSettleTransferBatchResumesProofReadyAndSubmittedState(t *testing.T) {
	for _, tc := range []struct {
		name   string
		submit bool
	}{
		{name: "proof ready", submit: false},
		{name: "submitted", submit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			inputPath := filepath.Join(dir, "payroll.json")
			planPath := filepath.Join(dir, "plan.json")
			confirmedPath := filepath.Join(dir, "confirmed-plan.json")
			statePath := filepath.Join(dir, "reservation-state.json")
			txPath := filepath.Join(dir, "transfer-batch.json")
			beforePath := filepath.Join(dir, "recipient-before.json")
			afterPath := filepath.Join(dir, "recipient-after.json")
			settlePath := filepath.Join(dir, "settle.json")
			payload := validPrepareNotesPayload()
			payload.TreasuryNotes[0].Amount = "70"
			writePayrollInput(t, inputPath, payload)
			require.NoError(t, runPlan([]string{"-input", inputPath, "-out", planPath}))
			require.NoError(t, runRun([]string{"-plan", planPath, "-state", statePath, "-out", confirmedPath}))
			confirmedBytes, err := os.ReadFile(confirmedPath)
			require.NoError(t, err)
			var confirmed privacypayroll.PayrollPlan
			require.NoError(t, json.Unmarshal(confirmedBytes, &confirmed))
			tx := settlementTxResultForItem("LIVE_TX_HASH", confirmed.Items[0], testRecipientCommitment, testAuditDigest)
			writeJSONForTest(t, txPath, tx)
			markConfirmedPlanProofReadyForSettlement(t, statePath, confirmed, tx, tc.submit)
			writeJSONForTest(t, beforePath, listNotesFile{Notes: []listNotesFileNote{}})
			writeJSONForTest(t, afterPath, listNotesFile{Notes: []listNotesFileNote{testRecipientScanNote(t)}})

			require.NoError(t, runSettleTransferBatch([]string{
				"-plan", planPath,
				"-state", statePath,
				"-tx", txPath,
				"-recipient-before", beforePath,
				"-recipient-after", afterPath,
				"-out", settlePath,
			}))
			settleBytes, err := os.ReadFile(settlePath)
			require.NoError(t, err)
			var settle settleTransferBatchReport
			require.NoError(t, json.Unmarshal(settleBytes, &settle))
			require.Equal(t, 2, settle.TotalReservations)
			require.Equal(t, 0, settle.RequiresReview)
		})
	}
}

func TestSettleTransferBatchRollsBackProvingOnProofReadyFailure(t *testing.T) {
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "payroll.json")
	planPath := filepath.Join(dir, "plan.json")
	confirmedPath := filepath.Join(dir, "confirmed-plan.json")
	statePath := filepath.Join(dir, "reservation-state.json")
	txPath := filepath.Join(dir, "transfer-batch.json")
	beforePath := filepath.Join(dir, "recipient-before.json")
	afterPath := filepath.Join(dir, "recipient-after.json")
	payload := validPrepareNotesPayload()
	payload.TreasuryNotes[0].Amount = "70"
	payload.Items[0].ExpectedOutputCommitment = "expected-commitment"
	writePayrollInput(t, inputPath, payload)
	require.NoError(t, runPlan([]string{"-input", inputPath, "-out", planPath}))
	require.NoError(t, runRun([]string{"-plan", planPath, "-state", statePath, "-out", confirmedPath}))

	confirmedBytes, err := os.ReadFile(confirmedPath)
	require.NoError(t, err)
	var confirmed privacypayroll.PayrollPlan
	require.NoError(t, json.Unmarshal(confirmedBytes, &confirmed))
	writeJSONForTest(t, txPath, settlementTxResultForItem("LIVE_TX_HASH", confirmed.Items[0], testRecipientCommitment, testAuditDigest))
	writeJSONForTest(t, beforePath, listNotesFile{Notes: []listNotesFileNote{}})
	writeJSONForTest(t, afterPath, listNotesFile{Notes: []listNotesFileNote{testRecipientScanNote(t)}})

	err = runSettleTransferBatch([]string{
		"-plan", planPath,
		"-state", statePath,
		"-tx", txPath,
		"-recipient-before", beforePath,
		"-recipient-after", afterPath,
	})
	require.Error(t, err)

	store, err := privacyreservation.OpenDurableFileStore(statePath)
	require.NoError(t, err)
	for _, note := range confirmed.Items[0].InputNotes {
		reservation, err := store.GetReservation(context.Background(), note.ReservationID)
		require.NoError(t, err)
		require.Equal(t, privacyreservation.StatusReserved, reservation.Status)
	}
}

func TestParsePrivacyPolicyLabels(t *testing.T) {
	_, err := parsePrivacyPolicy("amount-from-to")
	require.NoError(t, err)
	_, err = parsePrivacyPolicy("unknown")
	require.Error(t, err)
}

// Commitment of the 70uclair list-notes fixture, also used by the V2 CLI output fixture.
const testRecipientCommitment = "01c1bb34030f965ddccfab587587a5a05859f5e060c5d66eeb0b828ecb73dfb4"

const testAuditDigest = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"

func testRecipientScanNote(t *testing.T) listNotesFileNote {
	t.Helper()
	keys, err := privacytypes.DecodeShieldedAddressBundle(testPayrollRecipientAddress())
	require.NoError(t, err)
	return listNotesFileNote{Index: 1, Status: "spendable", Amount: "70", TxHash: "live_tx_hash", Note: notejson.Note{
		SpendX: json.Number(keys.SpendPubKey.X.String()), SpendY: json.Number(keys.SpendPubKey.Y.String()),
		ViewX: json.Number(keys.ViewPubKey.X.String()), ViewY: json.Number(keys.ViewPubKey.Y.String()),
		Amount: "70", Asset: notejson.DecimalField(privacytypes.ComputeSecretAssetIDV1("uclair")), Randomness: "1",
	}}
}

func testPayrollRecipientAddress() string {
	return "clairs19x5u4mf4l4zqcpvr7d809fh4tjy5j50p2mwgky0nj38jpqpj7svndu3hqshu5e3s8w6pea5p30xek5p9flxjf7f44xh7cnfrlsd84pc7upgh3"
}

func validPrepareNotesPayload() prepareNotesFile {
	return prepareNotesFile{
		CompanyID:        "company-a",
		PayrollID:        "payroll-a",
		BatchID:          "batch-a",
		Denom:            "uclair",
		MaxMessagesPerTx: 20,
		Items: []payrollItemFile{{
			ItemID:           "item-1",
			EmployeeID:       "employee-1",
			RecipientAddress: testPayrollRecipientAddress(),
			Amount:           "70",
		}},
		TreasuryNotes: []treasuryNoteFile{
			{
				NoteID:             "large",
				OwnerKeyID:         "owner-a",
				NullifierLookupKey: "lookup-large",
				Denom:              "uclair",
				Amount:             "100",
			},
			{
				NoteID:             "zero",
				OwnerKeyID:         "owner-a",
				NullifierLookupKey: "lookup-zero",
				Denom:              "uclair",
				Amount:             "0",
			},
		},
	}
}

func writePayrollInput(t *testing.T, path string, payload prepareNotesFile) {
	t.Helper()
	writeJSONForTest(t, path, payload)
}

func writeJSONForTest(t *testing.T, path string, payload any) {
	t.Helper()
	bz, err := json.Marshal(payload)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, bz, 0o600))
}

func markConfirmedPlanSubmitted(t *testing.T, statePath string, plan privacypayroll.PayrollPlan) {
	t.Helper()
	ctx := context.Background()
	store, err := privacyreservation.OpenDurableFileStore(statePath)
	require.NoError(t, err)
	now := time.Date(2026, 7, 7, 12, 0, 0, 0, time.UTC)
	svc := privacyreservation.Service{Store: store, Now: func() time.Time { return now }}

	refs := make([]privacyreservation.SubmittedReservationRef, 0, len(plan.Items[0].InputNotes))
	for _, note := range plan.Items[0].InputNotes {
		lease, err := svc.AcquireLeaseForStatus(ctx, note.ReservationID, "test-broadcaster", privacyreservation.StatusReserved, time.Minute)
		require.NoError(t, err)
		_, err = svc.TransitionWithLease(ctx, note.ReservationID, lease.Token, privacyreservation.StatusReserved, privacyreservation.StatusProving)
		require.NoError(t, err)
		_, err = svc.TransitionWithLease(ctx, note.ReservationID, lease.Token, privacyreservation.StatusProving, privacyreservation.StatusProofReady)
		require.NoError(t, err)
		refs = append(refs, privacyreservation.SubmittedReservationRef{
			ReservationID: note.ReservationID,
			LeaseToken:    lease.Token,
		})
	}
	_, _, err = svc.MarkSubmittedBatch(ctx, refs, nil, privacyreservation.SubmittedReservationUpdate{
		TxHash:          "txhash",
		TxBytesHash:     "tx-bytes",
		SignDocHash:     "sign-doc",
		AccountSequence: 7,
	})
	require.NoError(t, err)
}

func settlementTxResultForItem(txHash string, item privacypayroll.PayrollPlanItem, outputCommitment string, auditDigest string) transferBatchResultFile {
	nullifiers := make([]string, 0, len(item.InputNotes))
	for _, note := range item.InputNotes {
		nullifiers = append(nullifiers, note.NullifierLookupKey)
	}
	amount := payrollItemCoinString(item)
	return transferBatchResultFile{
		TxHash:       txHash,
		Code:         0,
		MessageCount: 1,
		Amounts:      []string{amount},
		Items: []transferBatchResultItemFile{{
			Amount:                   amount,
			Nullifiers:               nullifiers,
			OutputCommitment:         outputCommitment,
			AuditDisclosureDigest:    auditDigest,
			SelfViewDisclosureDigest: item.DisclosurePolicy.ExpectedSelfViewDisclosureDigest,
		}},
	}
}

func markConfirmedPlanProofReadyForSettlement(t *testing.T, statePath string, plan privacypayroll.PayrollPlan, tx transferBatchResultFile, submit bool) {
	t.Helper()
	ctx := context.Background()
	store, err := privacyreservation.OpenDurableFileStore(statePath)
	require.NoError(t, err)
	now := time.Date(2026, 7, 7, 12, 0, 0, 0, time.UTC)
	svc := privacyreservation.Service{Store: store, Now: func() time.Time { return now }}
	item := plan.Items[0]
	txItem := tx.Items[0]
	refs := make([]privacyreservation.SubmittedReservationRef, 0, len(item.InputNotes))
	for _, note := range item.InputNotes {
		lease, err := svc.AcquireLeaseForStatus(ctx, note.ReservationID, "test-proof-worker", privacyreservation.StatusReserved, time.Minute)
		require.NoError(t, err)
		_, err = svc.TransitionWithLease(ctx, note.ReservationID, lease.Token, privacyreservation.StatusReserved, privacyreservation.StatusProving)
		require.NoError(t, err)
		refs = append(refs, privacyreservation.SubmittedReservationRef{
			ReservationID: note.ReservationID,
			LeaseToken:    lease.Token,
		})
	}
	_, _, err = svc.MarkProofReadyBatch(ctx, refs, privacyreservation.ProofReadyOperationUpdate{
		OperationID:                      item.OperationID,
		ExpectedOutputCommitment:         txItem.OutputCommitment,
		ExpectedDisclosureDigest:         txItem.AuditDisclosureDigest,
		ExpectedAuditDisclosureDigest:    txItem.AuditDisclosureDigest,
		ExpectedSelfViewDisclosureDigest: txItem.SelfViewDisclosureDigest,
	})
	require.NoError(t, err)
	if submit {
		_, _, err = svc.MarkSubmittedBatch(ctx, refs, []string{item.OperationID}, privacyreservation.SubmittedReservationUpdate{TxHash: tx.TxHash})
		require.NoError(t, err)
	}
}
