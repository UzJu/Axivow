package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/memory"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
)

func seedSessionMemory(t *testing.T, store *postgres.Store, orgID, nativeSessionID string) runtime.Session {
	t.Helper()
	ctx := context.Background()
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-" + nativeSessionID, OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	t0 := time.Date(2026, 11, 3, 4, 0, 0, 0, time.UTC)
	raw := func(fields map[string]any) []byte {
		encoded, err := json.Marshal(fields)
		if err != nil {
			t.Fatalf("marshal fields: %v", err)
		}
		return encoded
	}
	base := runtime.Event{
		InstallationID: "inst-http-memory", EndpointID: endpoint.ID, AgentProduct: "claude-code",
		Surface: "cli", OSUserID: "501", AgentInstanceID: "claude-http-memory",
		NativeSessionID: nativeSessionID, SessionIDSource: "native",
	}
	makeEvent := func(id string, sequence int64, name string, offset time.Duration, fields map[string]any) runtime.Event {
		event := base
		event.EventID = id
		event.Sequence = sequence
		event.NativeEventName = name
		event.ObservedAt = t0.Add(offset)
		event.NormalizedJSON = raw(fields)
		return event
	}
	events := []runtime.Event{
		makeEvent("http-m1", 1, "UserPromptSubmit", 0, map[string]any{"prompt": "You must only edit backend files."}),
		makeEvent("http-m2", 2, "PreToolUse", time.Minute, map[string]any{
			"tool_name": "Bash", "tool_input": map[string]any{"command": "go test ./backend/..."},
		}),
		makeEvent("http-m3", 3, "AxivowPolicyDecision", 2*time.Minute, map[string]any{
			"action": "would_block", "rule_id": "r1", "reason": "would block deploy",
		}),
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != len(events) {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	sessions, _, err := store.ListSessions(ctx, orgID, "", 100, runtime.SessionFilter{})
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	for _, session := range sessions {
		if session.NativeSessionID == nativeSessionID {
			return session
		}
	}
	t.Fatalf("未找到会话 %s", nativeSessionID)
	return runtime.Session{}
}

func sessionMemoryRequest(t *testing.T, srv *server, orgID, sessionID string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/runtime/sessions/"+sessionID+"/memory", nil)
	req.SetPathValue("sessionID", sessionID)
	req = req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
		ID: "admin-principal", OrganizationID: orgID, Role: identity.RolePlatformAdmin,
	}}))
	rec := httptest.NewRecorder()
	srv.handleGetSessionMemory(rec, req)
	return rec
}

func TestGetSessionMemoryReturnsBoundedSnapshot(t *testing.T) {
	_, store, _ := newTestServer(t)
	orgID := "00000000-0000-4000-8000-000000000001"
	session := seedSessionMemory(t, store, orgID, "sess-http-memory")

	srv := &server{runtime: store}
	rec := sessionMemoryRequest(t, srv, orgID, session.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var snapshot memory.Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snapshot); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if snapshot.SessionID != session.ID || snapshot.Status != memory.StatusReady {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if snapshot.Coverage.SummaryAvailable || snapshot.Coverage.SummarySource != "none" {
		t.Fatalf("P0 summary 声明错误: %+v", snapshot.Coverage)
	}
	if snapshot.Coverage.EventsTotal != 3 || snapshot.Coverage.EventsSelected != 3 {
		t.Fatalf("coverage = %+v", snapshot.Coverage)
	}
	if len(snapshot.Keys) != 3 { // user_goal + constraint + deny
		t.Fatalf("keys=%+v，期望 3 条固定标记", snapshot.Keys)
	}
	if snapshot.Keys == nil || snapshot.Recent == nil {
		t.Fatal("keys/recent 必须是数组")
	}
	if len(snapshot.Recent) != 3 || snapshot.Recent[0].EventID != "http-m1" {
		t.Fatalf("recent = %+v", snapshot.Recent)
	}
	if snapshot.Digest.EventCount != 3 {
		t.Fatalf("digest = %+v", snapshot.Digest)
	}
	if strings.Contains(rec.Body.String(), `"keys":null`) || strings.Contains(rec.Body.String(), `"recent":null`) {
		t.Fatalf("空值不应为 null: %s", rec.Body.String())
	}
}

func TestGetSessionMemoryEmptyArrays(t *testing.T) {
	_, store, _ := newTestServer(t)
	orgID := "00000000-0000-4000-8000-000000000001"
	ctx := context.Background()
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-http-memory-empty", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	event := runtime.Event{
		InstallationID: "inst-http-memory-empty", EndpointID: endpoint.ID, EventID: "empty-m1", Sequence: 1,
		AgentProduct: "claude-code", Surface: "cli", NativeEventName: "SessionStart",
		NativeSessionID: "sess-http-memory-empty", SessionIDSource: "native",
		OSUserID: "501", AgentInstanceID: "claude-http-memory-empty", ObservedAt: time.Now().UTC(),
	}
	if _, err := store.IngestEvents(ctx, orgID, []runtime.Event{event}); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	sessions, _, err := store.ListSessions(ctx, orgID, "", 100, runtime.SessionFilter{})
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	var sessionID string
	for _, session := range sessions {
		if session.NativeSessionID == "sess-http-memory-empty" {
			sessionID = session.ID
		}
	}
	if sessionID == "" {
		t.Fatal("未找到空会话")
	}

	srv := &server{runtime: store}
	rec := sessionMemoryRequest(t, srv, orgID, sessionID)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, `"keys":null`) || strings.Contains(body, `"recent":null`) {
		t.Fatalf("空 keys/recent 应返回 []: %s", body)
	}
	var snapshot memory.Snapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snapshot); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if len(snapshot.Keys) != 0 || len(snapshot.Recent) != 0 {
		t.Fatalf("keys/recent 应为空: %+v", snapshot)
	}
	if snapshot.Coverage.EventsTotal != 1 || snapshot.Coverage.EventsSelected != 0 {
		t.Fatalf("coverage = %+v", snapshot.Coverage)
	}
}

func TestGetSessionMemoryNotFoundAndCrossOrganization(t *testing.T) {
	_, store, _ := newTestServer(t)
	orgID := "00000000-0000-4000-8000-000000000001"
	session := seedSessionMemory(t, store, orgID, "sess-http-memory-scope")
	srv := &server{runtime: store}

	rec := sessionMemoryRequest(t, srv, orgID, "00000000-0000-4000-8000-0000000000ff")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("未知会话 status=%d body=%s，期望 404", rec.Code, rec.Body.String())
	}

	rec = sessionMemoryRequest(t, srv, "00000000-0000-4000-8000-000000000077", session.ID)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("跨组织会话 status=%d body=%s，期望 404", rec.Code, rec.Body.String())
	}
}

func TestGetSessionMemoryDisabledReturns503(t *testing.T) {
	_, store, _ := newTestServer(t)
	orgID := "00000000-0000-4000-8000-000000000001"
	session := seedSessionMemory(t, store, orgID, "sess-http-memory-disabled")
	store.ConfigureSessionMemory(false, "metadata_only")
	srv := &server{runtime: store}
	rec := sessionMemoryRequest(t, srv, orgID, session.ID)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("关闭记忆应返回 503，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "memory_unavailable") {
		t.Fatalf("错误码应为 memory_unavailable: %s", rec.Body.String())
	}
}
