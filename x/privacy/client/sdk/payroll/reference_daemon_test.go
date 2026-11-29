package payroll

import (
	"context"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	privacyreservation "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/reservation"
)

func TestReferenceDaemonRunOnceCompletesSimulatedPayrollOperation(t *testing.T) {
	ctx := context.Background()
	store := privacyreservation.NewMemoryStore()
	batchReservations, graph := batchReconcileTestGraph(batchReconcileTestPayload(t), testNow())
	_, err := store.CreateBatchOperation(ctx, batchReservations, graph)
	require.NoError(t, err)
	svc := Service{
		Reservation: privacyreservation.Service{Store: store, Now: testNow},
		Now:         testNow,
	}
	input := testPayrollInput()
	input.Items[0].Amount = big.NewInt(70)
	plan, err := svc.CreatePlan(ctx, input, []TreasuryNote{
		testTreasuryNote("large", "uclair", 100, false, ""),
		testTreasuryNote("zero", "uclair", 0, false, ""),
	})
	require.NoError(t, err)
	// Older plans could specify the audit hash only in the disclosure policy.
	plan.Items[0].DisclosurePolicy.ExpectedAuditDisclosureDigest = strings.Repeat("ab", 32)
	confirmed, err := svc.ConfirmPlan(ctx, *plan)
	require.NoError(t, err)

	daemon := ReferenceDaemon{
		Reservation: privacyreservation.Service{Store: store, Now: testNow},
		LeaseOwner:  "test-payrolld",
		LeaseTTL:    time.Minute,
		Now:         testNow,
	}
	report, err := daemon.RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, report.ProofReady)
	require.Equal(t, 1, report.Submitted)
	require.Equal(t, 2, report.Reconciled)
	require.Equal(t, 0, report.RequiresReview)

	for _, note := range confirmed.Items[0].InputNotes {
		reservation, err := store.GetReservation(ctx, note.ReservationID)
		require.NoError(t, err)
		require.Equal(t, privacyreservation.StatusConfirmedSpent, reservation.Status)
		require.NotEmpty(t, reservation.TxHash)
	}
	operation, err := store.GetOperation(ctx, confirmed.Items[0].OperationID)
	require.NoError(t, err)
	require.Equal(t, privacyreservation.OperationStatusSucceeded, operation.Status)
	require.NotEmpty(t, operation.ExpectedOutputCommitment)
	require.Equal(t, plan.Items[0].DisclosurePolicy.ExpectedAuditDisclosureDigest, operation.ExpectedDisclosureDigest)
	for _, input := range graph.Inputs {
		reservation, err := store.GetReservation(ctx, input.ReservationID)
		require.NoError(t, err)
		require.Equal(t, privacyreservation.StatusReserved, reservation.Status)
	}
	orphan := privacyreservation.NoteReservation{ReservationID: "orphan", OperationID: "missing", OwnerKeyID: "owner", NullifierLookupKey: "orphan-lookup", Status: privacyreservation.StatusReserved}
	_, err = store.CreateReservation(ctx, orphan)
	require.NoError(t, err)
	_, err = daemon.RunOnce(ctx)
	require.ErrorIs(t, err, privacyreservation.ErrOperationNotFound)

}

func TestReferenceDaemonRunOnceIsIdleAfterTerminalState(t *testing.T) {
	ctx := context.Background()
	store := privacyreservation.NewMemoryStore()
	svc := Service{
		Reservation: privacyreservation.Service{Store: store, Now: testNow},
		Now:         testNow,
	}
	input := testPayrollInput()
	input.Items[0].Amount = big.NewInt(70)
	plan, err := svc.CreatePlan(ctx, input, []TreasuryNote{
		testTreasuryNote("large", "uclair", 100, false, ""),
		testTreasuryNote("zero", "uclair", 0, false, ""),
	})
	require.NoError(t, err)
	_, err = svc.ConfirmPlan(ctx, *plan)
	require.NoError(t, err)

	daemon := ReferenceDaemon{Reservation: privacyreservation.Service{Store: store, Now: testNow}, Now: testNow}
	_, err = daemon.RunOnce(ctx)
	require.NoError(t, err)
	second, err := daemon.RunOnce(ctx)
	require.NoError(t, err)
	require.Equal(t, 0, second.ProofReady)
	require.Equal(t, 0, second.Submitted)
	require.Equal(t, 0, second.Reconciled)
	require.Empty(t, second.Items)
}

func TestReferenceDaemonRollsBackExpiredProvingReservations(t *testing.T) {
	for _, tc := range []struct {
		name          string
		maxOperations int
		provingNotes  int
	}{
		{"unlimited", 0, 2},
		{"limited with mixed reservations and a second payment", 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			store := privacyreservation.NewMemoryStore()
			service := privacyreservation.Service{Store: store, Now: testNow}
			first := reserveLiveDaemonTestItem(t, ctx, service, "a")
			markPayrollNotesProvingForDaemonTest(t, ctx, service, first.InputNotes[:tc.provingNotes], "proof-worker-a", time.Minute)
			futureNow := func() time.Time { return testNow().Add(2 * time.Minute) }
			daemon := ReferenceDaemon{
				Reservation:   privacyreservation.Service{Store: store, Now: futureNow},
				LeaseOwner:    "test-payrolld",
				LeaseTTL:      time.Minute,
				MaxOperations: tc.maxOperations,
				Now:           futureNow,
			}
			if tc.maxOperations > 0 {
				second := reserveLiveDaemonTestItem(t, ctx, service, "b")
				report, err := daemon.RunOnce(ctx)
				require.NoError(t, err)
				require.Equal(t, 1, report.Submitted)
				operation, err := store.GetOperation(ctx, second.OperationID)
				require.NoError(t, err)
				require.Equal(t, privacyreservation.OperationStatusSucceeded, operation.Status)
			}

			report, err := daemon.RunOnce(ctx)
			require.NoError(t, err)
			require.Zero(t, report.ProofReady)
			require.Zero(t, report.Submitted)
			require.Len(t, report.Items, 1+tc.maxOperations)
			require.Equal(t, len(report.Items), report.Skipped)
			require.Equal(t, "rolled-back", report.Items[len(report.Items)-1].Action)
			for _, note := range first.InputNotes {
				reservation, err := store.GetReservation(ctx, note.ReservationID)
				require.NoError(t, err)
				require.Equal(t, privacyreservation.StatusReserved, reservation.Status)
				require.Empty(t, reservation.LeaseOwner)
				require.Empty(t, reservation.LeaseToken)
			}

			report, err = daemon.RunOnce(ctx)
			require.NoError(t, err)
			require.Equal(t, 1, report.ProofReady)
			require.Equal(t, 1, report.Submitted)
			require.Equal(t, 2, report.Reconciled)
		})
	}
}
