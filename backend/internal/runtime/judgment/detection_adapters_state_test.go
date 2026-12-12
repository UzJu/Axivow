package judgment

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// stateForwardingStore implements detection.Store plus the optional
// detection.SemanticStateReader capability so the wrapper's forwarding can be
// exercised without PostgreSQL.
type stateForwardingStore struct {
	state      detection.SemanticState
	err        error
	gotOrgID   string
	gotSession string
}

func (s *stateForwardingStore) SessionFindings(context.Context, string, string) ([]detection.Finding, error) {
	return nil, nil
}

func (s *stateForwardingStore) UpsertFinding(_ context.Context, finding detection.Finding) (detection.Finding, error) {
	return finding, nil
}

func (s *stateForwardingStore) SaveSessionGraph(context.Context, string, string, []detection.Fact, detection.Graph) error {
	return nil
}

func (s *stateForwardingStore) SaveSemanticState(context.Context, string, string, detection.SemanticState) error {
	return nil
}

func (s *stateForwardingStore) SessionDetectionState(_ context.Context, orgID, sessionID string) (detection.SemanticState, error) {
	s.gotOrgID, s.gotSession = orgID, sessionID
	return s.state, s.err
}

// findingsOnlyStore implements detection.Store but deliberately omits
// SessionDetectionState.
type findingsOnlyStore struct{}

func (findingsOnlyStore) SessionFindings(context.Context, string, string) ([]detection.Finding, error) {
	return nil, nil
}

func (findingsOnlyStore) UpsertFinding(_ context.Context, finding detection.Finding) (detection.Finding, error) {
	return finding, nil
}

func (findingsOnlyStore) SaveSessionGraph(context.Context, string, string, []detection.Fact, detection.Graph) error {
	return nil
}

func (findingsOnlyStore) SaveSemanticState(context.Context, string, string, detection.SemanticState) error {
	return nil
}

// TestExperimentFindingStoreForwardsSemanticStateReader guards the invariant
// that a synchronous pass must never overwrite the async-owned incremental
// cursor. The engine type-asserts its store to detection.SemanticStateReader;
// if the experiment wrapper hides the underlying reader the assertion fails and
// the engine writes a state without LastJudged*/WindowsAnalyzed.
func TestExperimentFindingStoreForwardsSemanticStateReader(t *testing.T) {
	want := detection.SemanticState{
		SessionID:            "s-1",
		Version:              "state-1",
		LastJudgedSequence:   42,
		LastJudgedEventID:    "e-42",
		WindowsAnalyzed:      3,
		EventsSinceFullPass:  7,
		LastJudgedObservedAt: time.Unix(1700000000, 0).UTC(),
	}
	inner := &stateForwardingStore{state: want}
	wrapped := experimentFindingStore{Store: inner, experimentID: "exp-1", arm: "canary"}

	reader, ok := any(wrapped).(detection.SemanticStateReader)
	if !ok {
		t.Fatal("experimentFindingStore 必须转发 detection.SemanticStateReader，否则同步 pass 会覆盖异步游标")
	}
	got, err := reader.SessionDetectionState(context.Background(), "org-1", "s-1")
	if err != nil {
		t.Fatalf("转发读取语义状态失败: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("未原样转发底层状态: got %+v want %+v", got, want)
	}
	if inner.gotOrgID != "org-1" || inner.gotSession != "s-1" {
		t.Fatalf("未原样转发参数: org=%q session=%q", inner.gotOrgID, inner.gotSession)
	}
}

// TestExperimentFindingStoreWithoutReaderReturnsStateNotFound mirrors the
// behavior of using a store that does not support reading state: the engine
// takes the "new state" path instead of skipping its own state write.
func TestExperimentFindingStoreWithoutReaderReturnsStateNotFound(t *testing.T) {
	wrapped := experimentFindingStore{Store: findingsOnlyStore{}, experimentID: "exp-1", arm: "canary"}

	reader, ok := any(wrapped).(detection.SemanticStateReader)
	if !ok {
		t.Fatal("experimentFindingStore 必须始终实现 detection.SemanticStateReader")
	}
	_, err := reader.SessionDetectionState(context.Background(), "org-1", "s-1")
	if !errors.Is(err, detection.ErrStateNotFound) {
		t.Fatalf("底层不支持读取时应返回 ErrStateNotFound, got %v", err)
	}
}
