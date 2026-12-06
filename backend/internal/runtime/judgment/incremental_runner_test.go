package judgment

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

type incrementalStore struct {
	fakeSemanticStore
	state      detection.SemanticState
	delta      []runtime.StoredEvent
	since      int64
	savedState detection.SemanticState
	stateSaved bool
}

func (s *incrementalStore) SessionDetectionState(context.Context, string, string) (detection.SemanticState, error) {
	return s.state, nil
}

func (s *incrementalStore) SessionEventsAfterCursor(_ context.Context, _, _ string, _ time.Time, afterSequence int64, _ string, _ int) ([]runtime.StoredEvent, error) {
	s.since = afterSequence
	return s.delta, nil
}

func (s *incrementalStore) SaveSemanticState(_ context.Context, _, _ string, state detection.SemanticState) error {
	s.savedState = state
	s.stateSaved = true
	return nil
}

func newIncrementalRunner(store *incrementalStore) *Runner {
	store.session = runtime.Session{
		ID: "session-1", NativeSessionID: "native-1",
		AgentProduct: "claude-code", EndpointID: "endpoint-1",
	}
	runner := semanticRunner(store, validMaliciousOutput())
	plan := detection.DefaultPlan()
	plan.Mode = "primary"
	plan.RiskGating = false
	runner.Config.DetectionPlan = plan
	return runner
}

func TestSessionEventJobUsesIncrementalPass(t *testing.T) {
	delta := semanticEvents()
	delta[0].Sequence, delta[1].Sequence = 6, 7
	store := &incrementalStore{
		state: detection.SemanticState{
			SessionID: "session-1", Version: "state-1",
			LastJudgedSequence: 5,
			LastFullPassAt:     time.Date(2026, 11, 11, 23, 59, 0, 0, time.UTC),
		},
		delta: delta,
	}
	runner := newIncrementalRunner(store)
	job := Job{OrganizationID: "org-1", SessionID: "session-1", EventID: "e2", TriggerKind: TriggerSessionEvent}

	got, err := runner.evaluateDetection(context.Background(), job, testAlert(), detection.RolloutDecision{})
	if err != nil {
		t.Fatalf("evaluateDetection: %v", err)
	}
	if store.since != 5 {
		t.Fatalf("增量读取游标 = %d，期望 5", store.since)
	}
	if !store.stateSaved || store.savedState.LastJudgedSequence < 7 {
		t.Fatalf("游标未推进: %+v", store.savedState)
	}
	if !strings.Contains(string(got.ContextCoverage), `"pass_mode":"incremental"`) {
		t.Fatalf("coverage 未标记增量: %s", got.ContextCoverage)
	}
	if !strings.Contains(string(got.ContextCoverage), `"delta_events":2`) {
		t.Fatalf("coverage 未记录增量事件数: %s", got.ContextCoverage)
	}
}

func TestSessionEndJobUsesFullPass(t *testing.T) {
	store := &incrementalStore{
		state: detection.SemanticState{
			SessionID: "session-1", LastJudgedSequence: 5,
			LastFullPassAt: time.Date(2026, 11, 11, 23, 59, 0, 0, time.UTC),
		},
	}
	store.events = semanticEvents()
	runner := newIncrementalRunner(store)
	job := Job{OrganizationID: "org-1", SessionID: "session-1", EventID: "e2", TriggerKind: TriggerSessionEnd}

	got, err := runner.evaluateDetection(context.Background(), job, testAlert(), detection.RolloutDecision{})
	if err != nil {
		t.Fatalf("evaluateDetection: %v", err)
	}
	if store.since != 0 {
		t.Fatal("session_end 不应读取增量窗口")
	}
	if !strings.Contains(string(got.ContextCoverage), `"pass_mode":"full"`) {
		t.Fatalf("coverage 未标记全量: %s", got.ContextCoverage)
	}
}
