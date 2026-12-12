package detection

import "github.com/UzJu/Axivow/backend/internal/runtime"

// advanceStateCursor moves the stable (observed_at, sequence, storage id)
// cursor to the newest analyzed event. SessionEventsAfterCursor returns events
// in this order, so the last one normally wins; full windows are scanned for
// the maximum.
func advanceStateCursor(state *SemanticState, events []runtime.StoredEvent) {
	for _, event := range events {
		if event.ObservedAt.After(state.LastJudgedObservedAt) ||
			(event.ObservedAt.Equal(state.LastJudgedObservedAt) && event.Sequence >= state.LastJudgedSequence) {
			state.LastJudgedObservedAt = event.ObservedAt
			state.LastJudgedSequence = event.Sequence
			state.LastJudgedEventID = event.StorageID
		}
	}
}
