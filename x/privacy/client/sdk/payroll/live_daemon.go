package payroll

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	privacyreservation "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/reservation"
)

var ErrLiveDaemonSkip = errors.New("live daemon operation skipped")

type LiveOperationExecutor interface {
	BuildProofReady(ctx context.Context, group LiveOperationGroup) (privacyreservation.ProofReadyOperationUpdate, string, error)
	BroadcastProofReady(ctx context.Context, group LiveOperationGroup) (*BroadcastResult, string, error)
	ScanSubmitted(ctx context.Context, group LiveOperationGroup) (map[string]privacyreservation.OperationEvidence, string, error)
}

type LiveOperationGroup struct {
	Operation    privacyreservation.PayrollOperation
	Reservations []privacyreservation.NoteReservation
}

type liveDaemonEnqueue func(privacyreservation.ReservationStatus, LiveOperationGroup)

type LiveDaemon struct {
	Reservation   privacyreservation.Service
	Executor      LiveOperationExecutor
	LeaseOwner    string
	LeaseTTL      time.Duration
	MaxOperations int
	Now           func() time.Time
}

func (d LiveDaemon) RunOnce(ctx context.Context) (report *ReferenceDaemonRunReport, runErr error) {
	if d.Reservation.Store == nil {
		return nil, fmt.Errorf("reservation service is required")
	}
	if d.Executor == nil {
		return nil, fmt.Errorf("live operation executor is required")
	}
	if store, ok := d.Reservation.Store.(interface {
		BindPayrollMode(context.Context, privacyreservation.PayrollStateMode) error
	}); ok {
		if err := store.BindPayrollMode(ctx, privacyreservation.PayrollStateLive); err != nil {
			return nil, err
		}
	}
	started := d.now()
	report = &ReferenceDaemonRunReport{
		StartedAt: started,
		Mode:      "live",
		Items:     make([]ReferenceDaemonItemRunReport, 0),
	}
	type pendingGroup struct {
		status privacyreservation.ReservationStatus
		group  LiveOperationGroup
	}
	var pending []pendingGroup
	var enqueue liveDaemonEnqueue
	if d.MaxOperations > 0 {
		enqueue = func(status privacyreservation.ReservationStatus, group LiveOperationGroup) {
			pending = append(pending, pendingGroup{status: status, group: group})
		}
	}

	processed := 0
	ownedProofReadyLeases := make(map[string]string)
	defer func() {
		if len(ownedProofReadyLeases) == 0 {
			return
		}
		refs := make([]privacyreservation.SubmittedReservationRef, 0, len(ownedProofReadyLeases))
		for id, token := range ownedProofReadyLeases {
			refs = append(refs, privacyreservation.SubmittedReservationRef{ReservationID: id, LeaseToken: token})
		}
		releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), d.leaseTTL())
		defer cancel()
		if err := clearAcquiredSubmissionLeases(releaseCtx, d.Reservation, refs); err != nil {
			report = nil
			runErr = errors.Join(runErr, fmt.Errorf("release unused proof-ready leases: %w", err))
		}
	}()
	process := func(status privacyreservation.ReservationStatus, group LiveOperationGroup) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.MaxOperations > 0 && processed >= d.MaxOperations {
			report.Skipped++
			return nil
		}
		advanced, err := d.processGroup(ctx, status, group, report, ownedProofReadyLeases, enqueue)
		if advanced {
			processed++
		}
		return err
	}

	for _, status := range []privacyreservation.ReservationStatus{
		privacyreservation.StatusReserved,
		privacyreservation.StatusProving,
		privacyreservation.StatusProofReady,
		privacyreservation.StatusSubmitted,
		privacyreservation.StatusUnknown,
	} {
		groups, err := referenceDaemonGroupsByStatus(ctx, d.Reservation.Store, status)
		if err != nil {
			return nil, err
		}
		for _, group := range groups {
			if enqueue != nil {
				enqueue(status, liveGroupFromReference(group))
			} else if err := process(status, liveGroupFromReference(group)); err != nil {
				return nil, err
			}
		}
	}
	// With a limited budget, offer older work a turn across all stages.
	// The operation timestamp survives a restart and ignores temporary lease changes.
	slices.SortStableFunc(pending, func(a, b pendingGroup) int {
		return a.group.Operation.UpdatedAt.Compare(b.group.Operation.UpdatedAt)
	})
	// Proof and broadcast transitions may append their next stage behind existing work.
	for i := 0; i < len(pending); i++ {
		work := pending[i]
		if err := process(work.status, work.group); err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	report.FinishedAt = d.now()
	return report, nil
}

func (d LiveDaemon) processGroup(ctx context.Context, status privacyreservation.ReservationStatus, group LiveOperationGroup, report *ReferenceDaemonRunReport, ownedProofReadyLeases map[string]string, enqueue liveDaemonEnqueue) (bool, error) {
	switch status {
	case privacyreservation.StatusReserved, privacyreservation.StatusProofReady:
		if mixed, err := referenceDaemonHasActiveReservationsOutsideStatus(ctx, d.Reservation.Store, group.Operation.OperationID, status); err != nil {
			return false, err
		} else if mixed {
			report.Skipped++
			report.Items = append(report.Items, liveDaemonItem(group, "skipped", status, group.Operation.Status, false, "operation has active reservations in another status"))
			return false, nil
		}
		if status == privacyreservation.StatusReserved {
			return d.buildProofReady(ctx, group, report, ownedProofReadyLeases, enqueue)
		}
		return d.broadcastProofReady(ctx, group, report, ownedProofReadyLeases, enqueue)
	case privacyreservation.StatusProving:
		return d.rollbackExpiredProving(ctx, group, report)
	case privacyreservation.StatusSubmitted, privacyreservation.StatusUnknown:
		return d.reconcileSubmitted(ctx, group, report)
	default:
		report.Skipped++
		report.Items = append(report.Items, liveDaemonItem(group, "skipped", status, group.Operation.Status, false, "unsupported status"))
		return false, nil
	}
}

func (d LiveDaemon) buildProofReady(ctx context.Context, group LiveOperationGroup, report *ReferenceDaemonRunReport, ownedProofReadyLeases map[string]string, enqueue liveDaemonEnqueue) (_ bool, runErr error) {
	leases := make(map[string]string, len(group.Reservations))
	refs := make([]privacyreservation.SubmittedReservationRef, 0, len(group.Reservations))
	rollbackRequired := true
	defer func() {
		if !rollbackRequired || len(refs) == 0 {
			return
		}
		if rollbackErr := rollbackProvingReservations(ctx, d.Reservation, refs); rollbackErr != nil {
			runErr = errors.Join(runErr, rollbackErr)
		}
	}()
	for _, reservation := range group.Reservations {
		lease, err := d.Reservation.AcquireLeaseForStatus(ctx, reservation.ReservationID, d.leaseOwner(), privacyreservation.StatusReserved, d.leaseTTL())
		if err != nil {
			if errors.Is(err, privacyreservation.ErrLeaseUnavailable) || errors.Is(err, privacyreservation.ErrLeaseMismatch) || errors.Is(err, privacyreservation.ErrCompareAndSetFailed) {
				report.Skipped++
				report.Items = append(report.Items, liveDaemonItem(group, "skipped", privacyreservation.StatusReserved, group.Operation.Status, false, "reserved lease is owned by another worker"))
				return false, nil
			}
			return false, err
		}
		leases[reservation.ReservationID] = lease.Token
		if _, err := d.Reservation.TransitionWithLease(ctx, reservation.ReservationID, lease.Token, privacyreservation.StatusReserved, privacyreservation.StatusProving); err != nil {
			return false, err
		}
		refs = append(refs, privacyreservation.SubmittedReservationRef{ReservationID: reservation.ReservationID, LeaseToken: lease.Token})
	}

	proofCtx, stopHeartbeat := (ProofWorker{Reservation: d.Reservation}).startProvingHeartbeat(ctx, leases, reservationIDsFromRefs(refs), d.leaseTTL())
	defer func() {
		if stopHeartbeat == nil {
			return
		}
		if heartbeatErr := stopHeartbeat(); heartbeatErr != nil {
			runErr = errors.Join(runErr, heartbeatErr)
		}
	}()

	update, reason, err := d.Executor.BuildProofReady(proofCtx, group)
	if err != nil {
		if errors.Is(err, ErrLiveDaemonSkip) {
			report.Skipped++
			report.Items = append(report.Items, liveDaemonItem(group, "skipped", privacyreservation.StatusReserved, group.Operation.Status, false, firstNonEmptyString(reason, err.Error())))
			return false, nil
		}
		return false, err
	}
	if update.OperationID == "" {
		update.OperationID = group.Operation.OperationID
	}
	if heartbeatErr := stopHeartbeat(); heartbeatErr != nil {
		stopHeartbeat = nil
		return false, heartbeatErr
	}
	stopHeartbeat = nil
	reservations, operation, err := d.Reservation.MarkProofReadyBatch(ctx, refs, update)
	if err != nil {
		return false, err
	}
	rollbackRequired = false
	for _, ref := range refs {
		if ref.ReservationID != "" && ref.LeaseToken != "" {
			ownedProofReadyLeases[ref.ReservationID] = ref.LeaseToken
		}
	}
	report.ProofReady++
	if operation != nil {
		group.Operation = *operation
	}
	group.Reservations = reservations
	report.Items = append(report.Items, liveDaemonItem(group, "proof-ready", privacyreservation.StatusProofReady, group.Operation.Status, false, firstNonEmptyString(reason, "proof artifact stored")))
	if enqueue != nil {
		enqueue(privacyreservation.StatusProofReady, group)
	}
	return true, nil
}

func (d LiveDaemon) rollbackExpiredProving(ctx context.Context, group LiveOperationGroup, report *ReferenceDaemonRunReport) (bool, error) {
	refs := make([]privacyreservation.SubmittedReservationRef, 0, len(group.Reservations))
	for _, reservation := range group.Reservations {
		lease, err := d.Reservation.AcquireLeaseForStatus(ctx, reservation.ReservationID, d.leaseOwner(), privacyreservation.StatusProving, d.leaseTTL())
		if err != nil {
			if clearErr := clearAcquiredSubmissionLeases(ctx, d.Reservation, refs); clearErr != nil {
				err = errors.Join(err, clearErr)
			}
			if errors.Is(err, privacyreservation.ErrLeaseUnavailable) || errors.Is(err, privacyreservation.ErrLeaseMismatch) || errors.Is(err, privacyreservation.ErrCompareAndSetFailed) {
				report.Skipped++
				report.Items = append(report.Items, liveDaemonItem(group, "skipped", privacyreservation.StatusProving, group.Operation.Status, false, "proving lease is owned by another worker"))
				return false, nil
			}
			return false, err
		}
		refs = append(refs, privacyreservation.SubmittedReservationRef{ReservationID: reservation.ReservationID, LeaseToken: lease.Token})
	}
	for _, ref := range refs {
		if _, err := d.Reservation.TransitionWithLease(ctx, ref.ReservationID, ref.LeaseToken, privacyreservation.StatusProving, privacyreservation.StatusReserved); err != nil {
			return false, err
		}
	}
	report.Skipped++
	report.Items = append(report.Items, liveDaemonItem(group, "rolled-back", privacyreservation.StatusReserved, group.Operation.Status, false, "expired proving reservations returned to reserved"))
	return true, nil
}

func rollbackProvingReservations(ctx context.Context, service privacyreservation.Service, refs []privacyreservation.SubmittedReservationRef) error {
	var rollbackErr error
	for _, ref := range refs {
		_, err := service.TransitionWithLease(ctx, ref.ReservationID, ref.LeaseToken, privacyreservation.StatusProving, privacyreservation.StatusReserved)
		if err != nil {
			if !errors.Is(err, privacyreservation.ErrCompareAndSetFailed) && !errors.Is(err, privacyreservation.ErrLeaseMismatch) {
				rollbackErr = errors.Join(rollbackErr, err)
			}
		}
	}
	return rollbackErr
}

func reservationIDsFromRefs(refs []privacyreservation.SubmittedReservationRef) []string {
	ids := make([]string, 0, len(refs))
	for _, ref := range refs {
		if ref.ReservationID != "" {
			ids = append(ids, ref.ReservationID)
		}
	}
	return ids
}

func (d LiveDaemon) broadcastProofReady(ctx context.Context, group LiveOperationGroup, report *ReferenceDaemonRunReport, ownedProofReadyLeases map[string]string, enqueue liveDaemonEnqueue) (bool, error) {
	refs := make([]privacyreservation.SubmittedReservationRef, 0, len(group.Reservations))
	for _, reservation := range group.Reservations {
		lease, err := d.proofReadyLease(ctx, reservation, ownedProofReadyLeases)
		if err != nil {
			if errors.Is(err, privacyreservation.ErrLeaseUnavailable) || errors.Is(err, privacyreservation.ErrLeaseMismatch) {
				report.Skipped++
				report.Items = append(report.Items, liveDaemonItem(group, "skipped", privacyreservation.StatusProofReady, group.Operation.Status, false, "proof-ready lease is owned by another worker"))
				return false, nil
			}
			return false, err
		}
		ref := privacyreservation.SubmittedReservationRef{ReservationID: reservation.ReservationID, LeaseToken: lease.Token}
		refs = append(refs, ref)
		ownedProofReadyLeases[reservation.ReservationID] = lease.Token
	}
	var reason string
	broadcast, err := broadcastWithSubmissionLeaseHeartbeat(ctx, d.Reservation, refs, d.leaseTTL(), func(broadcastCtx context.Context) (*BroadcastResult, error) {
		if err := broadcastCtx.Err(); err != nil {
			return nil, err
		}
		// Keep attempted broadcasts fenced until their result is recorded or
		// the lease expires, even when no transaction identity is returned.
		for _, ref := range refs {
			delete(ownedProofReadyLeases, ref.ReservationID)
		}
		var broadcastErr error
		var result *BroadcastResult
		result, reason, broadcastErr = d.Executor.BroadcastProofReady(broadcastCtx, group)
		return result, broadcastErr
	})
	if err != nil && (broadcast == nil || firstNonEmptyString(broadcast.TxHash, broadcast.TxBytesHash, broadcast.SignDocHash) == "") {
		if errors.Is(err, ErrLiveDaemonSkip) {
			for _, ref := range refs {
				ownedProofReadyLeases[ref.ReservationID] = ref.LeaseToken
			}
			report.Skipped++
			report.Items = append(report.Items, liveDaemonItem(group, "skipped", privacyreservation.StatusProofReady, group.Operation.Status, false, firstNonEmptyString(reason, err.Error())))
			return false, nil
		}
		return false, err
	}
	if broadcast == nil {
		return false, fmt.Errorf("live executor returned nil broadcast result")
	}

	recordCtx, cancel := submissionRecordContext(ctx, d.leaseTTL())
	defer cancel()
	operationIDs := []string{group.Operation.OperationID}
	if err != nil {
		_, _, recordErr := markProofResultsBroadcastUnknown(recordCtx, d.Reservation, refs, operationIDs, broadcast, err)
		return false, errors.Join(err, recordErr)
	}
	if broadcast.Code != 0 {
		codeErr := broadcastCodeError(broadcast)
		reservations, operations, err := markProofResultsBroadcastUnknown(recordCtx, d.Reservation, refs, operationIDs, broadcast, codeErr)
		if err != nil {
			return false, err
		}
		report.RequiresReview++
		report.Items = append(report.Items, liveDaemonItem(group, "broadcast-unknown", privacyreservation.StatusUnknown, privacyreservation.OperationStatusUnknown, true, firstNonEmptyString(reason, codeErr.Error())))
		if enqueue != nil && len(operations) > 0 {
			enqueue(privacyreservation.StatusUnknown, LiveOperationGroup{Operation: operations[0], Reservations: reservations})
		}
		return true, nil
	}
	reservations, operations, err := d.Reservation.MarkSubmittedBatch(recordCtx, refs, operationIDs, privacyreservation.SubmittedReservationUpdate{
		TxHash:          broadcast.TxHash,
		TxBytesHash:     broadcast.TxBytesHash,
		SignDocHash:     broadcast.SignDocHash,
		AccountSequence: broadcast.AccountSequence,
	})
	if err != nil {
		return false, err
	}
	operationStatus := privacyreservation.OperationStatusSubmitted
	if len(operations) > 0 {
		operationStatus = operations[0].Status
		if enqueue != nil {
			enqueue(privacyreservation.StatusSubmitted, LiveOperationGroup{Operation: operations[0], Reservations: reservations})
		}
	}
	report.Submitted++
	report.Items = append(report.Items, referenceDaemonItem(referenceReservationGroup{Operation: group.Operation, Reservations: reservations}, "submitted", privacyreservation.StatusSubmitted, operationStatus, false, firstNonEmptyString(reason, "tx broadcast")))
	return true, nil
}

func (d LiveDaemon) proofReadyLease(ctx context.Context, reservation privacyreservation.NoteReservation, ownedProofReadyLeases map[string]string) (*privacyreservation.Lease, error) {
	if ownedProofReadyLeases != nil && ownedProofReadyLeases[reservation.ReservationID] != "" && ownedProofReadyLeases[reservation.ReservationID] == reservation.LeaseToken {
		lease, err := d.Reservation.HeartbeatLeaseForStatus(ctx, reservation.ReservationID, ownedProofReadyLeases[reservation.ReservationID], privacyreservation.StatusProofReady, d.leaseTTL())
		if err == nil {
			return lease, nil
		}
		if !errors.Is(err, privacyreservation.ErrLeaseUnavailable) && !errors.Is(err, privacyreservation.ErrLeaseMismatch) {
			return nil, err
		}
	}
	return d.Reservation.AcquireLeaseForStatus(ctx, reservation.ReservationID, d.leaseOwner(), privacyreservation.StatusProofReady, d.leaseTTL())
}

func (d LiveDaemon) reconcileSubmitted(ctx context.Context, group LiveOperationGroup, report *ReferenceDaemonRunReport) (bool, error) {
	evidenceByReservation, reason, err := d.Executor.ScanSubmitted(ctx, group)
	if err != nil {
		if errors.Is(err, ErrLiveDaemonSkip) {
			report.Skipped++
			report.Items = append(report.Items, liveDaemonItem(group, "skipped", group.Reservations[0].Status, group.Operation.Status, false, firstNonEmptyString(reason, err.Error())))
			return false, nil
		}
		return false, err
	}
	if len(evidenceByReservation) == 0 {
		report.Skipped++
		report.Items = append(report.Items, liveDaemonItem(group, "skipped", group.Reservations[0].Status, group.Operation.Status, false, firstNonEmptyString(reason, "no evidence available")))
		return false, nil
	}
	advanced := false
	worker := ReconcileWorker{Reservation: d.Reservation}
	for _, reservation := range group.Reservations {
		evidence, ok := evidenceByReservation[reservation.ReservationID]
		if !ok {
			report.Skipped++
			continue
		}
		result, err := worker.ReconcileReservation(ctx, reservation.ReservationID, evidence)
		if err != nil {
			return false, err
		}
		advanced = advanced || result.ReservationStatus != reservation.Status
		if result.RequiresReview {
			report.RequiresReview++
		}
		report.Reconciled++
		report.Items = append(report.Items, ReferenceDaemonItemRunReport{
			OperationID:       group.Operation.OperationID,
			ItemID:            group.Operation.ItemID,
			Action:            "reconciled",
			ReservationIDs:    []string{reservation.ReservationID},
			ReservationStatus: result.ReservationStatus,
			OperationStatus:   result.OperationStatus,
			RequiresReview:    result.RequiresReview,
			Reason:            result.Reason,
		})
	}
	return advanced, nil
}

func liveGroupFromReference(group referenceReservationGroup) LiveOperationGroup {
	return LiveOperationGroup{
		Operation:    group.Operation,
		Reservations: group.Reservations,
	}
}

func liveDaemonItem(group LiveOperationGroup, action string, reservationStatus privacyreservation.ReservationStatus, operationStatus privacyreservation.OperationStatus, requiresReview bool, reason string) ReferenceDaemonItemRunReport {
	return ReferenceDaemonItemRunReport{
		OperationID:       group.Operation.OperationID,
		ItemID:            group.Operation.ItemID,
		Action:            action,
		ReservationIDs:    referenceReservationIDs(group.Reservations),
		ReservationStatus: reservationStatus,
		OperationStatus:   operationStatus,
		RequiresReview:    requiresReview,
		Reason:            reason,
	}
}

func (d LiveDaemon) leaseOwner() string {
	if d.LeaseOwner != "" {
		return d.LeaseOwner
	}
	return "clairveil-payrolld-live"
}

func (d LiveDaemon) leaseTTL() time.Duration {
	if d.LeaseTTL > 0 {
		return d.LeaseTTL
	}
	return time.Minute
}

func (d LiveDaemon) now() time.Time {
	if d.Now != nil {
		return d.Now().UTC()
	}
	return time.Now().UTC()
}
