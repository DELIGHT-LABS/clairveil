package reservation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

const postgresIntegrationDSNEnv = "CLAIRVEIL_TEST_POSTGRES_DSN"

func TestSQLStoreSQLiteIntegrationGraphAtomicityAndRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reservations.db")
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)", path)
	runSQLStoreIntegration(t, SQLDialectSQLite, func(t *testing.T) *sql.DB {
		db, err := sql.Open("sqlite", dsn)
		require.NoError(t, err)
		db.SetMaxOpenConns(4)
		require.NoError(t, db.PingContext(context.Background()))
		return db
	})
}

func TestSQLStorePostgreSQLIntegrationGraphAtomicityAndRecovery(t *testing.T) {
	dsn := os.Getenv(postgresIntegrationDSNEnv)
	if dsn == "" {
		t.Skip(postgresIntegrationDSNEnv + " is required for the live PostgreSQL integration test")
	}
	runSQLStoreIntegration(t, SQLDialectPostgres, func(t *testing.T) *sql.DB {
		db, err := sql.Open("postgres", dsn)
		require.NoError(t, err)
		db.SetMaxOpenConns(4)
		require.NoError(t, db.PingContext(context.Background()))
		return db
	})
}

func runSQLStoreIntegration(t *testing.T, dialect SQLDialect, open func(*testing.T) *sql.DB) {
	t.Helper()
	ctx := context.Background()
	db := open(t)
	require.NoError(t, resetSQLIntegrationSchema(ctx, db, dialect))
	t.Cleanup(func() {
		if db == nil {
			return
		}
		if err := resetSQLIntegrationSchema(ctx, db, dialect); err != nil {
			t.Errorf("reset SQL integration schema: %v", err)
		}
		_ = db.Close()
	})
	require.NoError(t, InitSQLStore(ctx, db, dialect))
	store := &SQLStore{DB: db, Dialect: dialect}

	reservations, graph := testBatchOperationGraph("sql-integration-op", 3, 4)
	created, err := store.CreateBatchOperation(ctx, reservations, graph)
	require.NoError(t, err)
	require.Len(t, created.Inputs, 3)
	require.Len(t, created.Items, 4)
	require.Len(t, created.Evidence, 4)
	assertSQLGraphRowCounts(t, db, 3, 1, 3, 4, 4)

	require.NoError(t, installSQLPersistFailureTrigger(ctx, db, dialect))
	_, err = store.AcquireBatchOperationLease(ctx, graph.Operation.OperationID, "rollback-worker", "rollback-token", fixedNow().Add(time.Minute), fixedNow())
	require.ErrorContains(t, err, "forced batch operation persist failure")
	require.NoError(t, removeSQLPersistFailureTrigger(ctx, db, dialect))
	rolledBack, err := store.GetBatchOperation(ctx, graph.Operation.OperationID)
	require.NoError(t, err)
	require.Equal(t, OperationStatusPlanned, rolledBack.Operation.Status)
	require.Empty(t, rolledBack.Operation.LeaseToken)
	assertSQLGraphRowCounts(t, db, 3, 1, 3, 4, 4)

	require.NoError(t, db.Close())
	db = open(t)
	store = &SQLStore{DB: db, Dialect: dialect}
	reopened, err := store.GetBatchOperation(ctx, graph.Operation.OperationID)
	require.NoError(t, err)
	require.Equal(t, graph.Operation.OperationID, reopened.Operation.OperationID)
	require.Len(t, reopened.Inputs, 3)
	require.Len(t, reopened.Items, 4)
	require.Len(t, reopened.Evidence, 4)
	for i := range reopened.Inputs {
		require.Equal(t, i, reopened.Inputs[i].InputIndex)
	}
	for i := range reopened.Items {
		require.Equal(t, i, reopened.Items[i].OutputIndex)
		require.Equal(t, i, reopened.Evidence[i].OutputIndex)
	}

	conflict := testReservation("ordinary-conflict", "ordinary-note", "ordinary-operation")
	conflict.OwnerKeyID = reservations[0].OwnerKeyID
	conflict.NullifierLookupKey = reservations[0].NullifierLookupKey
	_, err = store.CreateReservation(ctx, conflict)
	require.ErrorIs(t, err, ErrActiveReservationExists)
	assertSQLGraphRowCounts(t, db, 3, 1, 3, 4, 4)

	concurrent := []NoteReservation{
		testReservation("concurrent-reservation-a", "concurrent-note-a", ""),
		testReservation("concurrent-reservation-b", "concurrent-note-b", ""),
	}
	for i := range concurrent {
		concurrent[i].OwnerKeyID = "concurrent-owner"
		concurrent[i].NullifierLookupKey = "concurrent-nullifier"
		concurrent[i].CreatedAt = fixedNow()
		concurrent[i].UpdatedAt = fixedNow()
	}
	start := make(chan struct{})
	results := make(chan error, len(concurrent))
	var workers sync.WaitGroup
	for i := range concurrent {
		reservation := concurrent[i]
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			_, createErr := store.CreateReservation(ctx, reservation)
			results <- createErr
		}()
	}
	close(start)
	workers.Wait()
	close(results)
	succeeded, conflicted := 0, 0
	for createErr := range results {
		switch {
		case createErr == nil:
			succeeded++
		case errors.Is(createErr, ErrActiveReservationExists):
			conflicted++
		default:
			t.Fatalf("unexpected concurrent reservation result: %v", createErr)
		}
	}
	require.Equal(t, 1, succeeded)
	require.Equal(t, 1, conflicted)
	assertSQLGraphRowCounts(t, db, 4, 1, 3, 4, 4)

	now := fixedNow().Add(10 * time.Minute)
	first, err := store.AcquireBatchOperationLease(ctx, graph.Operation.OperationID, "proof-worker-a", "lease-a", now.Add(time.Minute), now)
	require.NoError(t, err)
	require.Equal(t, "lease-a", first.LeaseToken)
	heartbeat, err := store.HeartbeatBatchOperationLease(ctx, graph.Operation.OperationID, first.LeaseToken, now.Add(3*time.Minute), now.Add(30*time.Second))
	require.NoError(t, err)
	require.Equal(t, now.Add(3*time.Minute), heartbeat.LeaseUntil)
	for _, reservation := range reservations {
		stored, getErr := store.GetReservation(ctx, reservation.ReservationID)
		require.NoError(t, getErr)
		require.Equal(t, first.LeaseToken, stored.LeaseToken)
		require.Equal(t, heartbeat.LastHeartbeatAt, stored.LastHeartbeatAt)
		require.Equal(t, heartbeat.LeaseUntil, stored.LeaseUntil)
	}
	_, err = store.AcquireBatchOperationLease(ctx, graph.Operation.OperationID, "proof-worker-b", "lease-b", now.Add(2*time.Minute), now.Add(90*time.Second))
	require.ErrorIs(t, err, ErrLeaseUnavailable)
	second, err := store.AcquireBatchOperationLease(ctx, graph.Operation.OperationID, "proof-worker-b", "lease-b", now.Add(6*time.Minute), now.Add(4*time.Minute))
	require.NoError(t, err)
	require.Equal(t, "lease-b", second.LeaseToken)
	for _, reservation := range reservations {
		stored, getErr := store.GetReservation(ctx, reservation.ReservationID)
		require.NoError(t, getErr)
		require.Equal(t, second.LeaseToken, stored.LeaseToken)
		require.Equal(t, second.LeaseUntil, stored.LeaseUntil)
	}

	_, err = store.CompareAndSetBatchOperationStatus(ctx, graph.Operation.OperationID, "lease-a", OperationStatusPlanned, OperationStatusProving, now.Add(4*time.Minute))
	require.ErrorIs(t, err, ErrLeaseMismatch)
	_, err = store.CompareAndSetBatchOperationStatus(ctx, graph.Operation.OperationID, second.LeaseToken, OperationStatusProofReady, OperationStatusProving, now.Add(4*time.Minute))
	require.ErrorIs(t, err, ErrCompareAndSetFailed)
	proving, err := store.CompareAndSetBatchOperationStatus(ctx, graph.Operation.OperationID, second.LeaseToken, OperationStatusPlanned, OperationStatusProving, now.Add(4*time.Minute))
	require.NoError(t, err)
	require.Equal(t, OperationStatusProving, proving.Status)

	observed := make([]ObservedOutputEvidence, len(graph.Evidence))
	for i, expected := range graph.Evidence {
		observed[i] = ObservedOutputEvidence{
			OutputIndex: expected.OutputIndex, Commitment: expected.Commitment,
			UserDisclosureDigest: expected.UserDisclosureDigest, FullDisclosureDigest: expected.FullDisclosureDigest,
			RecipientHash: expected.RecipientHash,
		}
	}
	spentIDs := make([]string, len(reservations))
	for i := range reservations {
		spentIDs[i] = reservations[i].ReservationID
	}
	reconciled, err := store.ReconcileBatchOperation(ctx, graph.Operation.OperationID, BatchReconcileUpdate{
		TxHash: "sql-live-tx", TxSucceeded: true, SpentReservationIDs: spentIDs, ObservedOutputs: observed,
	}, now.Add(5*time.Minute))
	require.NoError(t, err)
	require.Equal(t, OperationStatusSucceeded, reconciled.Operation.Status)
	for _, item := range reconciled.Items {
		require.Equal(t, BatchItemEvidenceSucceeded, item.EvidenceStatus)
	}

	require.NoError(t, db.Close())
	db = open(t)
	store = &SQLStore{DB: db, Dialect: dialect}
	final, err := store.GetBatchOperation(ctx, graph.Operation.OperationID)
	require.NoError(t, err)
	require.Equal(t, OperationStatusSucceeded, final.Operation.Status)
	require.Equal(t, "sql-live-tx", final.Operation.TxHash)
	for _, item := range final.Items {
		require.Equal(t, BatchItemEvidenceSucceeded, item.EvidenceStatus)
	}
	for _, reservation := range reservations {
		stored, getErr := store.GetReservation(ctx, reservation.ReservationID)
		require.NoError(t, getErr)
		require.Equal(t, StatusConfirmedSpent, stored.Status)
	}
	assertSQLGraphRowCounts(t, db, 4, 1, 3, 4, 4)
}

func assertSQLGraphRowCounts(t *testing.T, db *sql.DB, reservations, operations, inputs, items, evidence int) {
	t.Helper()
	for table, expected := range map[string]int{
		"note_reservations":        reservations,
		"batch_operations":         operations,
		"batch_operation_inputs":   inputs,
		"payroll_item_outputs":     items,
		"expected_output_evidence": evidence,
	} {
		var count int
		require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM "+table).Scan(&count))
		require.Equal(t, expected, count, table)
	}
}

func installSQLPersistFailureTrigger(ctx context.Context, db *sql.DB, dialect SQLDialect) error {
	if dialect == SQLDialectPostgres {
		if _, err := db.ExecContext(ctx, `CREATE OR REPLACE FUNCTION clairveil_test_fail_batch_insert() RETURNS trigger AS $body$
BEGIN
  RAISE EXCEPTION 'forced batch operation persist failure';
END;
$body$ LANGUAGE plpgsql`); err != nil {
			return err
		}
		_, err := db.ExecContext(ctx, `CREATE TRIGGER clairveil_test_fail_batch_insert
BEFORE INSERT ON batch_operations
FOR EACH ROW EXECUTE FUNCTION clairveil_test_fail_batch_insert()`)
		return err
	}
	_, err := db.ExecContext(ctx, `CREATE TRIGGER clairveil_test_fail_batch_insert
BEFORE INSERT ON batch_operations
BEGIN
  SELECT RAISE(ABORT, 'forced batch operation persist failure');
END`)
	return err
}

func removeSQLPersistFailureTrigger(ctx context.Context, db *sql.DB, dialect SQLDialect) error {
	if dialect == SQLDialectPostgres {
		if _, err := db.ExecContext(ctx, "DROP TRIGGER IF EXISTS clairveil_test_fail_batch_insert ON batch_operations"); err != nil {
			return err
		}
		_, err := db.ExecContext(ctx, "DROP FUNCTION IF EXISTS clairveil_test_fail_batch_insert()")
		return err
	}
	_, err := db.ExecContext(ctx, "DROP TRIGGER IF EXISTS clairveil_test_fail_batch_insert")
	return err
}

func resetSQLIntegrationSchema(ctx context.Context, db *sql.DB, dialect SQLDialect) error {
	tables := []string{
		"expected_output_evidence", "payroll_item_outputs", "batch_operation_inputs", "batch_operations",
		"note_reservations", "payroll_operations", "batch_operation_store_meta", "reservation_store_locks",
	}
	for _, table := range tables {
		statement := "DROP TABLE IF EXISTS " + table
		if dialect == SQLDialectPostgres {
			statement += " CASCADE"
		}
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	if dialect == SQLDialectPostgres {
		_, err := db.ExecContext(ctx, "DROP FUNCTION IF EXISTS clairveil_test_fail_batch_insert()")
		return err
	}
	return nil
}

type reconcileTestAdapter struct {
	name     string
	newStore func(*testing.T) Store
}

func reconcileTestAdapters() []reconcileTestAdapter {
	return []reconcileTestAdapter{
		{"memory", func(*testing.T) Store { return NewMemoryStore() }},
		{"file", func(t *testing.T) Store {
			store, err := OpenDurableFileStore(filepath.Join(t.TempDir(), "state.json"))
			require.NoError(t, err)
			return store
		}},
		{"sqlite", func(t *testing.T) Store {
			db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "state.db"))
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })
			require.NoError(t, InitSQLStore(context.Background(), db, SQLDialectSQLite))
			return &SQLStore{DB: db, Dialect: SQLDialectSQLite}
		}},
	}
}

// Capture the operation before its first sibling commits, then apply the
// second sibling's status update from that stale read through each adapter.
func TestReconcileCASPreservesSiblingTerminalOperationAcrossAdapters(t *testing.T) {
	for _, adapter := range reconcileTestAdapters() {
		t.Run(adapter.name, func(t *testing.T) {
			for _, tc := range []struct {
				first, stale, final OperationStatus
				wantSecond          ReservationStatus
			}{
				{OperationStatusConflictSpent, OperationStatusSucceeded, OperationStatusConflictSpent, StatusConfirmedSpent},
				{OperationStatusSucceeded, OperationStatusConflictSpent, OperationStatusSucceeded, StatusManualReview},
				{OperationStatusFailed, OperationStatusConflictSpent, OperationStatusConflictSpent, StatusConfirmedSpent},
				{OperationStatusFailed, OperationStatusSucceeded, OperationStatusSucceeded, StatusConfirmedSpent},
				{OperationStatusSucceeded, OperationStatusFailed, OperationStatusSucceeded, StatusManualReview},
				{OperationStatusConflictSpent, OperationStatusFailed, OperationStatusConflictSpent, StatusFailed},
				{OperationStatusFailed, OperationStatusFailed, OperationStatusFailed, StatusFailed},
			} {
				t.Run(string(tc.first)+"-"+string(tc.stale), func(t *testing.T) {
					ctx := context.Background()
					store := adapter.newStore(t)
					svc := Service{Store: store, Now: fixedNow}
					secondary := testReservation("r2", "note-b", "op-a")
					secondary.NullifierLookupKey = "lookup-b"
					_, err := svc.ReserveBatch(ctx, []ReserveInput{
						{Reservation: testReservation("r1", "note-a", "op-a"), Operation: &PayrollOperation{OperationID: "op-a"}},
						{Reservation: secondary},
					})
					require.NoError(t, err)
					submitReservationsForReconcile(t, ctx, svc, "r1", "r2")
					stale, err := store.GetOperation(ctx, "op-a")
					require.NoError(t, err)
					first := *stale
					first.Status = tc.first
					inputStatus := func(target OperationStatus) ReservationStatus {
						if target == OperationStatusFailed {
							return StatusFailed
						}
						return StatusConfirmedSpent
					}
					firstInput, partial, err := store.CompareAndSetReservationStatusWithOperation(ctx, "r1", StatusSubmitted, inputStatus(first.Status), &first, fixedNow())
					require.NoError(t, err)
					require.Equal(t, inputStatus(first.Status), firstInput.Status)
					if tc.first == OperationStatusFailed {
						require.Equal(t, OperationStatusSubmitted, partial.Status)
					}
					stale.Status = tc.stale
					if tc.first == OperationStatusSucceeded && tc.stale == OperationStatusFailed {
						_, _, err := store.CompareAndSetReservationStatusWithOperation(ctx, "r1", StatusSubmitted, StatusFailed, stale, fixedNow())
						require.ErrorIs(t, err, ErrCompareAndSetFailed)
						dispute := *stale
						dispute.PaymentEvidenceConflict = true
						_, _, err = store.CompareAndSetReservationStatusWithOperation(ctx, "r1", StatusSubmitted, StatusSubmitted, &dispute, fixedNow())
						require.ErrorIs(t, err, ErrCompareAndSetFailed)
					}
					second, returned, err := store.CompareAndSetReservationStatusWithOperation(ctx, "r2", StatusSubmitted, inputStatus(stale.Status), stale, fixedNow())
					require.NoError(t, err)
					require.Equal(t, tc.wantSecond, second.Status)
					require.Equal(t, tc.final, returned.Status)
					persisted, err := store.GetOperation(ctx, "op-a")
					require.NoError(t, err)
					require.Equal(t, tc.final, persisted.Status)
					contradictoryOutcomes := (tc.first == OperationStatusFailed && tc.stale == OperationStatusSucceeded) ||
						(tc.first == OperationStatusSucceeded && tc.stale == OperationStatusFailed)
					require.Equal(t, contradictoryOutcomes, persisted.PaymentEvidenceConflict)
				})
			}
		})
	}
}

func TestReconcileChecksWriteSnapshotAcrossAdapters(t *testing.T) {
	for _, adapter := range reconcileTestAdapters() {
		t.Run(adapter.name, func(t *testing.T) {
			for _, tc := range []struct {
				name  string
				retry bool
			}{
				{"new-broadcast", false},
				{"new-broadcast", true},
				{"lease-takeover", false},
				{"lease-takeover", true},
				{"payment-attribution", false},
				{"partial-output-repin", false},
				{"embedded-success", false},
				{"sql-rollback", false},
			} {
				if tc.name == "sql-rollback" && adapter.name != "sqlite" {
					continue
				}
				name := tc.name
				if tc.retry {
					name += "-on-retry"
				}
				t.Run(name, func(t *testing.T) {
					ctx := context.Background()
					store := adapter.newStore(t)
					peer := store
					if file, ok := store.(*DurableFileStore); ok {
						reopened, err := OpenDurableFileStore(file.Path())
						require.NoError(t, err)
						peer = reopened
					}
					worker := Service{Store: peer, Now: fixedNow}
					evidence := OperationEvidence{
						TxHash: "txhash", TxSucceeded: true, NullifierSpent: true, BatchItemIndexKnown: true,
						OutputCommitment: "commitment-a", AuditDisclosureDigest: strings.Repeat("ab", 32),
						RecipientHash: "recipient-a", AmountHash: "amount-a", Denom: "uclair",
					}
					_, err := worker.Reserve(ctx, ReserveInput{
						Reservation: testReservation("r1", "note-a", "op-a"),
						Operation: &PayrollOperation{
							OperationID: "op-a", BatchItemIndexKnown: true,
							ExpectedOutputCommitment: evidence.OutputCommitment, ExpectedAuditDisclosureDigest: evidence.AuditDisclosureDigest,
							ExpectedRecipientHash: evidence.RecipientHash, ExpectedAmountHash: evidence.AmountHash, ExpectedDenom: evidence.Denom,
						},
					})
					require.NoError(t, err)
					submitReservationForReconcile(t, ctx, worker, "r1")
					if !tc.retry {
						_, err = worker.Reconcile(ctx, "r1", OperationEvidence{})
						require.NoError(t, err)
					}

					var wantNote *NoteReservation
					var wantOp *PayrollOperation
					snapshot := func() {
						wantNote, err = peer.GetReservation(ctx, "r1")
						require.NoError(t, err)
						wantOp, err = peer.GetOperation(ctx, "op-a")
						require.NoError(t, err)
					}
					observed := evidence
					if tc.name == "partial-output-repin" {
						observed = OperationEvidence{
							TxHash: evidence.TxHash, TxKnown: true, BatchItemIndexKnown: true,
							OutputCommitment: "new-commitment",
						}
					}
					reader := Service{Store: struct{ Store }{store}, Now: fixedNow}
					attempts := 0
					reader.Store = reconcileCASHookStore{Store: reader.Store, beforeCAS: func() error {
						attempts++
						if tc.retry && attempts == 1 {
							_, err := worker.Reconcile(ctx, "r1", OperationEvidence{})
							require.NoError(t, err)
							return nil
						}
						switch tc.name {
						case "new-broadcast":
							_, err := worker.Transition(ctx, "r1", StatusUnknown, StatusReplanRequired)
							require.NoError(t, err)
							_, err = worker.Transition(ctx, "r1", StatusReplanRequired, StatusReserved)
							require.NoError(t, err)
							lease := markReservationProofReadyForReconcile(t, ctx, worker, "r1")
							_, _, err = worker.MarkBroadcastUnknownBatch(ctx, []SubmittedReservationRef{{ReservationID: "r1", LeaseToken: lease.Token}}, nil,
								BroadcastAttemptUpdate{TxHash: "new-tx", TxBytesHash: "new-bytes", SignDocHash: "new-sign-doc", AccountSequence: 2})
							require.NoError(t, err)
						case "lease-takeover":
							priorWorker := Service{Store: peer, Now: func() time.Time { return fixedNow().Add(-2 * time.Minute) }}
							_, err := priorWorker.AcquireLeaseForStatus(ctx, "r1", "old-worker", StatusUnknown, time.Minute)
							require.NoError(t, err)
							_, err = worker.AcquireLeaseForStatus(ctx, "r1", "new-worker", StatusUnknown, time.Minute)
							require.NoError(t, err)
						case "payment-attribution", "partial-output-repin", "embedded-success":
							op, err := peer.GetOperation(ctx, "op-a")
							require.NoError(t, err)
							switch tc.name {
							case "payment-attribution":
								op.PayrollID = "linked-payroll"
							case "partial-output-repin":
								op.ExpectedOutputCommitment = observed.OutputCommitment
							case "embedded-success":
								op.EncryptedExpectedAmount = []byte("new ciphertext")
							}
							_, err = peer.UpdateOperation(ctx, *op)
							require.NoError(t, err)
						case "sql-rollback":
							db := store.(*SQLStore).DB
							_, err := db.ExecContext(ctx, `CREATE TRIGGER fail_scoped_reconcile
BEFORE INSERT ON note_reservations
BEGIN
  SELECT RAISE(ABORT, 'forced reservation persist failure');
END`)
							require.NoError(t, err)
						}
						snapshot()
						return nil
					}}

					result, err := reader.Reconcile(ctx, "r1", observed)
					switch tc.name {
					case "embedded-success":
						require.NoError(t, err)
						require.Equal(t, StatusConfirmedSpent, result.ReservationStatus)
						require.Equal(t, OperationStatusSucceeded, result.OperationStatus)
						wantNote.Status, wantOp.Status = StatusConfirmedSpent, OperationStatusSucceeded
					case "sql-rollback":
						require.ErrorContains(t, err, "forced reservation persist failure")
					default:
						require.ErrorIs(t, err, ErrCompareAndSetFailed)
					}
					wantAttempts := 1
					if tc.retry {
						wantAttempts++
					}
					require.Equal(t, wantAttempts, attempts)
					note, err := store.GetReservation(ctx, "r1")
					require.NoError(t, err)
					require.Equal(t, wantNote, note)
					op, err := store.GetOperation(ctx, "op-a")
					require.NoError(t, err)
					require.Equal(t, wantOp, op)
				})
			}
		})
	}
}
