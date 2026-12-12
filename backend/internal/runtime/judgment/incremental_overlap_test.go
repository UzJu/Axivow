package judgment

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

type overlapStore struct {
	// Embed the in-memory Store so the Runner accepts the value; storage methods
	// below shadow the two optional reader capabilities this test exercises.
	*fakeJudgmentStore
	state      detection.SemanticState
	events     []runtime.StoredEvent
	anchorOK   bool
	gotAt      time.Time
	gotSeq     int64
	gotAfterID string
}

func (s *overlapStore) SessionDetectionState(context.Context, string, string) (detection.SemanticState, error) {
	return s.state, nil
}

func (s *overlapStore) SessionEventsAfterCursor(_ context.Context, _, _ string, at time.Time, seq int64, afterID string, _ int) ([]runtime.StoredEvent, error) {
	s.gotAt, s.gotSeq, s.gotAfterID = at, seq, afterID
	var out []runtime.StoredEvent
	for _, event := range s.events {
		if event.ObservedAt.After(at) || (event.ObservedAt.Equal(at) && event.Sequence > seq) {
			out = append(out, event)
		}
	}
	return out, nil
}

func (s *overlapStore) SessionCursorAnchorExists(context.Context, string, string, time.Time, int64, string) (bool, error) {
	return s.anchorOK, nil
}

// A delayed event whose observed_at precedes the cursor must still enter an
// incremental pass. The read rewinds by a bounded overlap and dedupes by id.
func TestIncrementalContextAdmitsLateEvent(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	now := base.Add(time.Hour)
	late := base.Add(29*time.Minute + 30*time.Second) // earlier than the cursor
	sawCursor := base.Add(30 * time.Minute)
	events := []runtime.StoredEvent{
		{StorageID: "uuid-seen", EventID: "seen", Sequence: 10, ObservedAt: sawCursor},
		{StorageID: "uuid-late", EventID: "late", Sequence: 11, ObservedAt: late},
		// A duplicated delivery of the late event must collapse to one entry.
		{StorageID: "uuid-late", EventID: "late", Sequence: 11, ObservedAt: late},
	}
	store := &overlapStore{
		state: detection.SemanticState{
			SessionID: "session-1", Version: "runtime-state-1",
			LastJudgedObservedAt: sawCursor, LastJudgedSequence: 10, LastJudgedEventID: "uuid-seen",
			LastFullPassAt: now.Add(-time.Minute), EventsSinceFullPass: 0,
		},
		events:   events,
		anchorOK: true,
	}
	runner := &Runner{Store: store, Config: Config{}, Now: func() time.Time { return now }}
	job := Job{OrganizationID: "org-1", SessionID: "session-1", EventID: "late", TriggerKind: TriggerSessionEvent}
	prior, delta := runner.incrementalContext(context.Background(), job, detection.DefaultPlan())
	if prior == nil || !containsEventID(delta, "late") {
		t.Fatalf("late event did not enter the incremental delta: %+v", delta)
	}
	if len(delta) != 2 {
		t.Fatalf("delta should be deduped by id, got %d: %+v", len(delta), delta)
	}
	if !store.gotAt.Equal(sawCursor.Add(-incrementalOverlapWindow)) || store.gotSeq != -1 || store.gotAfterID != "" {
		t.Fatalf("unexpected read cursor: at=%v seq=%d id=%q", store.gotAt, store.gotSeq, store.gotAfterID)
	}
}
