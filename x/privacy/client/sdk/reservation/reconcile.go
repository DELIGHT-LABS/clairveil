package reservation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	reservation, err := s.Store.GetReservation(ctx, reservationID)
	if err != nil {
		return nil, err
	}
	var operation *PayrollOperation
	if reservation.OperationID != "" {
		operation, err = s.Store.GetOperation(ctx, reservation.OperationID)
		if err != nil {
			return nil, err
		}
	}
	if operation != nil && operation.PaymentEvidenceConflict {
		return &ReconcileResult{ReservationStatus: reservation.Status, OperationStatus: operation.Status,
			RequiresReview: true, Reason: conflictingPaymentEvidenceReason}, nil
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
		if operation != nil && !operation.PaymentEvidenceConflict && txEvidenceMatchesOperation(operation, evidence) {
			// Only a contradiction bound to this payment belongs in its durable record.
			scoped := !operation.BatchItemIndexKnown || (evidence.BatchItemIndexKnown && operation.BatchItemIndex == evidence.BatchItemIndex)
			disputedSuccess := reservation.Status == StatusConfirmedSpent && operation.Status == OperationStatusSucceeded &&
				operation.PaymentReviewReason() == "" && (evidence.TxFailed || (scoped && comparePaymentEvidence(operation, evidence) == paymentMismatch))
			disputedFailure := reservation.Status == StatusFailed && operation.Status == OperationStatusFailed && evidence.TxSucceeded && scoped
			if disputedSuccess || disputedFailure {
				operation.PaymentEvidenceConflict = true
				_, updated, err := s.Store.CompareAndSetReservationStatusWithOperation(ctx, reservationID, reservation.Status, reservation.Status, operation, s.now())
				if err != nil {
					return nil, err
				}
				operation = updated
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
		updated, operationStatus, err := s.reconcileReservationOperation(ctx, reservation, operation, StatusUnknown, OperationStatusUnknown)
		if err != nil {
			return nil, err
		}
		return reconciledResult(updated.Status, operationStatus, OperationStatusUnknown, "tx and nullifier state are unknown"), nil
	}

	if evidence.TxFailed && !evidence.NullifierSpent {
		if !txEvidenceMatchesOperation(operation, evidence) {
			updated, operationStatus, err := s.reconcileReservationOperation(ctx, reservation, operation, StatusManualReview, OperationStatusManualReview)
			if err != nil {
				return nil, err
			}
			return &ReconcileResult{
				ReservationStatus: updated.Status,
				OperationStatus:   operationStatus,
				RequiresReview:    true,
				Reason:            "failed tx evidence does not match operation",
			}, nil
		}
		reservationStatus, operationStatusTarget := failedTxReconcileTarget(operation)
		if reservation.Status == reservationStatus {
			return reconciledResult(reservation.Status, currentOperationStatus(operation), operationStatusTarget, "tx failed and nullifier is unspent"), nil
		}
		updated, operationStatus, err := s.reconcileReservationOperation(ctx, reservation, operation, reservationStatus, operationStatusTarget)
		if err != nil {
			return nil, err
		}
		return reconciledResult(updated.Status, operationStatus, operationStatusTarget, "tx failed and nullifier is unspent"), nil
	}

	if evidence.TxSucceeded || evidence.NullifierSpent {
		match := comparePaymentEvidence(operation, evidence)
		if match == paymentUnverifiable {
			status := operation.Status
			if reservation.Status != StatusManualReview {
				_, status, err = s.reconcileReservationOperation(ctx, reservation, operation, StatusManualReview, OperationStatusManualReview)
				if err != nil {
					return nil, err
				}
			}
			return &ReconcileResult{ReservationStatus: StatusManualReview, OperationStatus: status,
				RequiresReview: true, Reason: "stored operation is missing expected payment evidence"}, nil
		}
		if match == paymentIncomplete {
			return &ReconcileResult{
				ReservationStatus: reservation.Status, OperationStatus: operation.Status,
				RequiresReview: reservation.Status == StatusManualReview || operationStatusRequiresReview(operation.Status),
				Reason:         "awaiting payment evidence for the submitted transaction",
			}, nil
		}
		if match == paymentMismatch {
			updated, operationStatus, updateErr := s.reconcileReservationOperation(ctx, reservation, operation, StatusConfirmedSpent, OperationStatusConflictSpent)
			if updateErr != nil {
				return nil, updateErr
			}
			return &ReconcileResult{
				ReservationStatus: updated.Status,
				OperationStatus:   operationStatus,
				RequiresReview:    true,
				Reason:            "nullifier spent but evidence does not match operation",
			}, nil
		}

		updated, operationStatus, updateErr := s.reconcileReservationOperation(ctx, reservation, operation, StatusConfirmedSpent, OperationStatusSucceeded)
		if updateErr != nil {
			return nil, updateErr
		}
		result := reconciledResult(updated.Status, operationStatus, OperationStatusSucceeded, "operation evidence matched")
		if !result.RequiresReview && operation.PayrollID != "" {
			if reason := operation.PaymentReviewReason(); reason != "" {
				result.RequiresReview, result.Reason = true, reason
			}
		}
		return result, nil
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

func failedTxReconcileTarget(operation *PayrollOperation) (ReservationStatus, OperationStatus) {
	if operation != nil && operation.Status == OperationStatusSucceeded {
		return StatusManualReview, OperationStatusManualReview
	}
	return StatusFailed, OperationStatusFailed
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

func (s Service) reconcileReservationOperation(ctx context.Context, reservation *NoteReservation, operation *PayrollOperation, reservationStatus ReservationStatus, operationStatus OperationStatus) (*NoteReservation, OperationStatus, error) {
	if RequiresLeaseToken(reservation.Status, reservationStatus) {
		return nil, "", fmt.Errorf("%w: %s -> %s requires lease token", ErrLeaseMismatch, reservation.Status, reservationStatus)
	}

	now := s.now()
	var operationUpdate *PayrollOperation
	if operation != nil {
		updated := *operation
		updated.Status = operationStatus
		updated.UpdatedAt = now
		operationUpdate = &updated
	}
	updatedReservation, updatedOperation, err := s.Store.CompareAndSetReservationStatusWithOperation(ctx, reservation.ReservationID, reservation.Status, reservationStatus, operationUpdate, now)
	if err != nil {
		return nil, "", err
	}
	if updatedOperation != nil {
		return updatedReservation, updatedOperation.Status, nil
	}
	return updatedReservation, operationStatus, nil
}

// ValidAuditDigest reports whether value encodes a 32-byte envelope hash.
func ValidAuditDigest(value string) bool {
	if len(value) != 2*sha256.Size {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

// NormalizeAuditDigest canonicalizes hexadecimal hashes while preserving legacy opaque values.
func NormalizeAuditDigest(value string) string {
	value = strings.TrimSpace(value)
	if ValidAuditDigest(value) {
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
	expectedDigest := operation.ExpectedAuditDigest()
	actualDigest := auditDigest(evidence.AuditDisclosureDigest, evidence.DisclosureDigest)
	if expectedDigest == "" && firstNonEmpty(operation.ExpectedAuditDisclosureDigest, operation.ExpectedDisclosureDigest) != "" {
		return paymentMismatch
	}
	match := paymentComplete
	for _, field := range []struct {
		expected, actual string
		required         bool
	}{
		{operation.ExpectedOutputCommitment, evidence.OutputCommitment, true},
		{expectedDigest, actualDigest, true},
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
	if operation.BatchItemIndexKnown {
		if !evidence.BatchItemIndexKnown {
			if match == paymentComplete {
				match = paymentIncomplete
			}
		} else if operation.BatchItemIndex != evidence.BatchItemIndex {
			return paymentMismatch
		}
	}
	return match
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
