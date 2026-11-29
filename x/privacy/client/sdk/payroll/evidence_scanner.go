package payroll

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	privacyreservation "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/reservation"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
	privacyv2 "github.com/DELIGHT-LABS/clairveil/x/privacy/types/v2"
)

type TxObservation struct {
	Tx     json.RawMessage `json:"tx,omitempty"`
	TxHash string          `json:"tx_hash,omitempty"`
	Height int64           `json:"height,omitempty"`
	Code   uint32          `json:"code,omitempty"`
	RawLog string          `json:"raw_log,omitempty"`
	Events []ChainEvent    `json:"events,omitempty"`
}

type ChainEvent struct {
	Type       string                `json:"type"`
	Attributes []ChainEventAttribute `json:"attributes,omitempty"`
}

type ChainEventAttribute struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type NullifierStatus struct {
	Nullifier string `json:"nullifier"`
	Used      bool   `json:"used"`
}

// UnmarshalJSON requires an explicit result for every reported nullifier.
func (s *NullifierStatus) UnmarshalJSON(data []byte) error {
	var result struct {
		Nullifier string `json:"nullifier"`
		Used      *bool  `json:"used"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return err
	}
	if result.Used == nil {
		return fmt.Errorf("nullifier status requires used")
	}
	*s = NullifierStatus{Nullifier: result.Nullifier, Used: *result.Used}
	return nil
}

// ReadNullifierStatuses reads a saved lookup list or a wrapped statuses array.
func ReadNullifierStatuses(path string) ([]NullifierStatus, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	bz, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var wrapped struct {
		Statuses []NullifierStatus `json:"statuses"`
	}
	if err := json.Unmarshal(bz, &wrapped); err == nil && wrapped.Statuses != nil {
		return wrapped.Statuses, nil
	}
	var statuses []NullifierStatus
	if err := json.Unmarshal(bz, &statuses); err == nil && statuses != nil {
		return statuses, nil
	}
	return nil, fmt.Errorf("nullifier status file is empty or invalid")
}

type ScannedOperationEvidence struct {
	ReservationID string                               `json:"reservation_id"`
	OperationID   string                               `json:"operation_id,omitempty"`
	ItemID        string                               `json:"item_id,omitempty"`
	Evidence      privacyreservation.OperationEvidence `json:"evidence"`
}

type EvidenceScanReport struct {
	TxHash              string                     `json:"tx_hash,omitempty"`
	TxKnown             bool                       `json:"tx_known"`
	TxSucceeded         bool                       `json:"tx_succeeded"`
	TxFailed            bool                       `json:"tx_failed"`
	ObservedEvents      int                        `json:"observed_events"`
	ScannedReservations int                        `json:"scanned_reservations"`
	Evidence            []ScannedOperationEvidence `json:"evidence"`
	Warnings            []string                   `json:"warnings,omitempty"`
}

type EvidenceScanner struct {
	Store      privacyreservation.Store
	LookupKeys privacyreservation.NullifierLookupKeys
}

func (s EvidenceScanner) ScanTransferBatch(ctx context.Context, plan PayrollPlan, tx TxObservation, nullifiers []NullifierStatus) (*EvidenceScanReport, error) {
	if s.Store == nil {
		return nil, fmt.Errorf("reservation store is required")
	}
	for _, item := range plan.Items {
		if err := item.ValidateDisclosurePolicy(); err != nil {
			return nil, fmt.Errorf("payroll item %s: %w", item.ItemID, err)
		}
	}
	plan = normalizePayrollPlan(plan)
	tx = normalizeTxObservation(tx)
	spentByNullifier, err := nullifierStatusMap(nullifiers)
	if err != nil {
		return nil, err
	}
	transferEvents, err := shieldedTransferEvents(tx)
	if err != nil {
		return nil, err
	}
	report := &EvidenceScanReport{
		TxHash:         tx.TxHash,
		TxKnown:        tx.TxHash != "" || tx.RawLog != "" || tx.Height != 0 || len(tx.Events) > 0,
		TxSucceeded:    tx.Code == 0 && (tx.TxHash != "" || len(tx.Events) > 0 || tx.Height != 0),
		TxFailed:       tx.Code != 0 && (tx.TxHash != "" || tx.RawLog != "" || tx.Height != 0 || len(tx.Events) > 0),
		ObservedEvents: len(transferEvents),
		Evidence:       make([]ScannedOperationEvidence, 0),
	}
	if len(transferEvents) < len(plan.Items) {
		report.Warnings = append(report.Warnings, fmt.Sprintf("observed %d shielded_transfer events for %d payroll items", len(transferEvents), len(plan.Items)))
	}

	hasFailedTxEvidence := report.TxFailed && report.TxKnown
	if len(transferEvents) == 0 && len(spentByNullifier) == 0 && !hasFailedTxEvidence {
		return report, nil
	}
	stored, err := s.Store.ListReservations(ctx, privacyreservation.ReservationFilter{})
	if err != nil {
		return nil, err
	}
	reservationsByID := make(map[string]privacyreservation.NoteReservation, len(stored))
	for _, reservation := range stored {
		reservationsByID[reservation.ReservationID] = reservation
	}

	transferAttrs := make([]map[string]string, 0, len(transferEvents))
	for _, event := range transferEvents {
		transferAttrs = append(transferAttrs, eventAttributes(event))
	}
	eventsHaveNullifiers := slices.ContainsFunc(transferAttrs, func(attrs map[string]string) bool {
		return normalizeEvidenceHex(attrs[privacytypes.AttributeKeyNullifier1]) != "" ||
			normalizeEvidenceHex(attrs[privacytypes.AttributeKeyNullifier2]) != ""
	})
	var legacyMatches map[int]legacyTransferMatch
	if report.TxSucceeded && len(transferAttrs) > 0 && !eventsHaveNullifiers && tx.TxHash != "" {
		legacyMatches, err = s.matchLegacyTransferEvents(ctx, plan, tx.TxHash, transferAttrs, reservationsByID)
		if err != nil {
			return nil, err
		}
	}
	usedEvents := make(map[int]struct{}, len(transferEvents))
	for itemIndex, item := range plan.Items {
		reservations := make([]privacyreservation.NoteReservation, 0, len(item.InputNotes))
		matchers := make([]func(string) bool, 0, len(item.InputNotes))
		for _, note := range item.InputNotes {
			reservationID := note.ReservationID
			if reservationID == "" {
				reservationID = ReservationIDForInputNote(item.OperationID, note.NoteID)
			}
			reservation, exists := reservationsByID[reservationID]
			if !exists {
				return nil, fmt.Errorf("reservation %s: %w", reservationID, privacyreservation.ErrReservationNotFound)
			}
			if reservation.OperationID != item.OperationID {
				return nil, fmt.Errorf("reservation %s does not belong to operation %s", reservationID, item.OperationID)
			}
			reservations = append(reservations, reservation)
			if eventsHaveNullifiers || len(spentByNullifier) > 0 {
				match, err := s.LookupKeys.Matcher(reservation)
				if err != nil {
					return nil, err
				}
				matchers = append(matchers, match)
			}
		}
		legacyMatch := legacyMatches[itemIndex]
		attrs := legacyMatch.attrs
		if eventsHaveNullifiers {
			attrs = transferEventAttributesForItem(transferAttrs, usedEvents, matchers)
		}
		hasEvent := attrs != nil
		operation := legacyMatch.operation
		for i := range reservations {
			var spent, known, receiptSpent bool
			if len(matchers) > 0 {
				match := matchers[i]
				spent, known = observedNullifierStatus(match, spentByNullifier)
				// A successful signed V2 message proves the spend even if a lookup says unspent.
				if !known || attrs["execution_id"] != "" {
					spent = matchesTransferNullifier(match, attrs)
				}
				if report.TxSucceeded && !hasEvent {
					// Legacy partial matches still require an explicit spent status.
					receiptSpent = slices.ContainsFunc(transferAttrs, func(candidate map[string]string) bool {
						return (candidate["execution_id"] != "" || (known && spent)) && matchesTransferNullifier(match, candidate)
					})
					spent = spent || receiptSpent
				}
			}
			if (hasFailedTxEvidence || !hasEvent) && !known && !receiptSpent {
				continue
			}
			if operation == nil {
				operation, err = s.Store.GetOperation(ctx, item.OperationID)
				if err != nil {
					return nil, err
				}
				if attrs["execution_id"] != "" && (operation.ExpectedOutputCommitment == "" || operation.ExpectedAuditDigest() == "" ||
					(operation.TxHash == "" && operation.TxBytesHash == "")) {
					report.Warnings = append(report.Warnings, fmt.Sprintf("operation %s lacks submitted payment evidence", item.OperationID))
					break
				}
			}
			reservation := &reservations[i]
			if (hasFailedTxEvidence || !hasEvent || !eventsHaveNullifiers) && !receiptSpent &&
				!receiptAppliesWithoutInputMatch(tx, reservation, operation, hasEvent) {
				continue
			}
			evidence := privacyreservation.OperationEvidence{
				TxHash:               tx.TxHash,
				NullifierSpent:       spent,
				NullifierStatusKnown: known || spent,
				TxSucceeded:          report.TxSucceeded && hasEvent,
				TxFailed:             hasFailedTxEvidence,
				TxKnown:              report.TxKnown && (hasEvent || hasFailedTxEvidence),
			}
			if !receiptSpent {
				evidence.OutputCommitment = attrs[privacytypes.AttributeKeyCommitment1]
				evidence.DisclosureDigest = attrs[privacytypes.AttributeKeyAuditDisclosureDigest]
				evidence.UserDisclosureDigest = attrs[privacytypes.AttributeKeyUserDisclosureDigest]
				evidence.AuditDisclosureDigest = attrs[privacytypes.AttributeKeyAuditDisclosureDigest]
				evidence.SelfViewDisclosureDigest = attrs[privacytypes.AttributeKeySelfViewDisclosureDigest]
				evidence.RecipientHash = item.ExpectedRecipientHash
				evidence.AmountHash = item.ExpectedAmountHash
				evidence.Denom = item.Denom
				evidence.BatchItemIndex = itemIndex
				if operation.BatchItemIndexKnown {
					evidence.BatchItemIndex = operation.BatchItemIndex
				}
				evidence.BatchItemIndexKnown = true
			}
			report.Evidence = append(report.Evidence, ScannedOperationEvidence{
				ReservationID: reservation.ReservationID,
				OperationID:   operation.OperationID,
				ItemID:        operation.ItemID,
				Evidence:      evidence,
			})
			report.ScannedReservations++
		}
	}
	return report, nil
}

func transferEventAttributesForItem(events []map[string]string, usedEvents map[int]struct{}, matchers []func(string) bool) map[string]string {
	for eventIndex, attrs := range events {
		if _, used := usedEvents[eventIndex]; used {
			continue
		}
		if eventMatchesItemNullifiers(matchers, attrs) {
			usedEvents[eventIndex] = struct{}{}
			return attrs
		}
	}
	return nil
}

type legacyTransferMatch struct {
	operation *privacyreservation.PayrollOperation
	attrs     map[string]string
}

func (s EvidenceScanner) matchLegacyTransferEvents(ctx context.Context, plan PayrollPlan, txHash string, events []map[string]string, reservations map[string]privacyreservation.NoteReservation) (map[int]legacyTransferMatch, error) {
	hash := normalizedTxIdentity(txHash)
	matches := make(map[int]legacyTransferMatch, len(events))
	matchedOperations := make(map[string]bool, len(events))
	lastKnownIndex := -1
	for itemIndex, item := range plan.Items {
		if len(item.InputNotes) == 0 {
			continue
		}
		operation, err := s.Store.GetOperation(ctx, item.OperationID)
		if err != nil {
			return nil, err
		}
		if !storedTxHashMatches(hash, operation.TxHash, operation.TxBytesHash) {
			continue
		}
		// Only the operations in this transaction contribute to its event positions.
		if len(matches) == len(events) || matchedOperations[operation.OperationID] {
			return nil, nil
		}
		if operation.BatchItemIndexKnown {
			if operation.BatchItemIndex <= lastKnownIndex {
				return nil, nil
			}
			lastKnownIndex = operation.BatchItemIndex
		}
		attrs := events[len(matches)]
		expected := privacyreservation.NormalizeOutputCommitment(operation.ExpectedOutputCommitment)
		if expected != "" && expected != privacyreservation.NormalizeOutputCommitment(attrs[privacytypes.AttributeKeyCommitment1]) {
			return nil, nil
		}
		matches[itemIndex] = legacyTransferMatch{operation: operation, attrs: attrs}
		matchedOperations[operation.OperationID] = true
	}
	if len(matches) != len(events) {
		return nil, nil
	}
	for _, reservation := range reservations {
		// A receipt with missing operations or inconsistent stored identities cannot be mapped by position.
		if normalizedTxIdentity(reservation.TxHash) == "" && normalizedTxIdentity(reservation.TxBytesHash) == "" {
			continue
		}
		if matchedOperations[reservation.OperationID] != storedTxHashMatches(hash, reservation.TxHash, reservation.TxBytesHash) {
			return nil, nil
		}
	}
	return matches, nil
}

func storedTxHashMatches(hash, txHash, txBytesHash string) bool {
	return hash != "" && (hash == normalizedTxIdentity(txHash) || hash == normalizedTxIdentity(txBytesHash))
}

func eventMatchesItemNullifiers(matchers []func(string) bool, attrs map[string]string) bool {
	for _, match := range matchers {
		if !matchesTransferNullifier(match, attrs) {
			return false
		}
	}
	return len(matchers) > 0
}

func matchesTransferNullifier(match func(string) bool, attrs map[string]string) bool {
	return match(attrs[privacytypes.AttributeKeyNullifier1]) || match(attrs[privacytypes.AttributeKeyNullifier2])
}

func observedNullifierStatus(match func(string) bool, statuses map[string]bool) (used bool, known bool) {
	for nullifier, spent := range statuses {
		if match(nullifier) {
			return spent, true
		}
	}
	return false, false
}

func receiptAppliesWithoutInputMatch(tx TxObservation, reservation *privacyreservation.NoteReservation, operation *privacyreservation.PayrollOperation, hasEvent bool) bool {
	hash := normalizedTxIdentity(tx.TxHash)
	hasStoredHash := false
	for _, stored := range []string{reservation.TxHash, reservation.TxBytesHash, operation.TxHash, operation.TxBytesHash} {
		if candidate := normalizedTxIdentity(stored); candidate != "" {
			hasStoredHash = true
			if candidate == hash {
				// A matching success receipt may arrive before its payment event.
				return tx.Code != 0 || hasEvent
			}
		}
	}
	// Without a receipt or a stored hash, standalone nullifier observations still apply.
	return tx.Code == 0 && (hash == "" || (!hasStoredHash && len(tx.Events) == 0))
}

func ParseTxObservationJSON(bz []byte) (TxObservation, error) {
	if !json.Valid(bz) {
		return TxObservation{}, fmt.Errorf("invalid transaction observation JSON")
	}
	decoder := json.NewDecoder(bytes.NewReader(bz))
	decoder.UseNumber()
	var raw map[string]any
	if err := decoder.Decode(&raw); err != nil {
		return TxObservation{}, err
	}
	source := raw
	if response, exists := raw["tx_response"]; exists {
		var ok bool
		source, ok = response.(map[string]any)
		if !ok {
			return TxObservation{}, fmt.Errorf("tx_response must be a JSON object")
		}
	}
	tx := TxObservation{
		TxHash: firstMapString(source, "txhash", "tx_hash", "hash"),
		RawLog: firstMapString(source, "raw_log", "rawLog", "log"),
		Height: firstMapInt64(source, "height"),
		Events: parseChainEvents(source["events"]),
	}
	signed := raw["tx"]
	if signed == nil {
		signed = source["tx"]
	}
	if signed != nil {
		var err error
		tx.Tx, err = json.Marshal(signed)
		if err != nil {
			return TxObservation{}, err
		}
	}
	// Cosmos and TxObservation omit their default success code.
	if value, exists := source["code"]; exists {
		var code string
		switch typed := value.(type) {
		case string:
			code = strings.TrimSpace(typed)
		case json.Number:
			code = typed.String()
		default:
			return TxObservation{}, fmt.Errorf("transaction code must be a uint32")
		}
		parsed, err := strconv.ParseUint(code, 10, 32)
		if err != nil {
			return TxObservation{}, fmt.Errorf("invalid transaction code: %w", err)
		}
		tx.Code = uint32(parsed)
	}
	return normalizeTxObservation(tx), nil
}

func normalizeTxObservation(tx TxObservation) TxObservation {
	tx.TxHash = strings.TrimSpace(tx.TxHash)
	tx.RawLog = strings.TrimSpace(tx.RawLog)
	for i := range tx.Events {
		tx.Events[i].Type = strings.TrimSpace(tx.Events[i].Type)
		for j := range tx.Events[i].Attributes {
			tx.Events[i].Attributes[j].Key = strings.TrimSpace(tx.Events[i].Attributes[j].Key)
			tx.Events[i].Attributes[j].Value = strings.TrimSpace(tx.Events[i].Attributes[j].Value)
		}
	}
	return tx
}

func parseChainEvents(value any) []ChainEvent {
	values, ok := value.([]any)
	if !ok {
		return nil
	}
	events := make([]ChainEvent, 0, len(values))
	for _, item := range values {
		eventMap, ok := item.(map[string]any)
		if !ok {
			continue
		}
		event := ChainEvent{Type: firstMapString(eventMap, "type")}
		if attrs, ok := eventMap["attributes"].([]any); ok {
			event.Attributes = make([]ChainEventAttribute, 0, len(attrs))
			for _, attr := range attrs {
				attrMap, ok := attr.(map[string]any)
				if !ok {
					continue
				}
				event.Attributes = append(event.Attributes, ChainEventAttribute{
					Key:   firstMapString(attrMap, "key"),
					Value: firstMapString(attrMap, "value"),
				})
			}
		}
		events = append(events, event)
	}
	return events
}

func shieldedTransferEvents(tx TxObservation) ([]ChainEvent, error) {
	out := make([]ChainEvent, 0, len(tx.Events))
	var signed struct {
		Body struct {
			Messages []json.RawMessage `json:"messages"`
		} `json:"body"`
	}
	used := make(map[uint64]bool)
	for _, event := range tx.Events {
		if event.Type != privacytypes.EventTypeShieldedTransfer {
			continue
		}
		attrs := eventAttributes(event)
		legacy := attrs[privacytypes.AttributeKeyCommitment1] != "" || attrs[privacytypes.AttributeKeyNullifier1] != "" ||
			attrs[privacytypes.AttributeKeyNullifier2] != ""
		if legacy && attrs["execution_id"] == "" {
			out = append(out, event)
			continue
		}
		if tx.Code != 0 {
			continue
		}
		// V2 events locate the signed message that carries payment evidence.
		if signed.Body.Messages == nil {
			if err := json.Unmarshal(tx.Tx, &signed); err != nil {
				return nil, fmt.Errorf("V2 transfer evidence requires the queried transaction body: %w", err)
			}
		}
		index, err := strconv.ParseUint(attrs["message_index"], 10, 32)
		if err != nil || index >= uint64(len(signed.Body.Messages)) || used[index] {
			return nil, fmt.Errorf("invalid or repeated V2 transfer message_index %q", attrs["message_index"])
		}
		if msgIndex, ok := attrs["msg_index"]; ok && msgIndex != attrs["message_index"] {
			return nil, fmt.Errorf("inconsistent V2 transfer message index")
		}
		if _, err := hex.DecodeString(tx.TxHash); err != nil || len(tx.TxHash) != 2*sha256.Size || !strings.EqualFold(attrs["tx_hash"], tx.TxHash) || attrs["execution_id"] == "" {
			return nil, fmt.Errorf("V2 transfer event does not identify the queried transaction")
		}
		used[index] = true
		event.Attributes, err = v2TransferAttributes(signed.Body.Messages[index], attrs["execution_id"])
		if err != nil {
			return nil, fmt.Errorf("V2 transfer message %d: %w", index, err)
		}
		out = append(out, event)
	}
	return out, nil
}

func v2TransferAttributes(raw json.RawMessage, executionID string) ([]ChainEventAttribute, error) {
	var msg struct {
		Type       string                    `json:"@type"`
		Nullifiers [][]byte                  `json:"nullifiers"`
		Outputs    []*privacyv2.OutputEffect `json:"outputs"`
		Audit      struct {
			Envelope []byte `json:"envelope"`
		} `json:"audit"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		return nil, err
	}
	if msg.Type != "/clairveil.privacy.v2.MsgTransfer" {
		return nil, fmt.Errorf("expected V2 MsgTransfer, got %q", msg.Type)
	}
	if len(msg.Nullifiers) != 2 || len(msg.Nullifiers[0]) != 32 || len(msg.Nullifiers[1]) != 32 {
		return nil, fmt.Errorf("expected two 32-byte transfer nullifiers")
	}
	if len(msg.Outputs) != 2 || msg.Outputs[0] == nil || len(msg.Outputs[0].Commitment) != 32 || len(msg.Audit.Envelope) == 0 {
		return nil, fmt.Errorf("missing V2 payment evidence")
	}
	payment := msg.Outputs[0]
	digest := sha256.Sum256(msg.Audit.Envelope)
	return []ChainEventAttribute{
		{"execution_id", executionID},
		{privacytypes.AttributeKeyNullifier1, hex.EncodeToString(msg.Nullifiers[0])},
		{privacytypes.AttributeKeyNullifier2, hex.EncodeToString(msg.Nullifiers[1])},
		{privacytypes.AttributeKeyCommitment1, hex.EncodeToString(payment.Commitment)},
		{privacytypes.AttributeKeyAuditDisclosureDigest, hex.EncodeToString(digest[:])},
		{privacytypes.AttributeKeyUserDisclosureDigest, hex.EncodeToString(payment.UserDisclosureDigest)},
		{privacytypes.AttributeKeySelfViewDisclosureDigest, hex.EncodeToString(payment.SelfFullDisclosureDigest)},
	}, nil
}

func eventAttributes(event ChainEvent) map[string]string {
	attrs := make(map[string]string, len(event.Attributes))
	for _, attr := range event.Attributes {
		key := strings.TrimSpace(attr.Key)
		if key == "" {
			continue
		}
		attrs[key] = strings.TrimSpace(attr.Value)
	}
	return attrs
}

func nullifierStatusMap(statuses []NullifierStatus) (map[string]bool, error) {
	out := make(map[string]bool, len(statuses))
	for _, status := range statuses {
		nullifier := normalizeEvidenceHex(status.Nullifier)
		if nullifier == "" {
			continue
		}
		if previous, exists := out[nullifier]; exists && previous != status.Used {
			return nil, fmt.Errorf("conflicting duplicate nullifier status")
		}
		out[nullifier] = status.Used
	}
	return out, nil
}

func normalizeEvidenceHex(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	value = strings.TrimPrefix(value, "0x")
	return value
}

func normalizedTxIdentity(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func firstMapString(values map[string]any, keys ...string) string {
	for _, key := range keys {
		value, ok := values[key]
		if !ok {
			continue
		}
		switch typed := value.(type) {
		case string:
			if strings.TrimSpace(typed) != "" {
				return strings.TrimSpace(typed)
			}
		case json.Number:
			return typed.String()
		case float64:
			return strconv.FormatInt(int64(typed), 10)
		}
	}
	return ""
}

func firstMapInt64(values map[string]any, keys ...string) int64 {
	for _, key := range keys {
		value, ok := values[key]
		if !ok {
			continue
		}
		switch typed := value.(type) {
		case string:
			parsed, _ := strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
			if parsed != 0 {
				return parsed
			}
		case json.Number:
			parsed, _ := typed.Int64()
			if parsed != 0 {
				return parsed
			}
		case float64:
			return int64(typed)
		}
	}
	return 0
}
