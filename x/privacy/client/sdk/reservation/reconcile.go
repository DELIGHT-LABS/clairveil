package reservation

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

type OperationEvidence struct {
	TxHash                   string
	SignDocHash              string
	TxBytesHash              string
	OutputCommitment         string
	DisclosureDigest         string
	UserDisclosureDigest     string
	AuditDisclosureDigest    string
	SelfViewDisclosureDigest string
	RecipientHash            string
	AmountHash               string
	Denom                    string
	BatchItemIndex           int
	BatchItemIndexKnown      bool
	NullifierSpent           bool
	// NullifierStatusKnown distinguishes an explicit unspent result from a missing lookup.
	NullifierStatusKnown bool
	TxSucceeded          bool
	TxFailed             bool
	TxKnown              bool
}

// Validate checks for contradictory or ambiguous observations before applying them.
func (e OperationEvidence) Validate() error {
	if e.TxFailed && e.TxSucceeded {
		return fmt.Errorf("%w: transaction cannot be both successful and failed", ErrInvalidReservation)
	}
	if e.TxFailed && !e.NullifierSpent && !e.NullifierStatusKnown {
		return fmt.Errorf("%w: failed transaction requires nullifier_spent", ErrInvalidReservation)
	}
	if e.AuditDisclosureDigest != "" && e.DisclosureDigest != "" && auditDigest(e.AuditDisclosureDigest, e.DisclosureDigest) == "" {
		return fmt.Errorf("%w: conflicting observed audit digests", ErrInvalidReservation)
	}
	return nil
}

type ReconcileResult struct {
	ReservationStatus ReservationStatus
	OperationStatus   OperationStatus
	RequiresReview    bool
	Reason            string
}

func (s Service) Reconcile(ctx context.Context, reservationID string, evidence OperationEvidence) (*ReconcileResult, error) {
	if s.Store == nil {
		return nil, fmt.Errorf("reservation store is required")
	}
	if err := evidence.Validate(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	reservation, operation, err := s.readReconcileState(ctx, reservationID)
	if err != nil {
		return nil, err
	}

	var seen map[reconcileProgress]bool
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		result, err := s.reconcile(withReconcileWrite(ctx, reservation, operation), reservation, operation, evidence)
		if !errors.Is(err, ErrCompareAndSetFailed) ||
			!(evidence.TxKnown || evidence.TxFailed || evidence.TxSucceeded || evidence.NullifierSpent) ||
			!txEvidenceMatchesOperation(operation, evidence) || (!evidence.TxFailed && !batchItemEvidenceMatches(operation, evidence)) {
			return result, err
		}
		if canceled := ctx.Err(); canceled != nil {
			return nil, errors.Join(err, canceled)
		}

		current, currentOperation, readErr := s.readReconcileState(ctx, reservationID)
		if readErr == nil {
			readErr = ctx.Err()
		}
		if readErr != nil {
			return nil, errors.Join(err, readErr)
		}
		if currentOperation == nil || !canReconcileReceipt(current.Status, currentOperation.Status) ||
			!sameReconcileInput(reservation, current) || !sameReconcilePins(operation, currentOperation) {
			return result, err
		}

		// Retry only when a concurrent writer changes what reconciliation can
		// decide. Timestamps and lease heartbeats cannot make a retry progress.
		if seen == nil {
			seen = map[reconcileProgress]bool{paymentProgress(reservation, operation): true}
		}
		next := paymentProgress(current, currentOperation)
		if seen[next] {
			return result, err
		}
		seen[next] = true
		reservation, operation = current, currentOperation
	}
}

type reconcileProgress struct {
	reservation ReservationStatus
	operation   OperationStatus
	conflict    bool
}

func paymentProgress(reservation *NoteReservation, operation *PayrollOperation) reconcileProgress {
	return reconcileProgress{reservation.Status, operation.Status, operation.PaymentEvidenceConflict}
}

func canReconcileReceipt(reservation ReservationStatus, operation OperationStatus) bool {
	// A settled or submitted input can adjudicate either transaction outcome.
	// Preparing a proof or replanning starts work outside this receipt's scope.
	if !IsTerminalReservationStatus(reservation) &&
		!(CanTransitionReservation(reservation, StatusConfirmedSpent) && CanTransitionReservation(reservation, StatusFailed)) {
		return false
	}
	switch operation {
	case OperationStatusSubmitted, OperationStatusUnknown, OperationStatusManualReview:
		return true
	default:
		return IsTerminalOperationStatus(operation)
	}
}

func sameReconcileInput(before, after *NoteReservation) bool {
	return before.ReservationID == after.ReservationID && before.OperationID == after.OperationID && before.NoteID == after.NoteID &&
		before.ActiveKey() == after.ActiveKey() && before.NullifierLookupKeyID == after.NullifierLookupKeyID &&
		before.NullifierLookupKeyIsRaw == after.NullifierLookupKeyIsRaw &&
		before.TxHash == after.TxHash && before.TxBytesHash == after.TxBytesHash && before.SignDocHash == after.SignDocHash &&
		before.AccountSequence == after.AccountSequence && before.BroadcastAttemptCount == after.BroadcastAttemptCount &&
		before.LeaseOwner == after.LeaseOwner && before.LeaseToken == after.LeaseToken
}

func sameReconcilePins(before, after *PayrollOperation) bool {
	return before.OperationID == after.OperationID && before.CompanyID == after.CompanyID &&
		before.PayrollID == after.PayrollID && before.BatchID == after.BatchID &&
		before.ChunkID == after.ChunkID && before.ItemID == after.ItemID &&
		samePaymentEvidenceScope(*before, *after) &&
		NormalizeOutputCommitment(before.ExpectedOutputCommitment) == NormalizeOutputCommitment(after.ExpectedOutputCommitment) &&
		NormalizeAuditDigest(before.ExpectedDisclosureDigest) == NormalizeAuditDigest(after.ExpectedDisclosureDigest) &&
		NormalizeAuditDigest(before.ExpectedAuditDisclosureDigest) == NormalizeAuditDigest(after.ExpectedAuditDisclosureDigest) &&
		before.ExpectedRecipientHash == after.ExpectedRecipientHash && before.ExpectedAmountHash == after.ExpectedAmountHash &&
		before.ExpectedDenom == after.ExpectedDenom && before.ExpectedEmployeeIDHash == after.ExpectedEmployeeIDHash &&
		before.ExpectedUserDisclosureDigest == after.ExpectedUserDisclosureDigest &&
		before.ExpectedSelfViewDisclosureDigest == after.ExpectedSelfViewDisclosureDigest
}

func (s Service) readReconcileState(ctx context.Context, reservationID string) (*NoteReservation, *PayrollOperation, error) {
	reservation, err := s.Store.GetReservation(ctx, reservationID)
	if err != nil {
		return nil, nil, err
	}
	if reservation.OperationID == "" {
		return reservation, nil, nil
	}
	operation, err := s.Store.GetOperation(ctx, reservation.OperationID)
	if err != nil {
		return nil, nil, err
	}
	return reservation, operation, nil
}

func (s Service) reconcile(ctx context.Context, reservation *NoteReservation, operation *PayrollOperation, evidence OperationEvidence) (*ReconcileResult, error) {
	if operation != nil && operation.PaymentEvidenceConflict {
		return &ReconcileResult{ReservationStatus: reservation.Status, OperationStatus: operation.Status,
			RequiresReview: true, Reason: conflictingPaymentEvidenceReason}, nil
	}
	knownWithoutOutcome := evidence.TxKnown && !evidence.TxSucceeded && !evidence.TxFailed && !evidence.NullifierSpent
	if knownWithoutOutcome && txEvidenceMatchesOperation(operation, evidence) &&
		batchItemEvidenceMatches(operation, evidence) && comparePaymentFields(operation, evidence) == paymentMismatch {
		return s.recordPaymentEvidenceConflict(ctx, reservation, operation)
	}
	// A wallet lookup alone identifies the input, not the transaction that spent it.
	if operation != nil && firstNonEmpty(operation.TxHash, operation.TxBytesHash, operation.SignDocHash) != "" &&
		firstNonEmpty(evidence.TxHash, evidence.TxBytesHash, evidence.SignDocHash, evidence.OutputCommitment, evidence.DisclosureDigest, evidence.AuditDisclosureDigest) == "" &&
		(evidence.NullifierSpent || evidence.NullifierStatusKnown) && !evidence.TxFailed && !evidence.TxSucceeded {
		if IsTerminalReservationStatus(reservation.Status) {
			review, reason := terminalReservationReview(reservation.Status, operation, OperationEvidence{})
			return &ReconcileResult{ReservationStatus: reservation.Status, OperationStatus: operation.Status, RequiresReview: review, Reason: reason}, nil
		}
		return &ReconcileResult{ReservationStatus: reservation.Status, OperationStatus: operation.Status,
			RequiresReview: reservation.Status == StatusManualReview || operationStatusRequiresReview(operation.Status), Reason: "awaiting the spending transaction"}, nil
	}
	if IsTerminalReservationStatus(reservation.Status) {
		if txEvidenceMatchesOperation(operation, evidence) {
			scoped := batchItemEvidenceMatches(operation, evidence)
			disputedSuccess := reservation.Status == StatusConfirmedSpent && operation.Status == OperationStatusSucceeded &&
				(evidence.TxFailed || (!knownWithoutOutcome && scoped && operation.PaymentReviewReason() == "" &&
					comparePaymentEvidence(operation, evidence) == paymentMismatch))
			disputedFailure := reservation.Status == StatusFailed && evidence.TxSucceeded && scoped
			if disputedSuccess || disputedFailure {
				return s.recordPaymentEvidenceConflict(ctx, reservation, operation)
			}
		}
		operationStatus := currentOperationStatus(operation)
		requiresReview, reason := terminalReservationReview(reservation.Status, operation, evidence)
		return &ReconcileResult{
			ReservationStatus: reservation.Status,
			OperationStatus:   operationStatus,
			RequiresReview:    requiresReview,
			Reason:            reason,
		}, nil
	}
	txKnown := evidence.TxKnown || evidence.TxSucceeded || evidence.TxFailed
	if !txKnown && !evidence.NullifierSpent {
		if reservation.Status == StatusManualReview {
			return &ReconcileResult{
				ReservationStatus: reservation.Status,
				OperationStatus:   currentOperationStatus(operation),
				RequiresReview:    true,
				Reason:            "reservation requires manual review",
			}, nil
		}
		if reservation.Status == StatusUnknown {
			return reconciledResult(StatusUnknown, currentOperationStatus(operation), OperationStatusUnknown, "tx and nullifier state are unknown"), nil
		}
		return s.reconcileReservationOperation(ctx, reservation, operation, StatusUnknown, OperationStatusUnknown, "tx and nullifier state are unknown")
	}

	if evidence.TxFailed && !evidence.NullifierSpent {
		if !txEvidenceMatchesOperation(operation, evidence) {
			return s.reconcileReservationOperation(ctx, reservation, operation, StatusManualReview, OperationStatusManualReview, "failed tx evidence does not match operation")
		}
		return s.reconcileReservationOperation(ctx, reservation, operation, StatusFailed, OperationStatusFailed, "tx failed and nullifier is unspent")
	}

	if evidence.TxSucceeded || evidence.NullifierSpent {
		match := comparePaymentEvidence(operation, evidence)
		if match == paymentUnverifiable {
			const reason = "stored operation is missing expected payment evidence"
			if reservation.Status == StatusManualReview {
				return &ReconcileResult{ReservationStatus: StatusManualReview, OperationStatus: operation.Status,
					RequiresReview: true, Reason: reason}, nil
			}
			return s.reconcileReservationOperation(ctx, reservation, operation, StatusManualReview, OperationStatusManualReview, reason)
		}
		if match == paymentIncomplete {
			return &ReconcileResult{
				ReservationStatus: reservation.Status, OperationStatus: operation.Status,
				RequiresReview: reservation.Status == StatusManualReview || operationStatusRequiresReview(operation.Status),
				Reason:         "awaiting payment evidence for the submitted transaction",
			}, nil
		}
		if match == paymentMismatch {
			// Propose a durable dispute only for evidence bound to this payment.
			// The store uses the current operation status to resolve concurrent siblings.
			if txEvidenceMatchesOperation(operation, evidence) && (evidence.TxFailed || batchItemEvidenceMatches(operation, evidence)) {
				dispute := *operation
				dispute.PaymentEvidenceConflict = true
				operation = &dispute
			}
			return s.reconcileReservationOperation(ctx, reservation, operation, StatusConfirmedSpent, OperationStatusConflictSpent, "nullifier spent but evidence does not match operation")
		}

		result, err := s.reconcileReservationOperation(ctx, reservation, operation, StatusConfirmedSpent, OperationStatusSucceeded, "operation evidence matched")
		if err != nil {
			return nil, err
		}
		if !result.RequiresReview && operation.PayrollID != "" {
			if reason := operation.PaymentReviewReason(); reason != "" {
				result.RequiresReview, result.Reason = true, reason
			}
		}
		return result, nil
	}

	if evidence.TxKnown && txEvidenceMatchesOperation(operation, evidence) &&
		(!evidence.BatchItemIndexKnown || batchItemEvidenceMatches(operation, evidence)) {
		return &ReconcileResult{ReservationStatus: reservation.Status, OperationStatus: operation.Status,
			RequiresReview: reservation.Status == StatusManualReview || operationStatusRequiresReview(operation.Status),
			Reason:         "awaiting the transaction outcome"}, nil
	}

	return &ReconcileResult{ReservationStatus: reservation.Status, OperationStatus: OperationStatusUnknown, RequiresReview: true, Reason: "unhandled reconcile evidence"}, ErrManualReviewRequired
}

func reconciledResult(reservationStatus ReservationStatus, operationStatus OperationStatus, requestedOperationStatus OperationStatus, reason string) *ReconcileResult {
	result := &ReconcileResult{
		ReservationStatus: reservationStatus,
		OperationStatus:   operationStatus,
		Reason:            reason,
	}
	if reservationStatus == StatusFailed && requestedOperationStatus == OperationStatusFailed && operationStatus == OperationStatusConflictSpent {
		return result
	}
	if operationStatus != requestedOperationStatus && IsTerminalOperationStatus(operationStatus) {
		result.RequiresReview = true
		result.Reason = "operation already terminal; preserved existing status"
	}
	return result
}

func currentOperationStatus(operation *PayrollOperation) OperationStatus {
	if operation == nil {
		return OperationStatusUnknown
	}
	return operation.Status
}

func operationStatusRequiresReview(status OperationStatus) bool {
	switch status {
	case OperationStatusConflictSpent, OperationStatusManualReview:
		return true
	default:
		return false
	}
}

func terminalReservationReview(reservationStatus ReservationStatus, operation *PayrollOperation, evidence OperationEvidence) (bool, string) {
	operationStatus := currentOperationStatus(operation)
	if operation != nil && operation.PaymentEvidenceConflict {
		return true, conflictingPaymentEvidenceReason
	}
	if reservationStatus == StatusFailed && operationStatus == OperationStatusConflictSpent && !evidence.NullifierSpent && !evidence.TxSucceeded {
		return false, "input was unspent on the failed transaction"
	}
	if operationStatusRequiresReview(operationStatus) {
		return true, "terminal operation requires review"
	}
	if reservationStatus == StatusConfirmedSpent && operationStatus != OperationStatusSucceeded {
		return true, "terminal spent reservation has no successful operation evidence"
	}
	if reservationStatus == StatusConfirmedSpent {
		if reason := operation.PaymentReviewReason(); reason != "" {
			return true, reason
		}
	}
	if reservationStatus == StatusConfirmedSpent && evidence != (OperationEvidence{}) && comparePaymentEvidence(operation, evidence) == paymentMismatch {
		return true, "new evidence conflicts with the completed payment"
	}
	if reservationStatus == StatusFailed && (operationStatus == OperationStatusSucceeded || evidence.NullifierSpent || evidence.TxSucceeded) {
		return true, "new or stored evidence conflicts with the failed reservation"
	}
	return false, "reservation is already terminal"
}

func (s Service) recordPaymentEvidenceConflict(ctx context.Context, reservation *NoteReservation, operation *PayrollOperation) (*ReconcileResult, error) {
	conflict := *operation
	conflict.PaymentEvidenceConflict = true
	return s.reconcileReservationOperation(ctx, reservation, &conflict, reservation.Status, operation.Status, conflictingPaymentEvidenceReason)
}

func (s Service) reconcileReservationOperation(ctx context.Context, reservation *NoteReservation, operation *PayrollOperation, reservationStatus ReservationStatus, operationStatus OperationStatus, reason string) (*ReconcileResult, error) {
	if RequiresLeaseToken(reservation.Status, reservationStatus) {
		return nil, fmt.Errorf("%w: %s -> %s requires lease token", ErrLeaseMismatch, reservation.Status, reservationStatus)
	}

	now := s.now()
	var operationUpdate *PayrollOperation
	if operation != nil {
		updated := *operation
		updated.Status = operationStatus
		updated.UpdatedAt = now
		operationUpdate = &updated
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	updatedReservation, updatedOperation, err := s.Store.CompareAndSetReservationStatusWithOperation(ctx, reservation.ReservationID, reservation.Status, reservationStatus, operationUpdate, now)
	if err != nil {
		return nil, err
	}
	storedStatus := operationStatus
	if updatedOperation != nil {
		storedStatus = updatedOperation.Status
		if updatedOperation.PaymentEvidenceConflict {
			return &ReconcileResult{ReservationStatus: updatedReservation.Status, OperationStatus: storedStatus,
				RequiresReview: true, Reason: conflictingPaymentEvidenceReason}, nil
		}
	}
	if operationStatusRequiresReview(operationStatus) {
		return &ReconcileResult{ReservationStatus: updatedReservation.Status, OperationStatus: storedStatus,
			RequiresReview: true, Reason: reason}, nil
	}
	return reconciledResult(updatedReservation.Status, storedStatus, operationStatus, reason), nil
}

// ValidAuditDigest reports whether value encodes a 32-byte envelope hash.
func ValidAuditDigest(value string) bool {
	return validHex32(value)
}

func validHex32(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

// NormalizeAuditDigest canonicalizes hexadecimal hashes while preserving legacy opaque values.
func NormalizeAuditDigest(value string) string {
	return normalizeHex32(value)
}

// NormalizeOutputCommitment canonicalizes a 32-byte hexadecimal commitment and preserves legacy opaque values.
func NormalizeOutputCommitment(value string) string {
	return normalizeHex32(value)
}

func normalizeHex32(value string) string {
	value = strings.TrimSpace(value)
	if validHex32(value) {
		return strings.ToLower(value)
	}
	return value
}

// ExpectedAuditDigest also reads the original single-disclosure field in older operations.
func (operation PayrollOperation) ExpectedAuditDigest() string {
	return auditDigest(operation.ExpectedAuditDisclosureDigest, operation.ExpectedDisclosureDigest)
}

// HasStoredPaymentEvidence reports whether a completed payment retains its required evidence.
func (operation PayrollOperation) HasStoredPaymentEvidence() bool {
	return strings.TrimSpace(operation.ExpectedOutputCommitment) != "" &&
		ValidAuditDigest(operation.ExpectedAuditDigest()) &&
		(strings.TrimSpace(operation.TxHash) != "" || strings.TrimSpace(operation.TxBytesHash) != "" || strings.TrimSpace(operation.SignDocHash) != "")
}

const conflictingPaymentEvidenceReason = "receipt conflicts with stored payment evidence"

// PaymentReviewReason identifies missing proof or employee attribution on a stored payment.
func (operation PayrollOperation) PaymentReviewReason() string {
	if operation.PaymentEvidenceConflict {
		return conflictingPaymentEvidenceReason
	}
	if !operation.HasStoredPaymentEvidence() {
		return "stored operation is missing payment evidence"
	}
	if operation.PayrollID != "" && operation.ExpectedEmployeeIDHash == "" {
		return "stored operation does not bind the employee"
	}
	return ""
}

// An empty result also prevents contradictory aliases from matching either value.
func auditDigest(current, legacy string) string {
	current, legacy = NormalizeAuditDigest(current), NormalizeAuditDigest(legacy)
	if current != "" && legacy != "" && current != legacy {
		return ""
	}
	return firstNonEmpty(current, legacy)
}

type paymentMatch uint8

const (
	paymentMismatch paymentMatch = iota
	paymentIncomplete
	paymentUnverifiable
	paymentComplete
)

func comparePaymentEvidence(operation *PayrollOperation, evidence OperationEvidence) paymentMatch {
	if evidence.TxFailed || !txEvidenceMatchesOperation(operation, evidence) {
		return paymentMismatch
	}
	if operation.ExpectedAuditDigest() == "" && firstNonEmpty(operation.ExpectedAuditDisclosureDigest, operation.ExpectedDisclosureDigest) != "" {
		return paymentMismatch
	}
	match := comparePaymentFields(operation, evidence)
	if operation.BatchItemIndexKnown {
		if !evidence.BatchItemIndexKnown {
			if match == paymentComplete {
				match = paymentIncomplete
			}
		} else if !batchItemEvidenceMatches(operation, evidence) {
			return paymentMismatch
		}
	}
	return match
}

// comparePaymentFields allows missing observations and compares any known field against its pin.
func comparePaymentFields(operation *PayrollOperation, evidence OperationEvidence) paymentMatch {
	match := paymentComplete
	for _, field := range []struct {
		expected, actual string
		required         bool
	}{
		{NormalizeOutputCommitment(operation.ExpectedOutputCommitment), NormalizeOutputCommitment(evidence.OutputCommitment), true},
		{operation.ExpectedAuditDigest(), auditDigest(evidence.AuditDisclosureDigest, evidence.DisclosureDigest), true},
		{operation.ExpectedRecipientHash, evidence.RecipientHash, true},
		{operation.ExpectedAmountHash, evidence.AmountHash, true},
		{operation.ExpectedDenom, evidence.Denom, true},
		{operation.ExpectedUserDisclosureDigest, evidence.UserDisclosureDigest, false},
		{operation.ExpectedSelfViewDisclosureDigest, evidence.SelfViewDisclosureDigest, false},
	} {
		expected, actual := strings.TrimSpace(field.expected), strings.TrimSpace(field.actual)
		if !field.required && expected == "" {
			continue
		}
		if expected == "" {
			match = paymentUnverifiable
		} else if actual == "" {
			if match == paymentComplete {
				match = paymentIncomplete
			}
		} else if actual != expected {
			return paymentMismatch
		}
	}
	return match
}

func samePaymentEvidenceScope(current, observed PayrollOperation) bool {
	return current.TxHash == observed.TxHash && current.TxBytesHash == observed.TxBytesHash &&
		current.SignDocHash == observed.SignDocHash && current.BatchItemIndexKnown == observed.BatchItemIndexKnown &&
		(!current.BatchItemIndexKnown || current.BatchItemIndex == observed.BatchItemIndex)
}

func batchItemEvidenceMatches(operation *PayrollOperation, evidence OperationEvidence) bool {
	return !operation.BatchItemIndexKnown || (evidence.BatchItemIndexKnown && operation.BatchItemIndex == evidence.BatchItemIndex)
}

func txEvidenceMatchesOperation(operation *PayrollOperation, evidence OperationEvidence) bool {
	if operation == nil {
		return false
	}
	matched := false
	if txMatched, ok := txIdentityMatches(
		[]string{operation.TxHash, operation.TxBytesHash},
		[]string{evidence.TxHash, evidence.TxBytesHash},
	); !ok {
		return false
	} else if txMatched {
		matched = true
	}
	if expected := normalizedTxIdentity(operation.SignDocHash); expected != "" {
		actual := normalizedTxIdentity(evidence.SignDocHash)
		if actual == expected {
			matched = true
		} else if actual != "" {
			return false
		}
	}
	return matched
}

func txIdentityMatches(expectedValues []string, actualValues []string) (bool, bool) {
	expected := make(map[string]struct{}, len(expectedValues))
	for _, value := range expectedValues {
		if normalized := normalizedTxIdentity(value); normalized != "" {
			expected[normalized] = struct{}{}
		}
	}
	if len(expected) == 0 {
		return false, true
	}

	matched := false
	for _, value := range actualValues {
		normalized := normalizedTxIdentity(value)
		if normalized == "" {
			continue
		}
		if _, ok := expected[normalized]; !ok {
			return false, false
		}
		matched = true
	}
	return matched, true
}

func normalizedTxIdentity(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
