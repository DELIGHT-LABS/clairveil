package payroll

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	privacyreservation "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/reservation"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
)

func TestEvidenceScannerBuildsTransferBatchEvidence(t *testing.T) {
	ctx := context.Background()
	store := privacyreservation.NewMemoryStore()
	service := Service{Reservation: privacyreservation.Service{Store: store}, Now: testNow}

	input := testPayrollInput()
	input.Items[0].Amount = big.NewInt(70)
	input.Items[0].ExpectedOutputCommitment = "recipient-commitment-a"
	userDigest := strings.Repeat("0", 63) + "1"
	auditDigest := strings.Repeat("0", 63) + "2"
	selfViewDigest := strings.Repeat("0", 63) + "3"
	input.Items[0].ExpectedDisclosureDigest = auditDigest
	input.Items[0].DisclosurePolicy.UserPrivacyPolicy = privacytypes.TransferPrivacyPolicyDiscloseAmount
	input.Items[0].DisclosurePolicy.UserDisclosureMode = privacytypes.UserDisclosureMode_USER_DISCLOSURE_MODE_PUBLIC
	input.Items[0].DisclosurePolicy.ExpectedUserDisclosureDigest = userDigest
	input.Items[0].DisclosurePolicy.ExpectedAuditDisclosureDigest = auditDigest
	input.Items[0].DisclosurePolicy.ExpectedSelfViewDisclosureDigest = selfViewDigest
	plan, err := service.CreatePlan(ctx, input, []TreasuryNote{
		testTreasuryNote("large", "uclair", 100, false, ""),
		testTreasuryNote("zero", "uclair", 0, false, ""),
	})
	require.NoError(t, err)
	confirmed, err := service.ConfirmPlan(ctx, *plan)
	require.NoError(t, err)

	tx := TxObservation{
		TxHash: "TXHASH",
		Height: 12,
		Code:   0,
		Events: []ChainEvent{{
			Type: privacytypes.EventTypeShieldedTransfer,
			Attributes: []ChainEventAttribute{
				{Key: privacytypes.AttributeKeyNullifier1, Value: "lookup-large"},
				{Key: privacytypes.AttributeKeyNullifier2, Value: "lookup-zero"},
				{Key: privacytypes.AttributeKeyCommitment1, Value: "recipient-commitment-a"},
				{Key: privacytypes.AttributeKeyCommitment2, Value: "change-commitment-a"},
				{Key: privacytypes.AttributeKeyUserDisclosureDigest, Value: userDigest},
				{Key: privacytypes.AttributeKeyAuditDisclosureDigest, Value: auditDigest},
				{Key: privacytypes.AttributeKeySelfViewDisclosureDigest, Value: selfViewDigest},
			},
		}},
	}

	report, err := (EvidenceScanner{Store: store}).ScanTransferBatch(ctx, *confirmed, tx, nil)
	require.NoError(t, err)
	require.True(t, report.TxKnown)
	require.True(t, report.TxSucceeded)
	require.False(t, report.TxFailed)
	require.Equal(t, 1, report.ObservedEvents)
	require.Equal(t, 2, report.ScannedReservations)
	require.Len(t, report.Evidence, 2)
	for _, item := range report.Evidence {
		require.Equal(t, confirmed.Items[0].OperationID, item.OperationID)
		require.Equal(t, "TXHASH", item.Evidence.TxHash)
		require.Equal(t, "recipient-commitment-a", item.Evidence.OutputCommitment)
		require.Equal(t, auditDigest, item.Evidence.DisclosureDigest)
		require.Equal(t, userDigest, item.Evidence.UserDisclosureDigest)
		require.Equal(t, auditDigest, item.Evidence.AuditDisclosureDigest)
		require.Equal(t, selfViewDigest, item.Evidence.SelfViewDisclosureDigest)
		require.True(t, item.Evidence.NullifierSpent)
		require.True(t, item.Evidence.BatchItemIndexKnown)
		require.Equal(t, 0, item.Evidence.BatchItemIndex)
	}
}

func TestEvidenceScannerSkipsItemsWithoutObservedEvents(t *testing.T) {
	ctx := context.Background()
	store := privacyreservation.NewMemoryStore()
	reservationService := privacyreservation.Service{Store: store, Now: testNow}
	for _, input := range []privacyreservation.ReserveInput{
		{
			Reservation: privacyreservation.NoteReservation{ReservationID: "reservation-1", OwnerKeyID: "owner-a", NullifierLookupKey: "lookup-large", OperationID: "op-1"},
			Operation:   &privacyreservation.PayrollOperation{OperationID: "op-1", ItemID: "item-1", Status: privacyreservation.OperationStatusPlanned},
		},
		{
			Reservation: privacyreservation.NoteReservation{ReservationID: "reservation-2", OwnerKeyID: "owner-a", NullifierLookupKey: "lookup-second", OperationID: "op-2"},
			Operation:   &privacyreservation.PayrollOperation{OperationID: "op-2", ItemID: "item-2", Status: privacyreservation.OperationStatusPlanned},
		},
	} {
		_, err := reservationService.Reserve(ctx, input)
		require.NoError(t, err)
	}

	plan := PayrollPlan{Items: []PayrollPlanItem{
		{
			ItemID:      "item-1",
			OperationID: "op-1",
			Denom:       "uclair",
			InputNotes: []TreasuryNote{{
				NoteID:               "large",
				ReservationID:        "reservation-1",
				NullifierLookupKey:   "lookup-large",
				NullifierLookupKeyID: "lookup-v1",
			}},
		},
		{
			ItemID:      "item-2",
			OperationID: "op-2",
			Denom:       "uclair",
			InputNotes: []TreasuryNote{{
				NoteID:               "second",
				ReservationID:        "reservation-2",
				NullifierLookupKey:   "lookup-second",
				NullifierLookupKeyID: "lookup-v1",
			}},
		},
	}}
	tx := TxObservation{
		TxHash: "TXHASH",
		Code:   0,
		Events: []ChainEvent{{
			Type: privacytypes.EventTypeShieldedTransfer,
			Attributes: []ChainEventAttribute{
				{Key: privacytypes.AttributeKeyNullifier1, Value: "lookup-large"},
				{Key: privacytypes.AttributeKeyCommitment1, Value: "commitment-a"},
			},
		}},
	}

	report, err := (EvidenceScanner{Store: store}).ScanTransferBatch(ctx, plan, tx, nil)
	require.NoError(t, err)
	require.Equal(t, 1, report.ObservedEvents)
	require.Equal(t, 1, report.ScannedReservations)
	require.Len(t, report.Evidence, 1)
	require.Contains(t, report.Warnings[0], "observed 1 shielded_transfer events for 2 payroll items")
	require.Equal(t, "reservation-1", report.Evidence[0].ReservationID)
	require.Equal(t, "op-1", report.Evidence[0].OperationID)
}

func TestEvidenceScannerMatchesLaterChunk(t *testing.T) {
	ctx := context.Background()
	store := privacyreservation.NewMemoryStore()
	reservationService := privacyreservation.Service{Store: store, Now: testNow}
	scanner := EvidenceScanner{Store: store}
	hashes := []string{"early_tx", "later_tx", "later_tx"}
	commitments := []string{"commitment-a", strings.Repeat("ab", 32), "commitment-c"}
	var plan PayrollPlan
	var legacyEvents []ChainEvent
	for i, commitment := range commitments {
		id := fmt.Sprint(i)
		note := TreasuryNote{NoteID: id, ReservationID: "reservation-" + id, NullifierLookupKey: "lookup-" + id}
		item := PayrollPlanItem{ItemID: id, OperationID: "op-" + id, Denom: "uclair", InputNotes: []TreasuryNote{note}}
		expected := commitment
		if i == 1 {
			expected = strings.ToUpper(expected)
		}
		_, err := reservationService.Reserve(ctx, privacyreservation.ReserveInput{
			Reservation: privacyreservation.NoteReservation{
				ReservationID: note.ReservationID, OperationID: item.OperationID, OwnerKeyID: "owner", NullifierLookupKey: note.NullifierLookupKey,
			},
			Operation: &privacyreservation.PayrollOperation{
				OperationID: item.OperationID, ItemID: item.ItemID, Status: privacyreservation.OperationStatusPlanned,
				BatchItemIndex: i, BatchItemIndexKnown: true, ExpectedOutputCommitment: expected,
			},
		})
		require.NoError(t, err)
		if i == 0 {
			markReservationSubmittedForScannerTest(t, ctx, reservationService, note.ReservationID, item.OperationID, hashes[i])
		} else {
			ref := markReservationProofReadyForScannerTest(t, ctx, reservationService, note.ReservationID)
			_, _, err := reservationService.MarkSubmittedBatch(ctx, []privacyreservation.SubmittedReservationRef{ref}, []string{item.OperationID},
				privacyreservation.SubmittedReservationUpdate{TxBytesHash: strings.ToUpper(hashes[i])})
			require.NoError(t, err)
		}
		plan.Items = append(plan.Items, item)
		legacyEvents = append(legacyEvents, ChainEvent{Type: privacytypes.EventTypeShieldedTransfer, Attributes: []ChainEventAttribute{
			{privacytypes.AttributeKeyCommitment1, commitment},
		}})
	}

	t.Run("nullifier evidence", func(t *testing.T) {
		statuses := []NullifierStatus{{Nullifier: "lookup-0", Used: true}, {Nullifier: "lookup-1", Used: true}}
		report, err := scanner.ScanTransferBatch(ctx, plan, TxObservation{TxHash: hashes[1]}, statuses)
		require.NoError(t, err)
		require.Empty(t, report.Evidence)

		event := legacyEvents[1]
		event.Attributes = append(event.Attributes, ChainEventAttribute{privacytypes.AttributeKeyNullifier1, "lookup-1"})
		report, err = scanner.ScanTransferBatch(ctx, plan, TxObservation{TxHash: hashes[1], Events: []ChainEvent{event}}, statuses)
		require.NoError(t, err)
		require.Len(t, report.Evidence, 1)
		require.Equal(t, "reservation-1", report.Evidence[0].ReservationID)
		require.Equal(t, "op-1", report.Evidence[0].OperationID)
		require.Equal(t, 1, report.Evidence[0].Evidence.BatchItemIndex)
		require.Equal(t, commitments[1], report.Evidence[0].Evidence.OutputCommitment)
	})

	for _, tc := range []struct {
		name    string
		plan    PayrollPlan
		hash    string
		events  []ChainEvent
		indices []int
	}{
		{"first legacy chunk", plan, hashes[0], legacyEvents[:1], []int{0}},
		{"later legacy chunk", plan, hashes[1], legacyEvents[1:], []int{1, 2}},
		{"later chunk plan slice", PayrollPlan{Items: plan.Items[1:]}, hashes[1], legacyEvents[1:], []int{1, 2}},
		{"incomplete receipt", plan, hashes[1], legacyEvents[1:2], nil},
		{"incomplete plan and receipt", PayrollPlan{Items: plan.Items[1:2]}, hashes[1], legacyEvents[1:2], nil},
		{"reordered receipt", plan, hashes[1], []ChainEvent{legacyEvents[2], legacyEvents[1]}, nil},
		{"unrelated hash", plan, "other_tx", legacyEvents[:1], nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report, err := scanner.ScanTransferBatch(ctx, tc.plan, TxObservation{TxHash: tc.hash, Events: tc.events}, nil)
			require.NoError(t, err)
			require.Len(t, report.Evidence, len(tc.indices))
			for i, index := range tc.indices {
				row := report.Evidence[i]
				require.Equal(t, plan.Items[index].InputNotes[0].ReservationID, row.ReservationID)
				require.Equal(t, commitments[index], row.Evidence.OutputCommitment)
				require.True(t, row.Evidence.BatchItemIndexKnown)
				require.Equal(t, index, row.Evidence.BatchItemIndex)
				require.True(t, row.Evidence.TxSucceeded)
			}
		})
	}
}

func TestEvidenceScannerRequiresAllItemNullifiersForEventMatch(t *testing.T) {
	ctx := context.Background()
	inputs := [][]byte{bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)}
	otherInput := bytes.Repeat([]byte{4}, 32)
	submittedHash, otherHash := strings.Repeat("ab", 32), strings.Repeat("cd", 32)
	payment := bytes.Repeat([]byte{3}, 32)
	envelope := []byte("audit envelope")
	digest := sha256.Sum256(envelope)
	item := PayrollPlanItem{ItemID: "item-1", OperationID: "op-1", Denom: "uclair", ExpectedRecipientHash: "recipient", ExpectedAmountHash: "amount"}
	for i, input := range inputs {
		id := fmt.Sprintf("reservation-%d", i)
		item.InputNotes = append(item.InputNotes, TreasuryNote{NoteID: id, ReservationID: id, NullifierLookupKey: hex.EncodeToString(input)})
	}
	firstNote := TreasuryNote{NoteID: "first", ReservationID: "reservation-first", NullifierLookupKey: "lookup-first"}
	first := PayrollPlanItem{ItemID: "first", OperationID: "op-first", Denom: "uclair", InputNotes: []TreasuryNote{firstNote}}
	plan := PayrollPlan{Items: []PayrollPlanItem{first, item}}
	sliced := PayrollPlan{Items: plan.Items[1:]}
	stale := NullifierStatus{Nullifier: item.InputNotes[0].NullifierLookupKey, Used: false}
	spent := NullifierStatus{Nullifier: stale.Nullifier, Used: true}
	otherSpent := NullifierStatus{Nullifier: item.InputNotes[1].NullifierLookupKey, Used: true}
	setup := func(t *testing.T) privacyreservation.Service {
		t.Helper()
		service := privacyreservation.Service{Store: privacyreservation.NewMemoryStore(), Now: testNow}
		_, err := service.Reserve(ctx, privacyreservation.ReserveInput{
			Reservation: privacyreservation.NoteReservation{
				ReservationID: firstNote.ReservationID, OwnerKeyID: "owner", NullifierLookupKey: firstNote.NullifierLookupKey, OperationID: first.OperationID,
			},
			Operation: &privacyreservation.PayrollOperation{OperationID: first.OperationID, ItemID: first.ItemID, Status: privacyreservation.OperationStatusPlanned},
		})
		require.NoError(t, err)
		for i, note := range item.InputNotes {
			reserve := privacyreservation.ReserveInput{
				Reservation: privacyreservation.NoteReservation{
					ReservationID: note.ReservationID, OwnerKeyID: "owner", NullifierLookupKey: note.NullifierLookupKey,
					NullifierLookupKeyIsRaw: true, OperationID: item.OperationID,
				},
			}
			if i == 0 {
				reserve.Operation = &privacyreservation.PayrollOperation{
					OperationID: item.OperationID, ItemID: item.ItemID, Status: privacyreservation.OperationStatusPlanned,
					ExpectedOutputCommitment: hex.EncodeToString(payment), ExpectedAuditDisclosureDigest: hex.EncodeToString(digest[:]),
					ExpectedRecipientHash: item.ExpectedRecipientHash, ExpectedAmountHash: item.ExpectedAmountHash, ExpectedDenom: item.Denom,
					BatchItemIndex: 1, BatchItemIndexKnown: true,
				}
			}
			_, err = service.Reserve(ctx, reserve)
			require.NoError(t, err)
		}
		markPayrollPlanSubmittedForScannerTest(t, ctx, service, item, submittedHash)
		return service
	}

	t.Run("legacy partial receipt", func(t *testing.T) {
		scanner := EvidenceScanner{Store: setup(t).Store}
		tx := TxObservation{TxHash: "TXHASH", Events: []ChainEvent{{Type: privacytypes.EventTypeShieldedTransfer, Attributes: []ChainEventAttribute{
			{privacytypes.AttributeKeyNullifier1, item.InputNotes[0].NullifierLookupKey},
			{privacytypes.AttributeKeyCommitment1, "commitment-a"},
		}}}}
		report, err := scanner.ScanTransferBatch(ctx, plan, tx, nil)
		require.NoError(t, err)
		require.Empty(t, report.Evidence)
		require.Zero(t, report.ScannedReservations)

		report, err = scanner.ScanTransferBatch(ctx, plan, tx, []NullifierStatus{stale, otherSpent})
		require.NoError(t, err)
		require.Empty(t, report.Evidence)

		report, err = scanner.ScanTransferBatch(ctx, plan, tx, []NullifierStatus{spent, otherSpent})
		require.NoError(t, err)
		require.Len(t, report.Evidence, 1)
		require.Equal(t, item.InputNotes[0].ReservationID, report.Evidence[0].ReservationID)
		require.True(t, report.Evidence[0].Evidence.NullifierSpent)
		require.False(t, report.Evidence[0].Evidence.TxSucceeded)
	})

	v2Receipt := func(t *testing.T, hash string, nullifiers [][]byte) TxObservation {
		t.Helper()
		msg := map[string]any{
			"@type":      "/clairveil.privacy.v2.MsgTransfer",
			"nullifiers": nullifiers,
			"outputs":    []any{map[string]any{"commitment": payment}, map[string]any{}},
			"audit":      map[string]any{"envelope": envelope},
		}
		body, err := json.Marshal(map[string]any{"body": map[string]any{"messages": []any{msg}}})
		require.NoError(t, err)
		return TxObservation{
			TxHash: hash, Tx: body,
			Events: []ChainEvent{{Type: privacytypes.EventTypeShieldedTransfer, Attributes: []ChainEventAttribute{
				{"message_index", "0"}, {"execution_id", strings.Repeat("ef", 32)}, {"tx_hash", hash},
			}}},
		}
	}

	t.Run("same V2 payment with whole and sliced plans", func(t *testing.T) {
		service := setup(t)
		scanner := EvidenceScanner{Store: service.Store}
		tx := v2Receipt(t, submittedHash, inputs)
		full, err := scanner.ScanTransferBatch(ctx, plan, tx, nil)
		require.NoError(t, err)
		require.Len(t, full.Evidence, 2)
		slice, err := scanner.ScanTransferBatch(ctx, sliced, tx, nil)
		require.NoError(t, err)
		require.Equal(t, full.Evidence, slice.Evidence)
		withStaleStatus, err := scanner.ScanTransferBatch(ctx, sliced, tx, []NullifierStatus{stale})
		require.NoError(t, err)
		require.Equal(t, full.Evidence, withStaleStatus.Evidence)

		failed := tx
		failed.Code = 7
		report, err := scanner.ScanTransferBatch(ctx, sliced, failed, nil)
		require.NoError(t, err)
		require.Empty(t, report.Evidence)
		report, err = scanner.ScanTransferBatch(ctx, sliced, failed, []NullifierStatus{stale})
		require.NoError(t, err)
		require.Len(t, report.Evidence, 1)
		require.Equal(t, privacyreservation.OperationEvidence{
			TxHash: submittedHash, TxKnown: true, TxFailed: true, NullifierStatusKnown: true,
			Denom: item.Denom, RecipientHash: item.ExpectedRecipientHash, AmountHash: item.ExpectedAmountHash,
			BatchItemIndex: 1, BatchItemIndexKnown: true,
		}, report.Evidence[0].Evidence)

		unrelated := v2Receipt(t, otherHash, [][]byte{otherInput, bytes.Repeat([]byte{5}, 32)})
		tx.Events = append(tx.Events, tx.Events[0])
		for _, candidate := range []PayrollPlan{plan, sliced} {
			report, err := scanner.ScanTransferBatch(ctx, candidate, unrelated, nil)
			require.NoError(t, err)
			require.Empty(t, report.Evidence)
			_, err = scanner.ScanTransferBatch(ctx, candidate, tx, nil)
			require.ErrorContains(t, err, "invalid or repeated V2 transfer message_index")
		}
		for _, row := range slice.Evidence {
			require.True(t, row.Evidence.BatchItemIndexKnown)
			require.Equal(t, 1, row.Evidence.BatchItemIndex)
			require.True(t, row.Evidence.TxSucceeded)
			require.True(t, row.Evidence.NullifierSpent)
			result, err := service.Reconcile(ctx, row.ReservationID, row.Evidence)
			require.NoError(t, err)
			require.False(t, result.RequiresReview)
			require.Equal(t, privacyreservation.StatusConfirmedSpent, result.ReservationStatus)
		}
		operation, err := service.Store.GetOperation(ctx, item.OperationID)
		require.NoError(t, err)
		require.Equal(t, privacyreservation.OperationStatusSucceeded, operation.Status)
	})

	t.Run("signed V2 partial receipt", func(t *testing.T) {
		reservationService := setup(t)
		scanner := EvidenceScanner{Store: reservationService.Store}
		tx := v2Receipt(t, otherHash, [][]byte{inputs[0], otherInput})
		expected := ScannedOperationEvidence{
			ReservationID: item.InputNotes[0].ReservationID, OperationID: item.OperationID, ItemID: item.ItemID,
			Evidence: privacyreservation.OperationEvidence{TxHash: otherHash, NullifierSpent: true, NullifierStatusKnown: true},
		}
		var row ScannedOperationEvidence
		for _, statuses := range [][]NullifierStatus{nil, {spent}, {stale}, {otherSpent, stale}} {
			report, err := scanner.ScanTransferBatch(ctx, plan, tx, statuses)
			require.NoError(t, err)
			require.Equal(t, []ScannedOperationEvidence{expected}, report.Evidence)
			row = report.Evidence[0]
		}
		result, err := reservationService.Reconcile(ctx, row.ReservationID, row.Evidence)
		require.NoError(t, err)
		require.True(t, result.RequiresReview)
		require.Equal(t, privacyreservation.StatusConfirmedSpent, result.ReservationStatus)
		require.Equal(t, privacyreservation.OperationStatusConflictSpent, result.OperationStatus)
		unspent, err := reservationService.Store.GetReservation(ctx, item.InputNotes[1].ReservationID)
		require.NoError(t, err)
		require.Equal(t, privacyreservation.StatusSubmitted, unspent.Status)
	})
}

func TestParseTxObservationJSONAcceptsCosmosTxResponse(t *testing.T) {
	payload := map[string]any{
		"tx_response": map[string]any{
			"txhash": "ABC",
			"height": "7",
			"code":   float64(0),
			"events": []any{
				map[string]any{
					"type": privacytypes.EventTypeShieldedTransfer,
					"attributes": []any{
						map[string]any{"key": privacytypes.AttributeKeyCommitment1, "value": "commitment-a"},
					},
				},
			},
		},
	}
	bz, err := json.Marshal(payload)
	require.NoError(t, err)

	tx, err := ParseTxObservationJSON(bz)
	require.NoError(t, err)
	require.Equal(t, "ABC", tx.TxHash)
	require.EqualValues(t, 7, tx.Height)
	require.Len(t, tx.Events, 1)
	require.Equal(t, privacytypes.EventTypeShieldedTransfer, tx.Events[0].Type)
	require.Equal(t, privacytypes.AttributeKeyCommitment1, tx.Events[0].Attributes[0].Key)
}

func TestCompactTransferEventUsesIndexedSignedMessage(t *testing.T) {
	hash := strings.Repeat("ab", 32)
	field := bytes.Repeat([]byte{1}, 32)
	event := ChainEvent{Type: privacytypes.EventTypeShieldedTransfer, Attributes: []ChainEventAttribute{
		{"message_index", "1"}, {"execution_id", strings.Repeat("cd", 32)}, {"tx_hash", hash},
	}}
	msg := map[string]any{"@type": "/clairveil.privacy.v2.MsgTransfer", "nullifiers": [][]byte{field, bytes.Repeat([]byte{4}, 32)},
		"outputs": []any{map[string]any{"commitment": field, "user_disclosure_digest": []byte{2}, "self_full_disclosure_digest": []byte{3}}, map[string]any{}},
		"audit":   map[string]any{"envelope": []byte("abc")}}
	response := map[string]any{"txhash": strings.ToUpper(hash), "events": []ChainEvent{event}}
	body := map[string]any{"body": map[string]any{"messages": []any{map[string]any{"@type": "other"}, msg}}}
	raw, err := json.Marshal(map[string]any{"tx_response": response, "tx": body})
	require.NoError(t, err)
	tx, err := ParseTxObservationJSON(raw)
	require.NoError(t, err)
	events, err := shieldedTransferEvents(tx)
	require.NoError(t, err)
	require.Len(t, events, 1)
	attrs := eventAttributes(events[0])
	require.Equal(t, strings.Repeat("01", 32), attrs[privacytypes.AttributeKeyCommitment1])
	require.Equal(t, strings.Repeat("01", 32), attrs[privacytypes.AttributeKeyNullifier1])
	require.Equal(t, strings.Repeat("04", 32), attrs[privacytypes.AttributeKeyNullifier2])
	require.Equal(t, "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad", attrs[privacytypes.AttributeKeyAuditDisclosureDigest])
	require.Equal(t, "02", attrs[privacytypes.AttributeKeyUserDisclosureDigest])
	require.Equal(t, "03", attrs[privacytypes.AttributeKeySelfViewDisclosureDigest])
	tx.Events[0].Attributes[0].Value = "0"
	_, err = shieldedTransferEvents(tx)
	require.ErrorContains(t, err, "expected V2 MsgTransfer")
	tx.Tx = nil
	_, err = shieldedTransferEvents(tx)
	require.ErrorContains(t, err, "queried transaction body")
}

func TestEvidenceScannerUsesExplicitNullifierStatuses(t *testing.T) {
	ctx := context.Background()
	store := privacyreservation.NewMemoryStore()
	service := Service{Reservation: privacyreservation.Service{Store: store}, Now: testNow}

	input := testPayrollInput()
	input.Items[0].Amount = big.NewInt(70)
	input.Items[0].ExpectedOutputCommitment = "recipient-commitment-a"
	plan, err := service.CreatePlan(ctx, input, []TreasuryNote{
		testTreasuryNote("large", "uclair", 100, false, ""),
		testTreasuryNote("zero", "uclair", 0, false, ""),
	})
	require.NoError(t, err)
	confirmed, err := service.ConfirmPlan(ctx, *plan)
	require.NoError(t, err)

	report, err := (EvidenceScanner{Store: store}).ScanTransferBatch(ctx, *confirmed, TxObservation{TxHash: "TXHASH", Code: 0}, []NullifierStatus{
		{Nullifier: "lookup-large", Used: true},
		{Nullifier: "lookup-zero", Used: false},
	})
	require.NoError(t, err)
	require.Len(t, report.Evidence, 2)
	require.True(t, report.Evidence[0].Evidence.NullifierSpent)
	require.False(t, report.Evidence[1].Evidence.NullifierSpent)
}

func TestEvidenceScannerEmitsFailedEvidenceWithoutEvents(t *testing.T) {
	ctx := context.Background()
	store := privacyreservation.NewMemoryStore()
	reservationService := privacyreservation.Service{Store: store, Now: testNow}
	service := Service{Reservation: reservationService, Now: testNow}

	input := testPayrollInput()
	input.Items[0].Amount = big.NewInt(70)
	plan, err := service.CreatePlan(ctx, input, []TreasuryNote{
		testTreasuryNote("large", "uclair", 100, false, ""),
		testTreasuryNote("zero", "uclair", 0, false, ""),
	})
	require.NoError(t, err)
	confirmed, err := service.ConfirmPlan(ctx, *plan)
	require.NoError(t, err)
	markPayrollPlanSubmittedForScannerTest(t, ctx, reservationService, confirmed.Items[0], "FAILED_TX")

	scanner := EvidenceScanner{Store: store}
	tx := TxObservation{TxHash: "FAILED_TX", Height: 42, Code: 7, RawLog: "out of gas"}
	_, err = scanner.ScanTransferBatch(ctx, *confirmed, tx, []NullifierStatus{{Nullifier: "lookup-large", Used: true}, {Nullifier: "LOOKUP-LARGE", Used: false}})
	require.ErrorContains(t, err, "conflicting duplicate nullifier status")
	report, err := scanner.ScanTransferBatch(ctx, *confirmed, tx, nil)
	require.NoError(t, err)
	require.True(t, report.TxFailed)
	require.Empty(t, report.Evidence)

	report, err = scanner.ScanTransferBatch(ctx, *confirmed, tx, []NullifierStatus{{Nullifier: "lookup-large", Used: false}})
	require.NoError(t, err)
	require.Len(t, report.Evidence, 1)
	require.Equal(t, confirmed.Items[0].InputNotes[0].ReservationID, report.Evidence[0].ReservationID)
	for _, item := range report.Evidence {
		require.True(t, item.Evidence.TxKnown)
		require.True(t, item.Evidence.TxFailed)
		require.False(t, item.Evidence.TxSucceeded)
		require.False(t, item.Evidence.NullifierSpent)
		result, err := reservationService.Reconcile(ctx, item.ReservationID, item.Evidence)
		require.NoError(t, err)
		require.Equal(t, privacyreservation.StatusFailed, result.ReservationStatus)
	}
	operation, err := store.GetOperation(ctx, confirmed.Items[0].OperationID)
	require.NoError(t, err)
	require.Equal(t, privacyreservation.OperationStatusSubmitted, operation.Status)
}

func TestEvidenceScannerLimitsFailedEvidenceWithoutEventsToMatchingTx(t *testing.T) {
	ctx := context.Background()
	store := privacyreservation.NewMemoryStore()
	reservationService := privacyreservation.Service{Store: store, Now: testNow}
	for _, input := range []privacyreservation.ReserveInput{
		{
			Reservation: privacyreservation.NoteReservation{ReservationID: "reservation-1", OwnerKeyID: "owner-a", NullifierLookupKey: "lookup-1", OperationID: "op-1"},
			Operation:   &privacyreservation.PayrollOperation{OperationID: "op-1", ItemID: "item-1", Status: privacyreservation.OperationStatusPlanned},
		},
		{
			Reservation: privacyreservation.NoteReservation{ReservationID: "reservation-2", OwnerKeyID: "owner-a", NullifierLookupKey: "lookup-2", OperationID: "op-2"},
			Operation:   &privacyreservation.PayrollOperation{OperationID: "op-2", ItemID: "item-2", Status: privacyreservation.OperationStatusPlanned},
		},
	} {
		_, err := reservationService.Reserve(ctx, input)
		require.NoError(t, err)
	}
	ref := markReservationProofReadyForScannerTest(t, ctx, reservationService, "reservation-1")
	_, _, err := reservationService.MarkBroadcastUnknownBatch(ctx, []privacyreservation.SubmittedReservationRef{ref}, []string{"op-1"},
		privacyreservation.BroadcastAttemptUpdate{TxBytesHash: "failed_tx"})
	require.NoError(t, err)
	markReservationSubmittedForScannerTest(t, ctx, reservationService, "reservation-2", "op-2", "OTHER_TX")
	plan := PayrollPlan{Items: []PayrollPlanItem{
		{
			ItemID:      "item-1",
			OperationID: "op-1",
			Denom:       "uclair",
			InputNotes:  []TreasuryNote{{NoteID: "note-1", ReservationID: "reservation-1", NullifierLookupKey: "lookup-1"}},
		},
		{
			ItemID:      "item-2",
			OperationID: "op-2",
			Denom:       "uclair",
			InputNotes:  []TreasuryNote{{NoteID: "note-2", ReservationID: "reservation-2", NullifierLookupKey: "lookup-2"}},
		},
	}}

	report, err := (EvidenceScanner{Store: store}).ScanTransferBatch(ctx, plan, TxObservation{
		TxHash: "FAILED_TX",
		Height: 42,
		Code:   7,
		RawLog: "out of gas",
	}, []NullifierStatus{
		{Nullifier: "lookup-1", Used: false},
		{Nullifier: "lookup-2", Used: false},
	})
	require.NoError(t, err)
	require.Len(t, report.Evidence, 1)
	require.Equal(t, "reservation-1", report.Evidence[0].ReservationID)
	require.True(t, report.Evidence[0].Evidence.TxFailed)
}

func markPayrollPlanSubmittedForScannerTest(t *testing.T, ctx context.Context, service privacyreservation.Service, item PayrollPlanItem, txHash string) {
	t.Helper()
	refs := make([]privacyreservation.SubmittedReservationRef, 0, len(item.InputNotes))
	for _, note := range item.InputNotes {
		ref := markReservationProofReadyForScannerTest(t, ctx, service, note.ReservationID)
		refs = append(refs, privacyreservation.SubmittedReservationRef{
			ReservationID: ref.ReservationID,
			LeaseToken:    ref.LeaseToken,
		})
	}
	_, _, err := service.MarkSubmittedBatch(ctx, refs, []string{item.OperationID}, privacyreservation.SubmittedReservationUpdate{TxHash: txHash})
	require.NoError(t, err)
}

func markReservationSubmittedForScannerTest(t *testing.T, ctx context.Context, service privacyreservation.Service, reservationID string, operationID string, txHash string) {
	t.Helper()
	ref := markReservationProofReadyForScannerTest(t, ctx, service, reservationID)
	_, _, err := service.MarkSubmittedBatch(ctx, []privacyreservation.SubmittedReservationRef{ref}, []string{operationID}, privacyreservation.SubmittedReservationUpdate{TxHash: txHash})
	require.NoError(t, err)
}

func markReservationProofReadyForScannerTest(t *testing.T, ctx context.Context, service privacyreservation.Service, reservationID string) privacyreservation.SubmittedReservationRef {
	t.Helper()
	lease, err := service.AcquireLeaseForStatus(ctx, reservationID, "scanner-test", privacyreservation.StatusReserved, time.Minute)
	require.NoError(t, err)
	_, err = service.TransitionWithLease(ctx, reservationID, lease.Token, privacyreservation.StatusReserved, privacyreservation.StatusProving)
	require.NoError(t, err)
	_, err = service.TransitionWithLease(ctx, reservationID, lease.Token, privacyreservation.StatusProving, privacyreservation.StatusProofReady)
	require.NoError(t, err)
	return privacyreservation.SubmittedReservationRef{ReservationID: reservationID, LeaseToken: lease.Token}
}

func TestParseTxObservationJSONChecksCodeFormat(t *testing.T) {
	for _, tc := range []struct {
		name string
		json string
		code uint32
	}{
		{"omitted", `{"tx_response":{"txhash":"ABC"}}`, 0},
		{"numeric zero", `{"tx_hash":"ABC","code":0}`, 0},
		{"string nonzero", `{"tx_response":{"txhash":"ABC","code":"17"}}`, 17},
		{"maximum", `{"tx_hash":"ABC","code":4294967295}`, 4294967295},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx, err := ParseTxObservationJSON([]byte(tc.json))
			require.NoError(t, err)
			require.Equal(t, tc.code, tx.Code)
		})
	}
	for _, code := range []string{`"invalid"`, `""`, "null", "true", "1.5", "1e-1000", "-1", "4294967296"} {
		for _, format := range []string{`{"tx_hash":"ABC","code":%s}`, `{"tx_response":{"txhash":"ABC","code":%s}}`} {
			_, err := ParseTxObservationJSON([]byte(fmt.Sprintf(format, code)))
			require.ErrorContains(t, err, "transaction code")
		}
	}
}

func TestEvidenceScannerUsesStoredNullifierKeyVersions(t *testing.T) {
	ctx := context.Background()
	store := privacyreservation.NewMemoryStore()
	service := Service{Reservation: privacyreservation.Service{Store: store}, Now: testNow}
	keys := privacyreservation.NullifierLookupKeys{IndexKeys: map[string][]byte{"v1": []byte("fixture-v1"), "v2": []byte("fixture-v2")}}
	notes := []TreasuryNote{
		testTreasuryNote("large", "uclair", 100, false, ""),
		testTreasuryNote("zero", "uclair", 0, false, ""),
	}
	for i, raw := range []string{"abcd", "dcba"} {
		version := fmt.Sprintf("v%d", i+1)
		lookup, err := privacyreservation.NullifierLookupKeyFromHex(keys.IndexKeys[version], raw)
		require.NoError(t, err)
		notes[i].NullifierLookupKey = lookup
		notes[i].NullifierLookupKeyID = version
	}
	plan, err := service.CreatePlan(ctx, testPayrollInput(), notes)
	require.NoError(t, err)
	confirmed, err := service.ConfirmPlan(ctx, *plan)
	require.NoError(t, err)
	tx := TxObservation{TxHash: "ABC", Events: []ChainEvent{{
		Type: privacytypes.EventTypeShieldedTransfer,
		Attributes: []ChainEventAttribute{
			{Key: privacytypes.AttributeKeyNullifier1, Value: "0xABCD"},
			{Key: privacytypes.AttributeKeyNullifier2, Value: "dcba"},
		},
	}}}
	_, err = (EvidenceScanner{Store: store}).ScanTransferBatch(ctx, *confirmed, tx, nil)
	require.ErrorContains(t, err, "nullifier lookup key version")

	// Only the stored reservation determines how raw evidence is indexed.
	confirmed.Items[0].InputNotes[0].NullifierLookupKeyID = "other"
	scanner := EvidenceScanner{Store: store, LookupKeys: keys}
	report, err := scanner.ScanTransferBatch(ctx, *confirmed, tx, nil)
	require.NoError(t, err)
	require.Len(t, report.Evidence, 2)
	require.True(t, report.Evidence[0].Evidence.NullifierSpent)
	require.True(t, report.Evidence[1].Evidence.NullifierSpent)

	report, err = scanner.ScanTransferBatch(ctx, *confirmed, TxObservation{}, []NullifierStatus{{Nullifier: "ABCD", Used: true}})
	require.NoError(t, err)
	require.Len(t, report.Evidence, 1)
	require.True(t, report.Evidence[0].Evidence.NullifierSpent)
}
