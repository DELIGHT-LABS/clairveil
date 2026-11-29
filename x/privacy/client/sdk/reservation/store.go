package reservation

import (
	"context"
	"time"
)

type Store interface {
	CreateReservation(ctx context.Context, reservation NoteReservation) (*NoteReservation, error)
	CreateReservationBatch(ctx context.Context, reservations []NoteReservation, operations []PayrollOperation) ([]NoteReservation, error)
	GetReservation(ctx context.Context, reservationID string) (*NoteReservation, error)
	ListReservations(ctx context.Context, filter ReservationFilter) ([]NoteReservation, error)
	CompareAndSetReservationStatus(ctx context.Context, reservationID string, from ReservationStatus, to ReservationStatus, now time.Time) (*NoteReservation, error)
	// CompareAndSetReservationStatusWithOperation is the raw status CAS.
	// Service.Reconcile supplies a snapshot in ctx. Custom stores can enforce
	// that snapshot with CheckReconcileWrite. Stores that ignore the snapshot
	// retain their existing guarantees. Store wrappers should forward ctx.
	CompareAndSetReservationStatusWithOperation(ctx context.Context, reservationID string, from ReservationStatus, to ReservationStatus, operation *PayrollOperation, now time.Time) (*NoteReservation, *PayrollOperation, error)
	CompareAndSetReservationStatusWithLease(ctx context.Context, reservationID string, leaseToken string, from ReservationStatus, to ReservationStatus, now time.Time) (*NoteReservation, error)
	AcquireReservationLease(ctx context.Context, reservationID string, owner string, leaseToken string, leaseUntil time.Time, now time.Time) (*NoteReservation, error)
	AcquireReservationLeaseForStatus(ctx context.Context, reservationID string, owner string, leaseToken string, requiredStatus ReservationStatus, leaseUntil time.Time, now time.Time) (*NoteReservation, error)
	HeartbeatReservationLease(ctx context.Context, reservationID string, leaseToken string, leaseUntil time.Time, now time.Time) (*NoteReservation, error)
	HeartbeatReservationLeaseForStatus(ctx context.Context, reservationID string, leaseToken string, requiredStatus ReservationStatus, leaseUntil time.Time, now time.Time) (*NoteReservation, error)
	ClearReservationLease(ctx context.Context, reservationID string, leaseToken string, now time.Time) (*NoteReservation, error)
	MarkReservationsProofReady(ctx context.Context, reservations []SubmittedReservationRef, operationUpdate ProofReadyOperationUpdate, now time.Time) ([]NoteReservation, *PayrollOperation, error)
	MarkReservationSubmitted(ctx context.Context, reservationID string, leaseToken string, update SubmittedReservationUpdate, now time.Time) (*NoteReservation, error)
	MarkReservationsSubmitted(ctx context.Context, reservations []SubmittedReservationRef, operationIDs []string, update SubmittedReservationUpdate, now time.Time) ([]NoteReservation, []PayrollOperation, error)
	MarkReservationsBroadcastUnknown(ctx context.Context, reservations []SubmittedReservationRef, operationIDs []string, update BroadcastAttemptUpdate, now time.Time) ([]NoteReservation, []PayrollOperation, error)
	UpdateReservation(ctx context.Context, reservation NoteReservation) (*NoteReservation, error)

	CreateOperation(ctx context.Context, operation PayrollOperation) (*PayrollOperation, error)
	GetOperation(ctx context.Context, operationID string) (*PayrollOperation, error)
	UpdateOperation(ctx context.Context, operation PayrollOperation) (*PayrollOperation, error)
}

type reconcileWriteKey struct{}

type reconcileWriteSnapshot struct {
	reservation NoteReservation
	operation   *PayrollOperation
}

func withReconcileWrite(ctx context.Context, reservation *NoteReservation, operation *PayrollOperation) context.Context {
	snapshot := reconcileWriteSnapshot{reservation: *reservation}
	if operation != nil {
		observed := *operation
		snapshot.operation = &observed
	}
	return context.WithValue(ctx, reconcileWriteKey{}, snapshot)
}

// CheckReconcileWrite verifies the snapshot supplied by Service.Reconcile.
// Custom stores should call it with the current records under the same lock or
// transaction they use for the mutation. Pass nil for an absent operation.
// Contexts from ordinary raw CAS calls carry no snapshot and pass this check.
func CheckReconcileWrite(ctx context.Context, reservation NoteReservation, operation *PayrollOperation) error {
	snapshot, ok := ctx.Value(reconcileWriteKey{}).(reconcileWriteSnapshot)
	if !ok {
		return nil
	}
	return snapshot.check(ctx, reservation, operation)
}

func (snapshot reconcileWriteSnapshot) check(ctx context.Context, reservation NoteReservation, operation *PayrollOperation) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if reservation.Status != snapshot.reservation.Status || !sameReconcileInput(&snapshot.reservation, &reservation) {
		return ErrCompareAndSetFailed
	}
	if snapshot.operation == nil && operation == nil {
		return nil
	}
	if snapshot.operation == nil || operation == nil || !sameReconcilePins(snapshot.operation, operation) ||
		operation.Status != snapshot.operation.Status || operation.PaymentEvidenceConflict != snapshot.operation.PaymentEvidenceConflict {
		return ErrCompareAndSetFailed
	}
	return nil
}
