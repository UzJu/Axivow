package postgres

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func harnessEvent(base runtime.Event, eventID, name, runID string, at time.Time, fields map[string]any) runtime.Event {
	rec := base
	rec.EventID = eventID
	rec.NativeEventName = name
	rec.SessionRunID = runID
	rec.ObservedAt = at
	if fields != nil {
		rec.NormalizedJSON, _ = json.Marshal(fields)
	}
	return rec
}

func newHarnessSession(t *testing.T, store *Store, orgID, endpointID, sessionID string) runtime.Event {
	t.Helper()
	return runtime.Event{
		InstallationID:  "inst-harness",
		EndpointID:      endpointID,
		AgentProduct:    harnessProduct,
		Surface:         "plugin",
		OSUserID:        "501",
		AgentInstanceID: "dsh-web",
		NativeSessionID: sessionID,
		SessionIDSource: "native",
	}
}

func TestHarnessLifecycleProjectionPersists(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000011"
	bootstrapOrg(ctx, t, store, orgID, "org-harness", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-harness", OS: "linux", Architecture: "amd64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := newHarnessSession(t, store, orgID, endpoint.ID, "sess-harness")
	t0 := time.Now().UTC().Add(-time.Hour)
	start := harnessEvent(base, "h1", runtime.HarnessAgentCreated, "run-a", t0, nil)
	end := harnessEvent(base, "h2", runtime.HarnessAgentDisposed, "run-a", t0.Add(5*time.Minute), nil)
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{start, end}); err != nil || n != 2 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}

	sessions, _, err := store.ListSessions(ctx, orgID, "", 10, runtime.SessionFilter{})
	if err != nil || len(sessions) != 1 {
		t.Fatalf("ListSessions sessions=%d err=%v", len(sessions), err)
	}
	sess := sessions[0]
	if sess.Status != runtime.SessionEnded {
		t.Fatalf("status = %s, want ended", sess.Status)
	}
	// ended_at 必须取源结束事实，而不是写库时间。
	// PostgreSQL timestamptz 只有微秒精度：按秒比较来源时间。
	if sess.EndedAt == nil || sess.EndedAt.Unix() != t0.Add(5*time.Minute).Unix() {
		t.Fatalf("ended_at = %v, want %v", sess.EndedAt, t0.Add(5*time.Minute))
	}
	runs, err := store.SessionRuns(ctx, orgID, sess.ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	if runs[0].RunID != "run-a" || runs[0].Status != "ended" || runs[0].Reason != "agent_disposed" {
		t.Fatalf("run = %+v", runs[0])
	}
}

func TestHarnessDuplicateEventDoesNotAdvanceState(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000012"
	bootstrapOrg(ctx, t, store, orgID, "org-harness-dup", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-dup", OS: "linux", Architecture: "amd64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := newHarnessSession(t, store, orgID, endpoint.ID, "sess-dup")
	t0 := time.Now().UTC().Add(-time.Hour)
	start := harnessEvent(base, "d1", runtime.HarnessAgentCreated, "run-a", t0, nil)
	end := harnessEvent(base, "d2", runtime.HarnessAgentDisposed, "run-a", t0.Add(time.Minute), nil)
	if _, err := store.IngestEvents(ctx, orgID, []runtime.Event{start, end}); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	// 重复事件带着不同的结束时间到达：不得改写已记录的结束或新增 run。
	replay := end
	replay.ObservedAt = t0.Add(30 * time.Minute)
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{replay}); err != nil || n != 0 {
		t.Fatalf("duplicate ingest n=%d err=%v", n, err)
	}
	sessions, _, err := store.ListSessions(ctx, orgID, "", 10, runtime.SessionFilter{})
	if err != nil || len(sessions) != 1 {
		t.Fatalf("ListSessions sessions=%d err=%v", len(sessions), err)
	}
	if sessions[0].EndedAt == nil || sessions[0].EndedAt.Unix() != t0.Add(time.Minute).Unix() {
		t.Fatalf("duplicate event moved ended_at: %v", sessions[0].EndedAt)
	}
	runs, err := store.SessionRuns(ctx, orgID, sessions[0].ID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
}

func TestHarnessResumeKeepsRunsIndependent(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000013"
	bootstrapOrg(ctx, t, store, orgID, "org-harness-resume", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-resume", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := newHarnessSession(t, store, orgID, endpoint.ID, "sess-resume")
	t0 := time.Now().UTC().Add(-time.Hour)
	// 先让 run A 正常结束，再从 run B 恢复：恢复后 ended_at 必须清回未知。
	first := []runtime.Event{
		harnessEvent(base, "r1", runtime.HarnessAgentCreated, "run-a", t0, nil),
		harnessEvent(base, "r2", runtime.HarnessAgentDisposed, "run-a", t0.Add(time.Minute), nil),
	}
	if _, err := store.IngestEvents(ctx, orgID, first); err != nil {
		t.Fatalf("IngestEvents(ended): %v", err)
	}
	ended, _, err := store.ListSessions(ctx, orgID, "", 10, runtime.SessionFilter{})
	if err != nil || len(ended) != 1 || ended[0].Status != runtime.SessionEnded {
		t.Fatalf("first run must end the session: %+v err=%v", ended, err)
	}
	resume := []runtime.Event{
		harnessEvent(base, "r3", runtime.HarnessAgentCreated, "run-b", t0.Add(2*time.Minute), nil),
	}
	if _, err := store.IngestEvents(ctx, orgID, resume); err != nil {
		t.Fatalf("IngestEvents(resume): %v", err)
	}
	sessions, _, err := store.ListSessions(ctx, orgID, "", 10, runtime.SessionFilter{})
	if err != nil || len(sessions) != 1 {
		t.Fatalf("ListSessions sessions=%d err=%v", len(sessions), err)
	}
	if sessions[0].Status != runtime.SessionResumed {
		t.Fatalf("status = %s, want resumed", sessions[0].Status)
	}
	if sessions[0].EndedAt != nil {
		t.Fatalf("a late old-run end must not end the session: %v", sessions[0].EndedAt)
	}
	// 筛选 active 时必须包含 resumed，否则前端“进行中”会漏掉恢复会话。
	activeOnly, _, err := store.ListSessions(ctx, orgID, "", 10, runtime.SessionFilter{Status: runtime.SessionActive})
	if err != nil || len(activeOnly) != 1 {
		t.Fatalf("active filter must include resumed sessions: %d / %v", len(activeOnly), err)
	}
	runs, err := store.SessionRuns(ctx, orgID, sessions[0].ID)
	if err != nil || len(runs) != 2 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	byID := map[string]runtime.SessionRun{}
	for _, run := range runs {
		byID[run.RunID] = run
	}
	if byID["run-a"].EndedAt == nil || byID["run-b"].EndedAt != nil {
		t.Fatalf("runs must be projected independently: %+v", runs)
	}
}

func TestHarnessSessionFromFirstMessageWithoutStart(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000014"
	bootstrapOrg(ctx, t, store, orgID, "org-harness-partial", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-partial", OS: "linux", Architecture: "amd64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := newHarnessSession(t, store, orgID, endpoint.ID, "sess-partial")
	t0 := time.Now().UTC().Add(-time.Minute)
	message := harnessEvent(base, "p1", "user/message", "run-a", t0, map[string]any{
		"start_observed": false, "prompt": "hello",
	})
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{message}); err != nil || n != 1 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	sessions, _, err := store.ListSessions(ctx, orgID, "", 10, runtime.SessionFilter{})
	if err != nil || len(sessions) != 1 {
		t.Fatalf("a first message must create the session: %d / %v", len(sessions), err)
	}
	if sessions[0].Status != runtime.SessionActive {
		t.Fatalf("status = %s, want active", sessions[0].Status)
	}
	runs, err := store.SessionRuns(ctx, orgID, sessions[0].ID)
	if err != nil || len(runs) != 1 || runs[0].Reason != "partial" {
		t.Fatalf("partial run must be visible: %+v err=%v", runs, err)
	}
}

func TestIngestConcurrentBatchesDoNotDeadlockOrCrossSessions(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000015"
	bootstrapOrg(ctx, t, store, orgID, "org-harness-concurrent", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-concurrent", OS: "linux", Architecture: "amd64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	t0 := time.Now().UTC().Add(-time.Hour)
	sessionA := newHarnessSession(t, store, orgID, endpoint.ID, "sess-a")
	sessionB := newHarnessSession(t, store, orgID, endpoint.ID, "sess-b")
	batchA := []runtime.Event{
		harnessEvent(sessionA, "ca1", runtime.HarnessAgentCreated, "run-a", t0, nil),
		harnessEvent(sessionA, "ca2", runtime.HarnessAgentDisposed, "run-a", t0.Add(time.Minute), nil),
	}
	batchB := []runtime.Event{
		harnessEvent(sessionB, "cb1", runtime.HarnessAgentCreated, "run-b", t0.Add(30*time.Second), nil),
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, batch := range [][]runtime.Event{batchA, batchB} {
		wg.Add(1)
		go func(events []runtime.Event) {
			defer wg.Done()
			_, err := store.IngestEvents(ctx, orgID, events)
			errs <- err
		}(batch)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent ingest: %v", err)
		}
	}
	sessions, _, err := store.ListSessions(ctx, orgID, "", 10, runtime.SessionFilter{})
	if err != nil || len(sessions) != 2 {
		t.Fatalf("sessions = %d err=%v", len(sessions), err)
	}
	status := map[string]runtime.SessionStatus{}
	for _, sess := range sessions {
		status[sess.NativeSessionID] = sess.Status
	}
	if status["sess-a"] != runtime.SessionEnded || status["sess-b"] != runtime.SessionActive {
		t.Fatalf("cross-session lifecycle: %+v", status)
	}
}
