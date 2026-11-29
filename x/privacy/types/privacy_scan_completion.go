package types

import (
	"bytes"
	"fmt"
)

type privacyScanEventPosition struct {
	height   int64
	sequence uint64
}

func (p privacyScanEventPosition) before(q privacyScanEventPosition) bool {
	return p.height < q.height || (p.height == q.height && p.sequence < q.sequence)
}

// ValidatePrivacyScanEventCompletion rejects leaving an event with known
// remaining outputs. The last event may be partial only if pagination resumes
// there. Stateful callers pass the output count returned on the previous page.
func ValidatePrivacyScanEventCompletion(after *PrivacyScanCursorV1, priorCount uint32, page *QueryPrivacyScanResponse) (uint32, error) {
	counts := make(map[privacyScanEventPosition]uint32, len(page.Summaries))
	for _, summary := range page.Summaries {
		if summary == nil {
			return 0, fmt.Errorf("nil typed summary")
		}
		key := privacyScanEventPosition{summary.Height, summary.GlobalSequence}
		if _, duplicate := counts[key]; duplicate {
			return 0, fmt.Errorf("duplicate typed summary")
		}
		counts[key] = summary.OutputCount
	}
	var previous privacyScanEventPosition
	var lastIndex uint32
	if after != nil {
		previous = privacyScanEventPosition{after.Height, after.GlobalSequence}
		lastIndex = after.OutputIndex
		if priorCount > 0 {
			if count, known := counts[previous]; known && count != priorCount {
				return 0, fmt.Errorf("typed output count changed between pages")
			}
			counts[previous] = priorCount
		}
	}
	start := previous
	for _, output := range page.Outputs {
		if output == nil {
			return 0, fmt.Errorf("nil typed output")
		}
		event := privacyScanEventPosition{output.Height, output.GlobalSequence}
		if count := counts[previous]; event != previous && count > 0 && lastIndex < count-1 {
			return 0, fmt.Errorf("typed output advances past an incomplete output event")
		}
		if count, known := counts[event]; known && output.OutputIndex >= count {
			return 0, fmt.Errorf("typed output index exceeds event output count")
		}
		if event != previous {
			delete(counts, previous) // Already checked on leaving this event.
		}
		previous, lastIndex = event, output.OutputIndex
	}
	if next := page.NextCursor; next != nil {
		end := privacyScanEventPosition{next.Height, next.GlobalSequence}
		for event, count := range counts {
			if count > 0 && event != previous && start.before(event) && (!page.HasMore || !end.before(event)) {
				return 0, fmt.Errorf("typed cursor skips an output-bearing summary")
			}
		}
	}
	if count := counts[previous]; count > 0 && lastIndex < count-1 {
		next := page.NextCursor
		if !page.HasMore || next == nil || next.Height != previous.height || next.GlobalSequence != previous.sequence || next.OutputIndex != lastIndex {
			return 0, fmt.Errorf("typed page ends before completing an incomplete output event")
		}
		return count, nil
	}
	return 0, nil
}

// ValidatePrivacyScanOutputIdentity binds a typed output to its page summary.
func ValidatePrivacyScanOutputIdentity(s *PrivacyScanSummaryV2, o *PrivacyScanOutputV2) error {
	if s == nil || o == nil {
		return fmt.Errorf("typed output and its page summary are required")
	}
	if o.OutputIndex >= s.OutputCount || o.EventType != s.EventType || o.Height != s.Height || o.GlobalSequence != s.GlobalSequence {
		return fmt.Errorf("cursor/event identity mismatch")
	}
	if !bytes.Equal(o.TxHash, s.TxHash) || !bytes.Equal(o.EffectId, s.EffectId) {
		return fmt.Errorf("tx/effect identity mismatch")
	}
	if o.CircuitSetId != s.CircuitSetId || o.PayloadVersion != s.PayloadVersion || o.ScanSchemaVersion != s.ScanSchemaVersion {
		return fmt.Errorf("version identity mismatch")
	}
	if o.AuditKeyId != s.AuditKeyId || o.AuditKeyEpoch != s.AuditKeyEpoch || !bytes.Equal(o.AuditTargetPubkey, s.AuditTargetPubkey) {
		return fmt.Errorf("audit identity mismatch")
	}
	return nil
}
