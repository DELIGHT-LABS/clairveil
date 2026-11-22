package types

import "fmt"

type privacyScanEventPosition struct {
	height   int64
	sequence uint64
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
		previous, lastIndex = event, output.OutputIndex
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
