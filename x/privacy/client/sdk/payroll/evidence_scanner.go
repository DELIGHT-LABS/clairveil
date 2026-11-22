package payroll

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	privacyreservation "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/reservation"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
)

type TxObservation struct {
	TxHash string       `json:"tx_hash,omitempty"`
	Height int64        `json:"height,omitempty"`
	Code   uint32       `json:"code,omitempty"`
	RawLog string       `json:"raw_log,omitempty"`
	Events []ChainEvent `json:"events,omitempty"`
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
	plan = normalizePayrollPlan(plan)
	tx = normalizeTxObservation(tx)
	spentByNullifier := nullifierStatusMap(nullifiers)
	transferEvents := shieldedTransferEvents(tx.Events)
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

	usedEvents := make(map[int]struct{}, len(transferEvents))
	eventsHaveNullifiers := transferEventsHaveNullifierEvidence(transferEvents)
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
		attrs, hasEvent := transferEventAttributesForItem(itemIndex, transferEvents, usedEvents, eventsHaveNullifiers, matchers)
		spent := make([]bool, len(reservations))
		hasExplicitStatus := false
		for i, match := range matchers {
			if used, known := observedNullifierStatus(match, spentByNullifier); known {
				hasExplicitStatus = true
				spent[i] = used
			} else {
				spent[i] = matchesTransferNullifier(match, attrs)
			}
		}
		if len(reservations) == 0 || (!hasEvent && !hasFailedTxEvidence && !hasExplicitStatus) {
			continue
		}
		operation, err := s.Store.GetOperation(ctx, item.OperationID)
		if err != nil {
			return nil, err
		}
		for i := range reservations {
			reservation := &reservations[i]
			if !hasEvent && hasFailedTxEvidence && !reservationOrOperationTxMatchesObservation(reservation, operation, tx) {
				continue
			}
			evidence := privacyreservation.OperationEvidence{
				TxHash:                   tx.TxHash,
				OutputCommitment:         attrs[privacytypes.AttributeKeyCommitment1],
				DisclosureDigest:         attrs[privacytypes.AttributeKeyAuditDisclosureDigest],
				UserDisclosureDigest:     attrs[privacytypes.AttributeKeyUserDisclosureDigest],
				AuditDisclosureDigest:    attrs[privacytypes.AttributeKeyAuditDisclosureDigest],
				SelfViewDisclosureDigest: attrs[privacytypes.AttributeKeySelfViewDisclosureDigest],
				RecipientHash:            item.ExpectedRecipientHash,
				AmountHash:               item.ExpectedAmountHash,
				Denom:                    item.Denom,
				BatchItemIndex:           itemIndex,
				BatchItemIndexKnown:      true,
				NullifierSpent:           spent[i],
				TxSucceeded:              report.TxSucceeded && hasEvent,
				TxFailed:                 hasFailedTxEvidence,
				TxKnown:                  report.TxKnown && (hasEvent || hasFailedTxEvidence),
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

func transferEventAttributesForItem(fallbackIndex int, events []ChainEvent, usedEvents map[int]struct{}, eventsHaveNullifiers bool, matchers []func(string) bool) (map[string]string, bool) {
	if eventsHaveNullifiers {
		for eventIndex, event := range events {
			if _, used := usedEvents[eventIndex]; used {
				continue
			}
			attrs := eventAttributes(event)
			if eventMatchesItemNullifiers(matchers, attrs) {
				usedEvents[eventIndex] = struct{}{}
				return attrs, true
			}
		}
		return nil, false
	}
	if fallbackIndex >= len(events) {
		return nil, false
	}
	usedEvents[fallbackIndex] = struct{}{}
	return eventAttributes(events[fallbackIndex]), true
}

func transferEventsHaveNullifierEvidence(events []ChainEvent) bool {
	for _, event := range events {
		attrs := eventAttributes(event)
		if normalizeEvidenceHex(attrs[privacytypes.AttributeKeyNullifier1]) != "" || normalizeEvidenceHex(attrs[privacytypes.AttributeKeyNullifier2]) != "" {
			return true
		}
	}
	return false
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

func reservationOrOperationTxMatchesObservation(reservation *privacyreservation.NoteReservation, operation *privacyreservation.PayrollOperation, tx TxObservation) bool {
	txHash := normalizedTxIdentity(tx.TxHash)
	if txHash == "" {
		return false
	}
	if reservation != nil && normalizedTxIdentity(reservation.TxHash) == txHash {
		return true
	}
	if operation != nil && normalizedTxIdentity(operation.TxHash) == txHash {
		return true
	}
	return false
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

func shieldedTransferEvents(events []ChainEvent) []ChainEvent {
	out := make([]ChainEvent, 0, len(events))
	for _, event := range events {
		if event.Type == privacytypes.EventTypeShieldedTransfer {
			out = append(out, event)
			continue
		}
		attrs := eventAttributes(event)
		if attrs[privacytypes.AttributeKeyCommitment1] != "" || attrs[privacytypes.AttributeKeyNullifier1] != "" {
			out = append(out, event)
		}
	}
	return out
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

func nullifierStatusMap(statuses []NullifierStatus) map[string]bool {
	out := make(map[string]bool, len(statuses))
	for _, status := range statuses {
		nullifier := normalizeEvidenceHex(status.Nullifier)
		if nullifier == "" {
			continue
		}
		out[nullifier] = status.Used
	}
	return out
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
