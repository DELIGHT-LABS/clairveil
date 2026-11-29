package reservation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDurableFileStorePersistsReservationOperationAndLease(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "reservation-state.json")
	store, err := OpenDurableFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	svc := Service{Store: store, Now: fixedNow}

	created, err := svc.Reserve(ctx, ReserveInput{
		Reservation: testReservation("r1", "note-a", "op-a"),
		Operation:   &PayrollOperation{OperationID: "op-a", Status: OperationStatusPlanned},
	})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := svc.AcquireLeaseForStatus(ctx, created.ReservationID, "worker-a", StatusReserved, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.TransitionWithLease(ctx, created.ReservationID, lease.Token, StatusReserved, StatusProving); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected state file mode 0600, got %s", info.Mode().Perm())
	}

	reopened, err := OpenDurableFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	reopenedReservation, err := reopened.GetReservation(ctx, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if reopenedReservation.Status != StatusProving || reopenedReservation.LeaseToken != lease.Token {
		t.Fatalf("expected reopened proving reservation with lease, got %+v", reopenedReservation)
	}
	reopenedOperation, err := reopened.GetOperation(ctx, "op-a")
	if err != nil {
		t.Fatal(err)
	}
	if reopenedOperation.Status != OperationStatusPlanned || reopenedOperation.ReservationID != "r1" {
		t.Fatalf("expected reopened linked operation, got %+v", reopenedOperation)
	}
}

func TestDurableFileStoreRollsBackMemoryWhenPersistFails(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "reservation-state.json")
	store, err := OpenDurableFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	svc := Service{Store: store, Now: fixedNow}

	created, err := svc.Reserve(ctx, ReserveInput{
		Reservation: testReservation("r1", "note-a", "op-a"),
		Operation:   &PayrollOperation{OperationID: "op-a", Status: OperationStatusPlanned},
	})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := svc.AcquireLeaseForStatus(ctx, created.ReservationID, "worker-a", StatusReserved, time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := svc.TransitionWithLease(canceledCtx, created.ReservationID, lease.Token, StatusReserved, StatusProving); err == nil {
		t.Fatal("expected canceled persist to fail")
	}

	reservation, err := store.GetReservation(ctx, created.ReservationID)
	if err != nil {
		t.Fatal(err)
	}
	if reservation.Status != StatusReserved || reservation.LeaseToken != lease.Token {
		t.Fatalf("expected in-memory state rolled back to reserved lease, got %+v", reservation)
	}
	reopened, err := OpenDurableFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	reopenedReservation, err := reopened.GetReservation(ctx, created.ReservationID)
	if err != nil {
		t.Fatal(err)
	}
	if reopenedReservation.Status != StatusReserved || reopenedReservation.LeaseToken != lease.Token {
		t.Fatalf("expected persisted state to remain reserved lease, got %+v", reopenedReservation)
	}
}

func TestDurableFileStoreOpenMissingPathDoesNotCreateFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reservation-state.json")
	if _, err := OpenDurableFileStore(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected open to leave missing state path absent, got %v", err)
	}
}

func TestDurableFileStoreStaleEmptyOpenDoesNotClobberCreatedState(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "reservation-state.json")
	staleEmptyStore, err := OpenDurableFileStore(path)
	if err != nil {
		t.Fatal(err)
	}

	creatorStore, err := OpenDurableFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	creatorSvc := Service{Store: creatorStore, Now: fixedNow}
	if _, err := creatorSvc.Reserve(ctx, ReserveInput{
		Reservation: testReservation("r1", "note-a", "op-a"),
		Operation:   &PayrollOperation{OperationID: "op-a", Status: OperationStatusPlanned},
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := staleEmptyStore.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenDurableFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.GetReservation(ctx, "r1"); err != nil {
		t.Fatalf("expected created reservation to remain after stale empty refresh: %v", err)
	}
}

func TestDurableFileStoreRejectsStaleCrossProcessMutation(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "reservation-state.json")
	store, err := OpenDurableFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	svc := Service{Store: store, Now: fixedNow}
	created, err := svc.Reserve(ctx, ReserveInput{
		Reservation: testReservation("r1", "note-a", "op-a"),
		Operation:   &PayrollOperation{OperationID: "op-a", Status: OperationStatusPlanned},
	})
	if err != nil {
		t.Fatal(err)
	}

	firstStore, err := OpenDurableFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	secondStore, err := OpenDurableFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	firstSvc := Service{Store: firstStore, Now: fixedNow}
	secondSvc := Service{Store: secondStore, Now: fixedNow}

	firstLease, err := firstSvc.AcquireLeaseForStatus(ctx, created.ReservationID, "worker-a", StatusReserved, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := secondSvc.AcquireLeaseForStatus(ctx, created.ReservationID, "worker-b", StatusReserved, time.Minute); !errors.Is(err, ErrLeaseUnavailable) {
		t.Fatalf("expected stale store mutation to observe existing lease, got %v", err)
	}

	reopened, err := OpenDurableFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	reservation, err := reopened.GetReservation(ctx, created.ReservationID)
	if err != nil {
		t.Fatal(err)
	}
	if reservation.LeaseOwner != "worker-a" || reservation.LeaseToken != firstLease.Token {
		t.Fatalf("expected first lease to remain durable, got %+v", reservation)
	}
	staleReservation, err := secondStore.GetReservation(ctx, created.ReservationID)
	if err != nil {
		t.Fatal(err)
	}
	if staleReservation.LeaseOwner != "worker-a" || staleReservation.LeaseToken != firstLease.Token {
		t.Fatalf("expected stale store memory refresh, got %+v", staleReservation)
	}
}

func TestDurableFileStorePersistsReconcileResult(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "reservation-state.json")
	store, err := OpenDurableFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	svc := Service{Store: store, Now: fixedNow}
	_, err = svc.Reserve(ctx, ReserveInput{
		Reservation: testReservation("r1", "note-a", "op-a"),
		Operation: &PayrollOperation{
			OperationID:              "op-a",
			ExpectedOutputCommitment: "commitment-a",
			ExpectedDisclosureDigest: "digest-a",
			ExpectedRecipientHash:    "recipient-a",
			ExpectedAmountHash:       "amount-a",
			ExpectedDenom:            "uclair",
			Status:                   OperationStatusPlanned,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	submitReservationForReconcile(t, ctx, svc, "r1")

	result, err := svc.Reconcile(ctx, "r1", OperationEvidence{
		NullifierSpent:   true,
		TxHash:           "txhash",
		OutputCommitment: "commitment-a",
		DisclosureDigest: "digest-a",
		RecipientHash:    "recipient-a",
		AmountHash:       "amount-a",
		Denom:            "uclair",
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.OperationStatus != OperationStatusSucceeded || result.ReservationStatus != StatusConfirmedSpent {
		t.Fatalf("expected successful reconcile, got %+v", result)
	}

	reopened, err := OpenDurableFileStore(path)
	if err != nil {
		t.Fatal(err)
	}
	reservation, err := reopened.GetReservation(ctx, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if reservation.Status != StatusConfirmedSpent {
		t.Fatalf("expected persisted confirmed reservation, got %s", reservation.Status)
	}
	operation, err := reopened.GetOperation(ctx, "op-a")
	if err != nil {
		t.Fatal(err)
	}
	if operation.Status != OperationStatusSucceeded {
		t.Fatalf("expected persisted succeeded operation, got %s", operation.Status)
	}
}

func TestDurableFileStoreCancelsWaitingForLocks(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.json")
	store, err := OpenDurableFileStore(path)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		hold func(*testing.T)
	}{
		{
			name: "same store",
			hold: func(t *testing.T) {
				if err := store.lock(ctx); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(store.unlock)
			},
		},
		{
			name: "separate file descriptor",
			hold: func(t *testing.T) {
				file, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = file.Close() })
				if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
					t.Fatal(err)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.hold(t)
			waitCtx, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
			defer cancel()
			result := make(chan error, 1)
			go func() {
				_, err := store.Snapshot(waitCtx)
				result <- err
			}()
			select {
			case err := <-result:
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("expected deadline error, got %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("state lookup did not return while lock was held")
			}
		})
	}

	if _, err := store.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestDurableFileStoreKeepsPaymentConflictAcrossReopen(t *testing.T) {
	success := OperationEvidence{
		TxHash: "txhash", TxSucceeded: true, NullifierSpent: true, BatchItemIndexKnown: true,
		OutputCommitment: strings.Repeat("ab", 32), AuditDisclosureDigest: strings.Repeat("cd", 32),
		RecipientHash: "recipient-a", AmountHash: "amount-a", Denom: "uclair",
	}
	unknown := OperationEvidence{}
	failure := OperationEvidence{TxHash: "txhash", TxFailed: true, NullifierStatusKnown: true}
	failureWithOtherIndex := failure
	failureWithOtherIndex.BatchItemIndex, failureWithOtherIndex.BatchItemIndexKnown = 1, true
	wrongTx := failure
	wrongTx.TxHash = "other-tx"
	wrongIndex := success
	wrongIndex.BatchItemIndex = 1
	auditConflict := success
	auditConflict.AuditDisclosureDigest = strings.Repeat("ef", 32)
	auditOtherTx := auditConflict
	auditOtherTx.TxHash = "other-tx"
	auditOtherIndex := auditConflict
	auditOtherIndex.BatchItemIndex = 1
	partialConflict := OperationEvidence{
		TxHash: "txhash", TxKnown: true, BatchItemIndexKnown: true, OutputCommitment: strings.Repeat("12", 32),
	}
	partialWrongIndex := partialConflict
	partialWrongIndex.BatchItemIndex = 1
	for _, tc := range []struct {
		name, secondID   string
		first, second    OperationEvidence
		staleRead        bool
		wantConflictFlag bool
	}{
		{"failure-then-success-same-input", "r1", failure, success, false, true},
		{"success-then-failure-same-input", "r1", success, failure, false, true},
		{"failure-then-success-sibling", "r2", failure, success, false, true},
		{"success-then-failure-sibling", "r2", success, failure, false, true},
		{"tx-wide-failure-with-other-index", "r2", success, failureWithOtherIndex, false, true},
		{"success-then-sibling-audit-conflict", "r2", success, auditConflict, false, true},
		{"failure-then-success-with-other-index", "r1", failure, wrongIndex, false, false},
		{"success-then-failure-with-other-hash", "r2", success, wrongTx, false, false},
		{"concurrent-failure-first-same-input", "r1", failure, success, true, true},
		{"concurrent-success-first-same-input", "r1", success, failure, true, true},
		{"concurrent-failure-first-sibling", "r2", failure, success, true, true},
		{"concurrent-success-first-sibling", "r2", success, failure, true, true},
		{"concurrent-success-before-audit-conflict-same-input", "r1", success, auditConflict, true, true},
		{"concurrent-unknown-then-success-before-audit-conflict", "r1", unknown, auditConflict, true, true},
		{"concurrent-audit-conflict-before-success-same-input", "r1", auditConflict, success, true, false},
		{"concurrent-success-before-audit-conflict-sibling", "r2", success, auditConflict, true, true},
		{"concurrent-audit-conflict-before-success-sibling", "r2", auditConflict, success, true, false},
		{"concurrent-success-before-audit-other-tx", "r1", success, auditOtherTx, true, false},
		{"concurrent-success-before-audit-other-index", "r1", success, auditOtherIndex, true, false},
		{"concurrent-success-before-audit-other-tx-sibling", "r2", success, auditOtherTx, true, false},
		{"concurrent-success-before-audit-other-index-sibling", "r2", success, auditOtherIndex, true, false},
		{"concurrent-repeat-success", "r1", success, success, true, false},
		{"partial-then-success-same-input", "r1", partialConflict, success, false, true},
		{"success-then-partial-same-input", "r1", success, partialConflict, false, true},
		{"partial-then-success-sibling", "r2", partialConflict, success, false, true},
		{"success-then-partial-sibling", "r2", success, partialConflict, false, true},
		{"success-then-partial-with-other-index", "r1", success, partialWrongIndex, false, false},
		{"concurrent-success-before-partial-same-input", "r1", success, partialConflict, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			path := filepath.Join(t.TempDir(), "state.json")
			store, err := OpenDurableFileStore(path)
			require.NoError(t, err)
			svc := Service{Store: store, Now: fixedNow}
			secondary := testReservation("r2", "note-b", "op-a")
			secondary.NullifierLookupKey = "lookup-b"
			_, err = store.CreateReservationBatch(ctx, []NoteReservation{
				testReservation("r1", "note-a", "op-a"), secondary,
			}, []PayrollOperation{{
				OperationID:              "op-a",
				ExpectedOutputCommitment: strings.ToUpper(success.OutputCommitment),
				ExpectedDisclosureDigest: success.AuditDisclosureDigest,
				ExpectedRecipientHash:    success.RecipientHash,
				ExpectedAmountHash:       success.AmountHash,
				ExpectedDenom:            success.Denom,
				BatchItemIndexKnown:      true,
				Status:                   OperationStatusPlanned,
			}})
			require.NoError(t, err)
			submitReservationsForReconcile(t, ctx, svc, "r1", "r2")

			applyFirst := func() {
				initial, err := svc.Reconcile(ctx, "r1", tc.first)
				require.NoError(t, err)
				require.Equal(t, tc.first == partialConflict || tc.first == auditConflict, initial.RequiresReview)
				if tc.first == partialConflict {
					require.Equal(t, StatusSubmitted, initial.ReservationStatus)
					require.Equal(t, OperationStatusSubmitted, initial.OperationStatus)
				}
				if tc.staleRead && tc.secondID == "r1" && tc.first == success {
					sibling, err := svc.Reconcile(ctx, "r2", success)
					require.NoError(t, err)
					require.Equal(t, StatusConfirmedSpent, sibling.ReservationStatus)
					require.False(t, sibling.RequiresReview)
				}
			}
			second := svc
			casAttempts := 0
			if tc.staleRead {
				second.Store = reconcileCASHookStore{Store: store, beforeCAS: func() error {
					casAttempts++
					if casAttempts == 1 {
						applyFirst()
					} else if casAttempts == 2 && tc.first == unknown {
						for _, id := range []string{"r1", "r2"} {
							settled, err := svc.Reconcile(ctx, id, success)
							require.NoError(t, err)
							require.Equal(t, StatusConfirmedSpent, settled.ReservationStatus)
							require.False(t, settled.RequiresReview)
						}
					}
					return nil
				}}
			} else {
				applyFirst()
			}
			disputed, err := second.Reconcile(ctx, tc.secondID, tc.second)
			if tc.first == unknown {
				require.Equal(t, 3, casAttempts)
			}
			unrelatedAudit := tc.second == auditOtherTx || tc.second == auditOtherIndex
			if unrelatedAudit {
				require.ErrorIs(t, err, ErrCompareAndSetFailed)
			} else {
				require.NoError(t, err)
				repeatSuccess := tc.first == success && tc.second == success
				require.Equal(t, !repeatSuccess, disputed.RequiresReview)
				if repeatSuccess || (tc.staleRead && tc.second == auditConflict && tc.secondID == "r1") {
					require.Equal(t, StatusConfirmedSpent, disputed.ReservationStatus)
					require.Equal(t, OperationStatusSucceeded, disputed.OperationStatus)
				}
			}
			if tc.second == partialConflict {
				wantStatus := StatusSubmitted
				if tc.secondID == "r1" {
					wantStatus = StatusConfirmedSpent
				}
				require.Equal(t, wantStatus, disputed.ReservationStatus)
				require.Equal(t, OperationStatusSucceeded, disputed.OperationStatus)
			}

			reopened, err := OpenDurableFileStore(path)
			require.NoError(t, err)
			svc.Store = reopened
			operation, err := reopened.GetOperation(ctx, "op-a")
			require.NoError(t, err)
			require.Equal(t, tc.wantConflictFlag, operation.PaymentEvidenceConflict)
			if tc.first == auditConflict {
				require.Equal(t, OperationStatusConflictSpent, operation.Status)
			}
			for _, id := range []string{"r1", "r2"} {
				replay := success
				if tc.first.TxFailed {
					replay = failure
				}
				replayed, err := svc.Reconcile(ctx, id, replay)
				require.NoError(t, err)
				require.Equal(t, tc.wantConflictFlag || tc.first == auditConflict, replayed.RequiresReview)
				if tc.wantConflictFlag {
					require.Equal(t, conflictingPaymentEvidenceReason, replayed.Reason)
				}
			}
		})
	}
}

type reconcileCASHookStore struct {
	Store
	beforeCAS func() error
}

func (s reconcileCASHookStore) CompareAndSetReservationStatusWithOperation(ctx context.Context, id string, from, to ReservationStatus, operation *PayrollOperation, now time.Time) (*NoteReservation, *PayrollOperation, error) {
	if err := s.beforeCAS(); err != nil {
		return nil, nil, err
	}
	return s.Store.CompareAndSetReservationStatusWithOperation(ctx, id, from, to, operation, now)
}
