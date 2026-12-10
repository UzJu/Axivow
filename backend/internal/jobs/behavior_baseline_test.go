package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/behavior"
)

type fakeBehaviorStore struct {
	samples   []behavior.SessionSample
	baselines map[string]behavior.Baseline
	marked    map[string]bool
	failOrg   string
	upserted  int
	loadCalls int
	lastSince time.Time
}

func newFakeBehaviorStore(samples ...behavior.SessionSample) *fakeBehaviorStore {
	return &fakeBehaviorStore{
		samples:   samples,
		baselines: map[string]behavior.Baseline{},
		marked:    map[string]bool{},
	}
}

func (f *fakeBehaviorStore) LoadRecentBehaviorSessions(_ context.Context, since time.Time, _ int) ([]behavior.SessionSample, error) {
	f.loadCalls++
	f.lastSince = since
	out := make([]behavior.SessionSample, 0, len(f.samples))
	for _, sample := range f.samples {
		if f.marked[sample.SessionID] {
			continue
		}
		out = append(out, sample)
	}
	return out, nil
}

func (f *fakeBehaviorStore) GetBehaviorBaseline(_ context.Context, orgID, endpointID, agentProduct, role string) (behavior.Baseline, bool, error) {
	baseline, ok := f.baselines[behaviorKey(orgID, endpointID, agentProduct, role)]
	return baseline, ok, nil
}

func (f *fakeBehaviorStore) ApplyBehaviorBaseline(_ context.Context, orgID, endpointID, agentProduct, role string,
	mutate func(prior behavior.Baseline, found bool) (behavior.Baseline, error), sessionIDs []string) (behavior.Baseline, error) {
	if f.failOrg != "" && orgID == f.failOrg {
		return behavior.Baseline{}, errors.New("apply failed")
	}
	key := behaviorKey(orgID, endpointID, agentProduct, role)
	prior, found := f.baselines[key]
	next, err := mutate(prior, found)
	if err != nil {
		return behavior.Baseline{}, err
	}
	f.upserted++
	f.baselines[key] = next
	for _, id := range sessionIDs {
		f.marked[id] = true
	}
	return next, nil
}

func (f *fakeBehaviorStore) UpsertBehaviorBaseline(_ context.Context, baseline behavior.Baseline) error {
	if f.failOrg != "" && baseline.OrganizationID == f.failOrg {
		return errors.New("upsert failed")
	}
	f.upserted++
	f.baselines[behaviorKey(baseline.OrganizationID, baseline.EndpointID, baseline.AgentProduct, baseline.Role)] = baseline
	return nil
}

func (f *fakeBehaviorStore) MarkBehaviorSessionsProcessed(_ context.Context, _, _ string, sessionIDs []string) error {
	for _, id := range sessionIDs {
		f.marked[id] = true
	}
	return nil
}

func behaviorKey(orgID, endpointID, product, role string) string {
	return orgID + "|" + endpointID + "|" + product + "|" + role
}

func newTestBehaviorWorker(store BehaviorBaselineStore) *BehaviorBaselineWorker {
	return &BehaviorBaselineWorker{
		logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		store:     store,
		interval:  time.Minute,
		lookback:  time.Hour,
		batchSize: 10,
		now:       func() time.Time { return time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC) },
	}
}

func TestBehaviorBaselineWorkerGroupsAndMarksSessions(t *testing.T) {
	now := time.Date(2026, 12, 10, 11, 0, 0, 0, time.UTC)
	roleEvent := normalizedBehaviorEvent(t, "PreToolUse", map[string]any{"tool_name": "Bash", "agent_role": "Reviewer"})
	plainEvent := normalizedBehaviorEvent(t, "PreToolUse", map[string]any{"tool_name": "Read"})
	store := newFakeBehaviorStore(
		behavior.SessionSample{OrganizationID: "org", EndpointID: "ep", AgentProduct: "claude-code", SessionID: "s1", StartedAt: now, LastEventAt: now, Events: []behavior.Event{plainEvent}},
		behavior.SessionSample{OrganizationID: "org", EndpointID: "ep", AgentProduct: "claude-code", SessionID: "s2", StartedAt: now, LastEventAt: now.Add(time.Minute), Events: []behavior.Event{roleEvent}},
	)
	worker := newTestBehaviorWorker(store)
	processed, err := worker.ProcessBatch(context.Background())
	if err != nil {
		t.Fatalf("ProcessBatch: %v", err)
	}
	if processed != 2 || store.upserted != 2 {
		t.Fatalf("processed=%d upserts=%d want 2/2", processed, store.upserted)
	}
	if _, ok := store.baselines[behaviorKey("org", "ep", "claude-code", "")]; !ok {
		t.Fatalf("缺少未知角色基线: %+v", store.baselines)
	}
	if _, ok := store.baselines[behaviorKey("org", "ep", "claude-code", "reviewer")]; !ok {
		t.Fatalf("缺少角色基线: %+v", store.baselines)
	}
	if !store.marked["s1"] || !store.marked["s2"] {
		t.Fatalf("会话未标记: %+v", store.marked)
	}
}

func TestBehaviorBaselineWorkerContinuesAfterGroupFailure(t *testing.T) {
	now := time.Date(2026, 12, 10, 11, 0, 0, 0, time.UTC)
	event := normalizedBehaviorEvent(t, "PreToolUse", map[string]any{"tool_name": "Read"})
	store := newFakeBehaviorStore(
		behavior.SessionSample{OrganizationID: "org-fail", EndpointID: "ep", AgentProduct: "claude-code", SessionID: "s1", StartedAt: now, LastEventAt: now, Events: []behavior.Event{event}},
		behavior.SessionSample{OrganizationID: "org-ok", EndpointID: "ep", AgentProduct: "claude-code", SessionID: "s2", StartedAt: now, LastEventAt: now, Events: []behavior.Event{event}},
	)
	store.failOrg = "org-fail"
	worker := newTestBehaviorWorker(store)
	processed, err := worker.ProcessBatch(context.Background())
	if err != nil {
		t.Fatalf("单组失败不应终止整轮: %v", err)
	}
	if processed != 1 || !store.marked["s2"] {
		t.Fatalf("失败组之后的组仍应处理: processed=%d marked=%+v", processed, store.marked)
	}
	if store.marked["s1"] {
		t.Fatal("失败组不应标记为已处理")
	}
}

func normalizedBehaviorEvent(t *testing.T, name string, fields map[string]any) behavior.Event {
	t.Helper()
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatalf("编码事件: %v", err)
	}
	return behavior.Event{NativeEventName: name, Normalized: raw}
}
