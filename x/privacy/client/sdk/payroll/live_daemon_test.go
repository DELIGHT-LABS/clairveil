package payroll

import (
	"context"
	"errors"
	"math/big"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	privacyreservation "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/reservation"
)

func TestLiveDaemonRunsInjectedProofBroadcastAndScan(t *testing.T) {
	t.Run("unlimited", func(t *testing.T) { testLiveDaemonProofBroadcastAndScan(t, 0) })
	t.Run("limited", func(t *testing.T) { testLiveDaemonProofBroadcastAndScan(t, 3) })
}

func testLiveDaemonProofBroadcastAndScan(t *testing.T, maxOperations int) {
	t.Helper()
	ctx := context.Background()
	store := &listCountingLiveStore{MemoryStore: privacyreservation.NewMemoryStore()}
	reservationService := privacyreservation.Service{Store: store, Now: testNow}
	planner := Service{Reservation: reservationService, Now: testNow}

	input := testPayrollInput()
	input.Items[0].Amount = big.NewInt(70)
	plan, err := planner.CreatePlan(ctx, input, []TreasuryNote{
		testTreasuryNote("large", "uclair", 100, false, ""),
		testTreasuryNote("zero", "uclair", 0, false, ""),
	})
	require.NoError(t, err)
	confirmed, err := planner.ConfirmPlan(ctx, *plan)
	require.NoError(t, err)

	report, err := (LiveDaemon{
		Reservation:   reservationService,
		Executor:      testLiveExecutor{item: confirmed.Items[0]},
		MaxOperations: maxOperations,
		LeaseOwner:    "live-worker-a",
		LeaseTTL:      time.Minute,
		Now:           testNow,
	}).RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, "live", report.Mode)
	require.Equal(t, 1, report.ProofReady)
	require.Equal(t, 1, report.Submitted)
	require.Equal(t, 2, report.Reconciled)
	require.Equal(t, 0, report.RequiresReview)
	require.Equal(t, 7, store.listReads)

	operation, err := store.GetOperation(ctx, confirmed.Items[0].OperationID)
	require.NoError(t, err)
	require.Equal(t, privacyreservation.OperationStatusSucceeded, operation.Status)
	require.Equal(t, "commitment-a", operation.ExpectedOutputCommitment)
	for _, note := range confirmed.Items[0].InputNotes {
		reservation, err := store.GetReservation(ctx, note.ReservationID)
		require.NoError(t, err)
		require.Equal(t, privacyreservation.StatusConfirmedSpent, reservation.Status)
		require.Equal(t, "TXHASH", reservation.TxHash)
	}
}

func TestLiveDaemonRollsBackProvingReservationsWhenProofReadyFails(t *testing.T) {
	ctx := context.Background()
	store := privacyreservation.NewMemoryStore()
	reservationService := privacyreservation.Service{Store: store, Now: testNow}
	planner := Service{Reservation: reservationService, Now: testNow}

	input := testPayrollInput()
	input.Items[0].Amount = big.NewInt(70)
	input.Items[0].ExpectedOutputCommitment = "expected-commitment"
	plan, err := planner.CreatePlan(ctx, input, []TreasuryNote{
		testTreasuryNote("large", "uclair", 100, false, ""),
		testTreasuryNote("zero", "uclair", 0, false, ""),
	})
	require.NoError(t, err)
	confirmed, err := planner.ConfirmPlan(ctx, *plan)
	require.NoError(t, err)

	_, err = (LiveDaemon{
		Reservation: reservationService,
		Executor:    testLiveExecutor{item: confirmed.Items[0]},
		LeaseOwner:  "live-worker-a",
		LeaseTTL:    time.Minute,
		Now:         testNow,
	}).RunOnce(ctx)
	require.Error(t, err)

	for _, note := range confirmed.Items[0].InputNotes {
		reservation, err := store.GetReservation(ctx, note.ReservationID)
		require.NoError(t, err)
		require.Equal(t, privacyreservation.StatusReserved, reservation.Status)
	}
}

func TestLiveDaemonDoesNotReuseAnotherWorkersProofReadyLease(t *testing.T) {
	ctx := context.Background()
	store := privacyreservation.NewMemoryStore()
	reservationService := privacyreservation.Service{Store: store, Now: testNow}
	planner := Service{Reservation: reservationService, Now: testNow}

	input := testPayrollInput()
	input.Items[0].Amount = big.NewInt(70)
	plan, err := planner.CreatePlan(ctx, input, []TreasuryNote{
		testTreasuryNote("large", "uclair", 100, false, ""),
		testTreasuryNote("zero", "uclair", 0, false, ""),
	})
	require.NoError(t, err)
	confirmed, err := planner.ConfirmPlan(ctx, *plan)
	require.NoError(t, err)

	refs := make([]privacyreservation.SubmittedReservationRef, 0, len(confirmed.Items[0].InputNotes))
	for _, note := range confirmed.Items[0].InputNotes {
		lease, err := reservationService.AcquireLeaseForStatus(ctx, note.ReservationID, "worker-a", privacyreservation.StatusReserved, time.Minute)
		require.NoError(t, err)
		_, err = reservationService.TransitionWithLease(ctx, note.ReservationID, lease.Token, privacyreservation.StatusReserved, privacyreservation.StatusProving)
		require.NoError(t, err)
		refs = append(refs, privacyreservation.SubmittedReservationRef{ReservationID: note.ReservationID, LeaseToken: lease.Token})
	}
	_, _, err = reservationService.MarkProofReadyBatch(ctx, refs, privacyreservation.ProofReadyOperationUpdate{
		OperationID:                   confirmed.Items[0].OperationID,
		ExpectedOutputCommitment:      "commitment-a",
		ExpectedDisclosureDigest:      strings.Repeat("ab", 32),
		ExpectedAuditDisclosureDigest: strings.Repeat("ab", 32),
	})
	require.NoError(t, err)

	report, err := (LiveDaemon{
		Reservation: reservationService,
		Executor:    testLiveExecutor{item: confirmed.Items[0]},
		LeaseOwner:  "worker-a",
		LeaseTTL:    time.Minute,
		Now:         testNow,
	}).RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, report.Skipped)
	require.Equal(t, 0, report.Submitted)
	for _, ref := range refs {
		reservation, err := store.GetReservation(ctx, ref.ReservationID)
		require.NoError(t, err)
		require.Equal(t, privacyreservation.StatusProofReady, reservation.Status)
		require.Equal(t, "worker-a", reservation.LeaseOwner)
		require.Equal(t, ref.LeaseToken, reservation.LeaseToken)
	}
}

func TestLiveDaemonClearsAcquiredProofReadyLeasesWhenBroadcastSkips(t *testing.T) {
	ctx := context.Background()
	store := privacyreservation.NewMemoryStore()
	reservationService := privacyreservation.Service{Store: store, Now: testNow}
	planner := Service{Reservation: reservationService, Now: testNow}

	input := testPayrollInput()
	input.Items[0].Amount = big.NewInt(70)
	plan, err := planner.CreatePlan(ctx, input, []TreasuryNote{
		testTreasuryNote("large", "uclair", 100, false, ""),
		testTreasuryNote("zero", "uclair", 0, false, ""),
	})
	require.NoError(t, err)
	confirmed, err := planner.ConfirmPlan(ctx, *plan)
	require.NoError(t, err)

	refs := make([]privacyreservation.SubmittedReservationRef, 0, len(confirmed.Items[0].InputNotes))
	for _, note := range confirmed.Items[0].InputNotes {
		lease, err := reservationService.AcquireLeaseForStatus(ctx, note.ReservationID, "worker-a", privacyreservation.StatusReserved, time.Minute)
		require.NoError(t, err)
		_, err = reservationService.TransitionWithLease(ctx, note.ReservationID, lease.Token, privacyreservation.StatusReserved, privacyreservation.StatusProving)
		require.NoError(t, err)
		refs = append(refs, privacyreservation.SubmittedReservationRef{ReservationID: note.ReservationID, LeaseToken: lease.Token})
	}
	_, _, err = reservationService.MarkProofReadyBatch(ctx, refs, privacyreservation.ProofReadyOperationUpdate{
		OperationID:                   confirmed.Items[0].OperationID,
		ExpectedOutputCommitment:      "commitment-a",
		ExpectedDisclosureDigest:      strings.Repeat("ab", 32),
		ExpectedAuditDisclosureDigest: strings.Repeat("ab", 32),
	})
	require.NoError(t, err)
	for _, ref := range refs {
		_, err = reservationService.ClearLease(ctx, ref.ReservationID, ref.LeaseToken)
		require.NoError(t, err)
	}

	report, err := (LiveDaemon{
		Reservation: reservationService,
		Executor:    skippingBroadcastExecutor{item: confirmed.Items[0]},
		LeaseOwner:  "worker-b",
		LeaseTTL:    time.Minute,
		Now:         testNow,
	}).RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, report.Skipped)
	for _, ref := range refs {
		reservation, err := store.GetReservation(ctx, ref.ReservationID)
		require.NoError(t, err)
		require.Equal(t, privacyreservation.StatusProofReady, reservation.Status)
		require.Empty(t, reservation.LeaseOwner)
		require.Empty(t, reservation.LeaseToken)
	}
}

func TestLiveDaemonClearsSameRunProofReadyLeasesWhenBroadcastSkips(t *testing.T) {
	ctx := context.Background()
	store := privacyreservation.NewMemoryStore()
	reservationService := privacyreservation.Service{Store: store, Now: testNow}
	planner := Service{Reservation: reservationService, Now: testNow}

	input := testPayrollInput()
	input.Items[0].Amount = big.NewInt(70)
	plan, err := planner.CreatePlan(ctx, input, []TreasuryNote{
		testTreasuryNote("large", "uclair", 100, false, ""),
		testTreasuryNote("zero", "uclair", 0, false, ""),
	})
	require.NoError(t, err)
	confirmed, err := planner.ConfirmPlan(ctx, *plan)
	require.NoError(t, err)

	report, err := (LiveDaemon{
		Reservation: reservationService,
		Executor:    skippingBroadcastExecutor{item: confirmed.Items[0]},
		LeaseOwner:  "worker-b",
		LeaseTTL:    time.Minute,
		Now:         testNow,
	}).RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, report.ProofReady)
	require.Equal(t, 1, report.Skipped)
	for _, note := range confirmed.Items[0].InputNotes {
		reservation, err := store.GetReservation(ctx, note.ReservationID)
		require.NoError(t, err)
		require.Equal(t, privacyreservation.StatusProofReady, reservation.Status)
		require.Empty(t, reservation.LeaseOwner)
		require.Empty(t, reservation.LeaseToken)
	}
}

func TestLiveDaemonSkipsReservedLeaseContention(t *testing.T) {
	ctx := context.Background()
	store := privacyreservation.NewMemoryStore()
	reservationService := privacyreservation.Service{Store: store, Now: testNow}
	planner := Service{Reservation: reservationService, Now: testNow}

	input := testPayrollInput()
	input.Items[0].Amount = big.NewInt(70)
	plan, err := planner.CreatePlan(ctx, input, []TreasuryNote{
		testTreasuryNote("large", "uclair", 100, false, ""),
		testTreasuryNote("zero", "uclair", 0, false, ""),
	})
	require.NoError(t, err)
	confirmed, err := planner.ConfirmPlan(ctx, *plan)
	require.NoError(t, err)
	_, err = reservationService.AcquireLeaseForStatus(ctx, confirmed.Items[0].InputNotes[0].ReservationID, "external-worker", privacyreservation.StatusReserved, time.Minute)
	require.NoError(t, err)

	report, err := (LiveDaemon{
		Reservation: reservationService,
		Executor:    testLiveExecutor{item: confirmed.Items[0]},
		LeaseOwner:  "worker-b",
		LeaseTTL:    time.Minute,
		Now:         testNow,
	}).RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, report.Skipped)
	require.Equal(t, 0, report.ProofReady)
}

func TestLiveDaemonReportsNonzeroBroadcastAsRequiresReview(t *testing.T) {
	ctx := context.Background()
	store := privacyreservation.NewMemoryStore()
	reservationService := privacyreservation.Service{Store: store, Now: testNow}
	planner := Service{Reservation: reservationService, Now: testNow}

	input := testPayrollInput()
	input.Items[0].Amount = big.NewInt(70)
	plan, err := planner.CreatePlan(ctx, input, []TreasuryNote{
		testTreasuryNote("large", "uclair", 100, false, ""),
		testTreasuryNote("zero", "uclair", 0, false, ""),
	})
	require.NoError(t, err)
	confirmed, err := planner.ConfirmPlan(ctx, *plan)
	require.NoError(t, err)

	report, err := (LiveDaemon{
		Reservation: reservationService,
		Executor:    rejectingBroadcastExecutor{item: confirmed.Items[0]},
		LeaseOwner:  "worker-b",
		LeaseTTL:    time.Minute,
		Now:         testNow,
	}).RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, report.ProofReady)
	require.Equal(t, 0, report.Submitted)
	require.Equal(t, 1, report.RequiresReview)

	operation, err := store.GetOperation(ctx, confirmed.Items[0].OperationID)
	require.NoError(t, err)
	require.Equal(t, privacyreservation.OperationStatusUnknown, operation.Status)
	for _, note := range confirmed.Items[0].InputNotes {
		reservation, err := store.GetReservation(ctx, note.ReservationID)
		require.NoError(t, err)
		require.Equal(t, privacyreservation.StatusUnknown, reservation.Status)
		require.Equal(t, "REJECTED_TX", reservation.TxHash)
		require.Contains(t, reservation.LastBroadcastError, "code 17")
	}
}

func TestLiveDaemonRollsBackExpiredMixedProvingReservations(t *testing.T) {
	ctx := context.Background()
	store := privacyreservation.NewMemoryStore()
	reservationService := privacyreservation.Service{Store: store, Now: testNow}
	planner := Service{Reservation: reservationService, Now: testNow}

	input := testPayrollInput()
	input.Items[0].Amount = big.NewInt(70)
	plan, err := planner.CreatePlan(ctx, input, []TreasuryNote{
		testTreasuryNote("large", "uclair", 100, false, ""),
		testTreasuryNote("zero", "uclair", 0, false, ""),
	})
	require.NoError(t, err)
	confirmed, err := planner.ConfirmPlan(ctx, *plan)
	require.NoError(t, err)
	require.Len(t, confirmed.Items[0].InputNotes, 2)
	markPayrollNotesProvingForDaemonTest(t, ctx, reservationService, confirmed.Items[0].InputNotes[:1], "worker-a", time.Minute)
	futureNow := func() time.Time { return testNow().Add(2 * time.Minute) }

	report, err := (LiveDaemon{
		Reservation: privacyreservation.Service{Store: store, Now: futureNow},
		Executor:    testLiveExecutor{item: confirmed.Items[0]},
		LeaseOwner:  "worker-b",
		LeaseTTL:    time.Minute,
		Now:         futureNow,
	}).RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, 0, report.ProofReady)
	require.Equal(t, 0, report.Submitted)
	require.Equal(t, 2, report.Skipped)

	for _, note := range confirmed.Items[0].InputNotes {
		reservation, err := store.GetReservation(ctx, note.ReservationID)
		require.NoError(t, err)
		require.Equal(t, privacyreservation.StatusReserved, reservation.Status)
		require.Empty(t, reservation.LeaseOwner)
		require.Empty(t, reservation.LeaseToken)
	}
}

type testLiveExecutor struct {
	item PayrollPlanItem
}

type skippingBroadcastExecutor struct {
	item PayrollPlanItem
}

type rejectingBroadcastExecutor struct {
	item PayrollPlanItem
}

func (e skippingBroadcastExecutor) BuildProofReady(context.Context, LiveOperationGroup) (privacyreservation.ProofReadyOperationUpdate, string, error) {
	return testLiveExecutor{item: e.item}.BuildProofReady(context.Background(), LiveOperationGroup{})
}

func (e skippingBroadcastExecutor) BroadcastProofReady(context.Context, LiveOperationGroup) (*BroadcastResult, string, error) {
	return nil, "external broadcaster handles this operation", ErrLiveDaemonSkip
}

func (e skippingBroadcastExecutor) ScanSubmitted(ctx context.Context, group LiveOperationGroup) (map[string]privacyreservation.OperationEvidence, string, error) {
	return testLiveExecutor{item: e.item}.ScanSubmitted(ctx, group)
}

func (e rejectingBroadcastExecutor) BuildProofReady(context.Context, LiveOperationGroup) (privacyreservation.ProofReadyOperationUpdate, string, error) {
	return testLiveExecutor{item: e.item}.BuildProofReady(context.Background(), LiveOperationGroup{})
}

func (e rejectingBroadcastExecutor) BroadcastProofReady(context.Context, LiveOperationGroup) (*BroadcastResult, string, error) {
	return &BroadcastResult{TxHash: "REJECTED_TX", TxBytesHash: "tx-bytes", SignDocHash: "sign-doc", AccountSequence: 4, Code: 17, RawLog: "out of gas"}, "test rejected broadcast", nil
}

func (e rejectingBroadcastExecutor) ScanSubmitted(context.Context, LiveOperationGroup) (map[string]privacyreservation.OperationEvidence, string, error) {
	return nil, "broadcast result requires operator review", ErrLiveDaemonSkip
}

func (e testLiveExecutor) BuildProofReady(context.Context, LiveOperationGroup) (privacyreservation.ProofReadyOperationUpdate, string, error) {
	return privacyreservation.ProofReadyOperationUpdate{
		ExpectedOutputCommitment:      "commitment-a",
		ExpectedDisclosureDigest:      strings.Repeat("ab", 32),
		ExpectedAuditDisclosureDigest: strings.Repeat("ab", 32),
	}, "test proof", nil
}

func (e testLiveExecutor) BroadcastProofReady(context.Context, LiveOperationGroup) (*BroadcastResult, string, error) {
	return &BroadcastResult{TxHash: "TXHASH", TxBytesHash: "tx-bytes", SignDocHash: "sign-doc", AccountSequence: 3}, "test broadcast", nil
}

func (e testLiveExecutor) ScanSubmitted(_ context.Context, group LiveOperationGroup) (map[string]privacyreservation.OperationEvidence, string, error) {
	out := make(map[string]privacyreservation.OperationEvidence, len(group.Reservations))
	for _, reservation := range group.Reservations {
		out[reservation.ReservationID] = privacyreservation.OperationEvidence{
			TxHash:                "TXHASH",
			TxBytesHash:           "tx-bytes",
			SignDocHash:           "sign-doc",
			OutputCommitment:      "commitment-a",
			DisclosureDigest:      strings.Repeat("ab", 32),
			AuditDisclosureDigest: strings.Repeat("ab", 32),
			RecipientHash:         e.item.ExpectedRecipientHash,
			AmountHash:            e.item.ExpectedAmountHash,
			Denom:                 e.item.Denom,
			BatchItemIndex:        0,
			BatchItemIndexKnown:   true,
			NullifierSpent:        true,
			TxSucceeded:           true,
			TxKnown:               true,
		}
	}
	return out, "test scan", nil
}

func markPayrollNotesProvingForDaemonTest(t *testing.T, ctx context.Context, service privacyreservation.Service, notes []TreasuryNote, owner string, ttl time.Duration) []privacyreservation.SubmittedReservationRef {
	t.Helper()
	refs := make([]privacyreservation.SubmittedReservationRef, 0, len(notes))
	for _, note := range notes {
		lease, err := service.AcquireLeaseForStatus(ctx, note.ReservationID, owner, privacyreservation.StatusReserved, ttl)
		require.NoError(t, err)
		_, err = service.TransitionWithLease(ctx, note.ReservationID, lease.Token, privacyreservation.StatusReserved, privacyreservation.StatusProving)
		require.NoError(t, err)
		refs = append(refs, privacyreservation.SubmittedReservationRef{ReservationID: note.ReservationID, LeaseToken: lease.Token})
	}
	return refs
}

func TestLiveDaemonPersistsBroadcastIdentityWhenContextIsCanceled(t *testing.T) {
	lostResponse := errors.New("lost broadcast response")
	for _, tc := range []struct {
		name             string
		code             uint32
		broadcastErr     error
		wantOperation    privacyreservation.OperationStatus
		wantReservation  privacyreservation.ReservationStatus
		cancelAfterProof bool
		noIdentity       bool
	}{
		{"accepted", 0, nil, privacyreservation.OperationStatusSubmitted, privacyreservation.StatusSubmitted, false, false},
		{"rejected", 17, nil, privacyreservation.OperationStatusUnknown, privacyreservation.StatusUnknown, false, false},
		{"uncertain", 0, lostResponse, privacyreservation.OperationStatusUnknown, privacyreservation.StatusUnknown, false, false},
		{"before dispatch", 0, nil, privacyreservation.OperationStatusProofReady, privacyreservation.StatusProofReady, true, false},
		{"uncertain without identity", 0, lostResponse, privacyreservation.OperationStatusProofReady, privacyreservation.StatusProofReady, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			broadcastCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			path := filepath.Join(t.TempDir(), "state.json")
			store, err := privacyreservation.OpenDurableFileStore(path)
			require.NoError(t, err)
			service := privacyreservation.Service{Store: store, Now: testNow}
			item := reserveLiveDaemonTestItem(t, ctx, service, "one")
			executor := &canceledLiveBroadcast{
				testLiveExecutor: testLiveExecutor{item: item},
				cancel:           cancel,
				code:             tc.code,
				err:              tc.broadcastErr,
				noIdentity:       tc.noIdentity,
			}
			daemon := LiveDaemon{Reservation: service, Executor: executor, LeaseTTL: time.Minute}
			if tc.cancelAfterProof {
				daemon.Reservation.Store = &cancelAfterProofReadyStore{DurableFileStore: store, cancel: cancel}
			}
			_, err = daemon.RunOnce(broadcastCtx)
			if tc.broadcastErr != nil {
				require.ErrorIs(t, err, tc.broadcastErr)
			} else {
				require.ErrorIs(t, err, context.Canceled)
			}

			reopened, err := privacyreservation.OpenDurableFileStore(path)
			require.NoError(t, err)
			operation, err := reopened.GetOperation(ctx, item.OperationID)
			require.NoError(t, err)
			require.Equal(t, tc.wantOperation, operation.Status)
			restartAt := testNow().Add(2 * time.Minute)
			if tc.wantOperation == privacyreservation.OperationStatusProofReady {
				require.Empty(t, operation.TxHash)
				restartAt = testNow().Add(time.Second)
			} else {
				require.Equal(t, "TXHASH", operation.TxHash)
			}
			for _, note := range item.InputNotes {
				reservation, err := reopened.GetReservation(ctx, note.ReservationID)
				require.NoError(t, err)
				require.Equal(t, tc.wantReservation, reservation.Status)
				if tc.wantReservation == privacyreservation.StatusProofReady {
					require.Empty(t, reservation.TxHash)
					if tc.cancelAfterProof {
						require.Empty(t, reservation.LeaseToken)
					} else {
						require.NotEmpty(t, reservation.LeaseToken)
					}
					continue
				}
				require.Equal(t, "TXHASH", reservation.TxHash)
				require.Equal(t, "tx-bytes", reservation.TxBytesHash)
				require.Equal(t, "sign-doc", reservation.SignDocHash)
				require.EqualValues(t, 42, reservation.AccountSequence)
				require.Equal(t, 1, reservation.BroadcastAttemptCount)
			}

			if tc.cancelAfterProof {
				require.Zero(t, executor.calls)
			}
			daemon.Reservation = privacyreservation.Service{Store: reopened, Now: func() time.Time { return restartAt }}
			report, err := daemon.RunOnce(ctx)
			require.NoError(t, err)
			require.Equal(t, 1, executor.calls)
			if tc.noIdentity {
				require.Equal(t, 1, report.Skipped)
				require.Zero(t, report.Submitted)
			} else {
				require.Equal(t, len(item.InputNotes), report.Reconciled)
			}
		})
	}
}

type cancelAfterProofReadyStore struct {
	*privacyreservation.DurableFileStore
	cancel context.CancelFunc
}

func (s *cancelAfterProofReadyStore) MarkReservationsProofReady(ctx context.Context, refs []privacyreservation.SubmittedReservationRef, update privacyreservation.ProofReadyOperationUpdate, now time.Time) ([]privacyreservation.NoteReservation, *privacyreservation.PayrollOperation, error) {
	reservations, operation, err := s.DurableFileStore.MarkReservationsProofReady(ctx, refs, update, now)
	if err == nil {
		s.cancel()
	}
	return reservations, operation, err
}

func TestLiveDaemonOperationLimitAllowsProgress(t *testing.T) {
	for _, tc := range []struct {
		name          string
		firstStatus   privacyreservation.ReservationStatus
		externalProof bool
	}{
		{"external proof in earlier stage", privacyreservation.StatusReserved, true},
		{"waiting for receipt in same stage", privacyreservation.StatusSubmitted, false},
		{"older submitted operation before newer runnable proof", privacyreservation.StatusReserved, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			store := &listCountingLiveStore{MemoryStore: privacyreservation.NewMemoryStore()}
			now := testNow()
			service := privacyreservation.Service{Store: store, Now: func() time.Time { return now }}
			if tc.firstStatus == privacyreservation.StatusReserved && !tc.externalProof {
				now = now.Add(time.Minute)
			}
			first := reserveLiveDaemonTestItem(t, ctx, service, "a")
			if tc.firstStatus == privacyreservation.StatusSubmitted {
				submitLiveDaemonTestItem(t, ctx, service, first)
			}
			now = testNow()
			second := reserveLiveDaemonTestItem(t, ctx, service, "b")
			submitLiveDaemonTestItem(t, ctx, service, second)
			now = now.Add(2 * time.Minute)

			daemon := LiveDaemon{Reservation: service, MaxOperations: 1, Executor: waitingLiveExecutor{
				testLiveExecutor: testLiveExecutor{item: second},
				externalProof:    tc.externalProof,
			}}
			report, err := daemon.RunOnce(ctx)
			require.NoError(t, err)
			require.Zero(t, report.ProofReady)
			wantListReads := 5
			if tc.externalProof {
				wantListReads++ // The Reserved group checks for mixed reservations.
			}
			require.Equal(t, wantListReads, store.listReads)
			operation, err := store.GetOperation(ctx, second.OperationID)
			require.NoError(t, err)
			require.Equal(t, privacyreservation.OperationStatusSucceeded, operation.Status)
			reservation, err := store.GetReservation(ctx, first.InputNotes[0].ReservationID)
			require.NoError(t, err)
			require.Equal(t, tc.firstStatus, reservation.Status)

			report, err = daemon.RunOnce(ctx)
			require.NoError(t, err)
			wantListReads += 5
			if tc.firstStatus == privacyreservation.StatusReserved {
				wantListReads++
			}
			require.Equal(t, wantListReads, store.listReads)
			require.Len(t, report.Items, 1)
			require.Zero(t, report.Submitted)
			if tc.firstStatus == privacyreservation.StatusReserved && !tc.externalProof {
				require.Equal(t, 1, report.ProofReady)
				report, err = daemon.RunOnce(ctx)
				require.NoError(t, err)
				require.Equal(t, 1, report.Submitted)
			} else {
				require.Zero(t, report.ProofReady)
				require.Equal(t, tc.firstStatus, report.Items[0].ReservationStatus)
			}
		})
	}
}

type listCountingLiveStore struct {
	*privacyreservation.MemoryStore
	listReads int
}

func (s *listCountingLiveStore) ListReservations(ctx context.Context, filter privacyreservation.ReservationFilter) ([]privacyreservation.NoteReservation, error) {
	s.listReads++
	return s.MemoryStore.ListReservations(ctx, filter)
}

func reserveLiveDaemonTestItem(t *testing.T, ctx context.Context, service privacyreservation.Service, id string) PayrollPlanItem {
	t.Helper()
	planner := Service{Reservation: service, Now: service.Now}
	input := testPayrollInput()
	input.Items[0].ItemID = id
	plan, err := planner.CreatePlan(ctx, input, []TreasuryNote{
		testTreasuryNote("large-"+id, "uclair", 100, false, ""),
		testTreasuryNote("zero-"+id, "uclair", 0, false, ""),
	})
	require.NoError(t, err)
	plan.Items[0].OperationID = id
	confirmed, err := planner.ConfirmPlan(ctx, *plan)
	require.NoError(t, err)
	return confirmed.Items[0]
}

func submitLiveDaemonTestItem(t *testing.T, ctx context.Context, service privacyreservation.Service, item PayrollPlanItem) {
	t.Helper()
	refs := markPayrollNotesProvingForDaemonTest(t, ctx, service, item.InputNotes, "fixture", time.Minute)
	executor := testLiveExecutor{item: item}
	proof, _, err := executor.BuildProofReady(ctx, LiveOperationGroup{})
	require.NoError(t, err)
	proof.OperationID = item.OperationID
	_, _, err = service.MarkProofReadyBatch(ctx, refs, proof)
	require.NoError(t, err)
	broadcast, _, err := executor.BroadcastProofReady(ctx, LiveOperationGroup{})
	require.NoError(t, err)
	require.NoError(t, markProofResultsSubmitted(ctx, service, refs, []string{item.OperationID}, broadcast))
}

type waitingLiveExecutor struct {
	testLiveExecutor
	externalProof bool
}

func (e waitingLiveExecutor) BuildProofReady(ctx context.Context, group LiveOperationGroup) (privacyreservation.ProofReadyOperationUpdate, string, error) {
	if e.externalProof {
		return privacyreservation.ProofReadyOperationUpdate{}, "external proof", ErrLiveDaemonSkip
	}
	return e.testLiveExecutor.BuildProofReady(ctx, group)
}

func (e waitingLiveExecutor) ScanSubmitted(ctx context.Context, group LiveOperationGroup) (map[string]privacyreservation.OperationEvidence, string, error) {
	if group.Operation.OperationID == e.item.OperationID {
		return e.testLiveExecutor.ScanSubmitted(ctx, group)
	}
	return map[string]privacyreservation.OperationEvidence{
		group.Reservations[0].ReservationID: {NullifierStatusKnown: true},
	}, "awaiting receipt", nil
}

type canceledLiveBroadcast struct {
	testLiveExecutor
	cancel     context.CancelFunc
	code       uint32
	err        error
	calls      int
	noIdentity bool
}

func (e *canceledLiveBroadcast) BroadcastProofReady(context.Context, LiveOperationGroup) (*BroadcastResult, string, error) {
	e.calls++
	e.cancel()
	if e.noIdentity {
		return nil, "", e.err
	}
	return &BroadcastResult{TxHash: "TXHASH", TxBytesHash: "tx-bytes", SignDocHash: "sign-doc", AccountSequence: 42, Code: e.code}, "", e.err
}
