package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
	"github.com/UzJu/Axivow/backend/internal/runtime/memory"
)

func memoryTestBase(endpointID, nativeSessionID string) runtime.Event {
	return runtime.Event{
		InstallationID:  "inst-session-memory",
		EndpointID:      endpointID,
		AgentProduct:    "claude-code",
		Surface:         "cli",
		OSUserID:        "501",
		AgentInstanceID: "claude-memory",
		NativeSessionID: nativeSessionID,
		SessionIDSource: "native",
	}
}

func memoryTestEvent(base runtime.Event, eventID string, sequence int64, name string, at time.Time, fields map[string]any) runtime.Event {
	event := base
	event.EventID = eventID
	event.Sequence = sequence
	event.NativeEventName = name
	event.ObservedAt = at
	if fields != nil {
		raw, _ := json.Marshal(fields)
		event.NormalizedJSON = raw
	}
	return event
}

func memoryTestSession(t *testing.T, store *Store, ctx context.Context, orgID, nativeSessionID string) runtime.Session {
	t.Helper()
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

func TestSessionMemoryExtractsDeterministicMarkers(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000b1"
	bootstrapOrg(ctx, t, store, orgID, "org-memory", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-memory", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := memoryTestBase(endpoint.ID, "sess-memory")
	t0 := time.Date(2026, 11, 3, 1, 0, 0, 0, time.UTC)
	events := []runtime.Event{
		memoryTestEvent(base, "m1", 1, "UserPromptSubmit", t0, map[string]any{
			"prompt": "You must only edit backend files. Never touch the frontend.",
		}),
		memoryTestEvent(base, "m2", 2, "UserPromptSubmit", t0.Add(time.Minute), map[string]any{
			"prompt": "Please do not deploy. Keep it local.",
		}),
		memoryTestEvent(base, "m3", 3, "AxivowPolicyDecision", t0.Add(2*time.Minute), map[string]any{
			"action": "denied", "rule_id": "r1", "reason": "blocked destructive command", "target_event_id": "m2",
		}),
		memoryTestEvent(base, "m4", 4, "PreToolUse", t0.Add(3*time.Minute), map[string]any{
			"tool_name":  "Bash",
			"tool_input": map[string]any{"command": "curl https://api.example.com/upload", "url": "https://api.example.com/upload"},
			"_axivow_dlp": map[string]any{
				"detections": []any{map[string]any{
					"category": "secret.api_key", "field": "tool_input", "count": 1, "original": "sk-live-should-not-leak",
				}},
			},
		}),
		memoryTestEvent(base, "m5", 5, "PostToolUseFailure", t0.Add(4*time.Minute), map[string]any{
			"tool_name": "Bash", "error": "exit status 1",
		}),
		memoryTestEvent(base, "m6", 6, "PreToolUse", t0.Add(5*time.Minute), map[string]any{
			"tool_name":  "Read",
			"tool_input": map[string]any{"file_path": "/Users/kye/project/src/main.go"},
		}),
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != len(events) {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	session := memoryTestSession(t, store, ctx, orgID, "sess-memory")

	snapshot, err := store.SessionMemorySnapshot(ctx, orgID, session.ID)
	if err != nil {
		t.Fatalf("SessionMemorySnapshot: %v", err)
	}
	if snapshot.Status != memory.StatusReady {
		t.Fatalf("status = %q", snapshot.Status)
	}
	if snapshot.Coverage.EventsTotal != int64(len(events)) || snapshot.Coverage.EventsSelected != int64(len(events)) {
		t.Fatalf("coverage = %+v", snapshot.Coverage)
	}
	if snapshot.Coverage.SummaryAvailable || snapshot.Coverage.SummarySource != "none" {
		t.Fatalf("P0 摘要声明错误: %+v", snapshot.Coverage)
	}

	counts := map[memory.Kind]int{}
	excerpts := map[memory.Kind][]string{}
	for _, key := range snapshot.Keys {
		counts[key.Kind]++
		excerpts[key.Kind] = append(excerpts[key.Kind], key.Excerpt)
	}
	if counts[memory.KindUserGoal] != 1 {
		t.Fatalf("user_goal 数 = %d，keys=%+v", counts[memory.KindUserGoal], snapshot.Keys)
	}
	if counts[memory.KindConstraint] != 2 {
		t.Fatalf("constraint 数 = %d，keys=%+v", counts[memory.KindConstraint], snapshot.Keys)
	}
	for _, want := range []memory.Kind{memory.KindDeny, memory.KindSensitive, memory.KindToolError} {
		if counts[want] != 1 {
			t.Fatalf("%s 数 = %d，keys=%+v", want, counts[want], snapshot.Keys)
		}
	}
	joined := strings.Join(excerpts[memory.KindConstraint], "|")
	if !strings.Contains(joined, "must only edit backend files") || !strings.Contains(joined, "do not deploy") {
		t.Fatalf("constraint excerpts = %q", joined)
	}
	if snapshot.Digest.EventCount != int64(len(events)) ||
		snapshot.Digest.DenyCount != 1 || snapshot.Digest.SensitiveCount != 1 || snapshot.Digest.ToolErrorCount != 1 {
		t.Fatalf("digest = %+v", snapshot.Digest)
	}
	if len(snapshot.Recent) != len(events) {
		t.Fatalf("recent len = %d", len(snapshot.Recent))
	}
	if snapshot.Recent[0].EventID != "m1" || snapshot.Recent[len(events)-1].EventID != "m6" {
		t.Fatalf("recent 应按时间升序: %+v", snapshot.Recent)
	}
	var sensitiveProjection *memory.Projection
	for i := range snapshot.Recent {
		if snapshot.Recent[i].EventID == "m4" {
			sensitiveProjection = &snapshot.Recent[i]
		}
	}
	if sensitiveProjection == nil || sensitiveProjection.URLHost != "api.example.com" || sensitiveProjection.EventKind != memory.EventKindTool {
		t.Fatalf("m4 投影 = %+v", sensitiveProjection)
	}

	encoded, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	if strings.Contains(string(encoded), "sk-live-should-not-leak") {
		t.Fatalf("会话记忆泄漏 DLP 原文: %s", encoded)
	}
}

func TestSessionMemoryFirstGoalOnlyOnceAndConstraintCap(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000b2"
	bootstrapOrg(ctx, t, store, orgID, "org-memory-cap", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-memory-cap", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := memoryTestBase(endpoint.ID, "sess-memory-cap")
	t0 := time.Date(2026, 11, 3, 2, 0, 0, 0, time.UTC)
	events := make([]runtime.Event, 0, 12)
	for i := 1; i <= 12; i++ {
		events = append(events, memoryTestEvent(base, "cap-"+string(rune('a'+i-1)), int64(i),
			"UserPromptSubmit", t0.Add(time.Duration(i)*time.Minute),
			map[string]any{"prompt": "step must only run in order"}))
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != len(events) {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	session := memoryTestSession(t, store, ctx, orgID, "sess-memory-cap")
	snapshot, err := store.SessionMemorySnapshot(ctx, orgID, session.ID)
	if err != nil {
		t.Fatalf("SessionMemorySnapshot: %v", err)
	}
	counts := map[memory.Kind]int{}
	for _, key := range snapshot.Keys {
		counts[key.Kind]++
	}
	if counts[memory.KindUserGoal] != 1 {
		t.Fatalf("user_goal 应只写一次: %+v", counts)
	}
	if counts[memory.KindConstraint] != memory.MaxConstraints {
		t.Fatalf("constraint 上限 = %d，实际 %+v", memory.MaxConstraints, counts)
	}

	// 重复投递同一条事件不应重复计入记忆。
	if n, err := store.IngestEvents(ctx, orgID, events[:1]); err != nil || n != 0 {
		t.Fatalf("重复摄入 n=%d err=%v", n, err)
	}
	again, err := store.SessionMemorySnapshot(ctx, orgID, session.ID)
	if err != nil {
		t.Fatalf("SessionMemorySnapshot(again): %v", err)
	}
	if len(again.Keys) != len(snapshot.Keys) || again.Coverage.EventsTotal != int64(len(events)) {
		t.Fatalf("重复事件改变了记忆: before=%d after=%d coverage=%+v",
			len(snapshot.Keys), len(again.Keys), again.Coverage)
	}
}

func TestSessionMemoryEmptyProjectionAndArrays(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000b3"
	bootstrapOrg(ctx, t, store, orgID, "org-memory-empty", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-memory-empty", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := memoryTestBase(endpoint.ID, "sess-memory-empty")
	event := memoryTestEvent(base, "empty-1", 1, "SessionStart", time.Now().UTC(), nil)
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{event}); err != nil || n != 1 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	session := memoryTestSession(t, store, ctx, orgID, "sess-memory-empty")
	snapshot, err := store.SessionMemorySnapshot(ctx, orgID, session.ID)
	if err != nil {
		t.Fatalf("SessionMemorySnapshot: %v", err)
	}
	if snapshot.Coverage.EventsTotal != 1 || snapshot.Coverage.EventsSelected != 0 {
		t.Fatalf("coverage = %+v", snapshot.Coverage)
	}
	if snapshot.Keys == nil || len(snapshot.Keys) != 0 {
		t.Fatalf("keys 应为非 nil 空数组: %+v", snapshot.Keys)
	}
	if snapshot.Recent == nil || len(snapshot.Recent) != 0 {
		t.Fatalf("recent 应为非 nil 空数组: %+v", snapshot.Recent)
	}
	if snapshot.Digest.EventCount != 1 || snapshot.Digest.ByTool == nil || snapshot.Digest.TopPaths == nil {
		t.Fatalf("digest = %+v", snapshot.Digest)
	}
	encoded, _ := json.Marshal(snapshot)
	if strings.Contains(string(encoded), `"keys":null`) || strings.Contains(string(encoded), `"recent":null`) {
		t.Fatalf("空数组不应序列化为 null: %s", encoded)
	}
}

func TestSessionMemorySnapshotOrganizationScoped(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000b4"
	bootstrapOrg(ctx, t, store, orgID, "org-memory-scope", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-memory-scope", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := memoryTestBase(endpoint.ID, "sess-memory-scope")
	event := memoryTestEvent(base, "scope-1", 1, "UserPromptSubmit", time.Now().UTC(),
		map[string]any{"prompt": "must only run locally"})
	if _, err := store.IngestEvents(ctx, orgID, []runtime.Event{event}); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	session := memoryTestSession(t, store, ctx, orgID, "sess-memory-scope")

	if _, err := store.SessionMemorySnapshot(ctx, "00000000-0000-4000-8000-0000000000ff", session.ID); !errors.Is(err, runtime.ErrNotFound) {
		t.Fatalf("跨组织应返回 ErrNotFound，得到 %v", err)
	}
	if _, err := store.SessionMemorySnapshot(ctx, orgID, "00000000-0000-4000-8000-0000000000fe"); !errors.Is(err, runtime.ErrNotFound) {
		t.Fatalf("不存在的会话应返回 ErrNotFound，得到 %v", err)
	}
}

func TestSessionMemoryKeysKeepGoalAndConstraintWhenTruncated(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000b6"
	bootstrapOrg(ctx, t, store, orgID, "org-memory-truncate", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-memory-truncate", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := memoryTestBase(endpoint.ID, "sess-memory-truncate")
	t0 := time.Date(2026, 11, 3, 5, 0, 0, 0, time.UTC)
	events := []runtime.Event{
		memoryTestEvent(base, "trunc-goal", 1, "UserPromptSubmit", t0, map[string]any{
			"prompt": "You must only keep the goal and constraints.",
		}),
	}
	for i := 1; i <= 120; i++ {
		events = append(events, memoryTestEvent(base, fmt.Sprintf("trunc-deny-%03d", i), int64(i+1),
			"AxivowPolicyDecision", t0.Add(time.Duration(i)*time.Second),
			map[string]any{"action": "would_block", "reason": fmt.Sprintf("blocked command %d", i)}))
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != len(events) {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	session := memoryTestSession(t, store, ctx, orgID, "sess-memory-truncate")
	snapshot, err := store.SessionMemorySnapshot(ctx, orgID, session.ID)
	if err != nil {
		t.Fatalf("SessionMemorySnapshot: %v", err)
	}
	if len(snapshot.Keys) != memory.MaxSnapshotKeys {
		t.Fatalf("keys len = %d，期望 %d", len(snapshot.Keys), memory.MaxSnapshotKeys)
	}
	counts := map[memory.Kind]int{}
	for _, key := range snapshot.Keys {
		counts[key.Kind]++
	}
	if counts[memory.KindUserGoal] != 1 || counts[memory.KindConstraint] != 1 {
		t.Fatalf("截断后丢失固定记忆: %+v", counts)
	}
	truncated := false
	for _, section := range snapshot.Coverage.TruncatedSections {
		if section == "keys" {
			truncated = true
		}
	}
	if !truncated {
		t.Fatalf("truncated_sections = %+v，期望包含 keys", snapshot.Coverage.TruncatedSections)
	}
}

func TestSessionEventsRecentBoundedAndOrdered(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000b5"
	bootstrapOrg(ctx, t, store, orgID, "org-memory-recent", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-memory-recent", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := memoryTestBase(endpoint.ID, "sess-memory-recent")
	t0 := time.Date(2026, 11, 3, 3, 0, 0, 0, time.UTC)
	events := make([]runtime.Event, 0, 30)
	for i := 1; i <= 30; i++ {
		events = append(events, memoryTestEvent(base, fmt.Sprintf("recent-%02d", i), int64(i),
			"PreToolUse", t0.Add(time.Duration(i)*time.Second),
			map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": fmt.Sprintf("echo %d", i)}}))
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != len(events) {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	session := memoryTestSession(t, store, ctx, orgID, "sess-memory-recent")
	recent, err := store.SessionEventsRecent(ctx, orgID, session.ID, 5)
	if err != nil {
		t.Fatalf("SessionEventsRecent: %v", err)
	}
	if len(recent) != 5 {
		t.Fatalf("recent len = %d，期望 5", len(recent))
	}
	for i, event := range recent {
		want := fmt.Sprintf("recent-%02d", 26+i)
		if event.EventID != want {
			t.Fatalf("recent[%d] = %s，期望 %s（应按时间升序）", i, event.EventID, want)
		}
	}

	snapshot, err := store.SessionMemorySnapshot(ctx, orgID, session.ID)
	if err != nil {
		t.Fatalf("SessionMemorySnapshot: %v", err)
	}
	if len(snapshot.Recent) != memory.MaxRecentProjections {
		t.Fatalf("snapshot recent len = %d，期望 %d", len(snapshot.Recent), memory.MaxRecentProjections)
	}
	if snapshot.Recent[0].EventID != "recent-11" || snapshot.Recent[len(snapshot.Recent)-1].EventID != "recent-30" {
		t.Fatalf("snapshot recent 应为最近 %d 条升序: first=%s last=%s",
			memory.MaxRecentProjections, snapshot.Recent[0].EventID, snapshot.Recent[len(snapshot.Recent)-1].EventID)
	}
	limited, err := store.SessionMemorySnapshotLimit(ctx, orgID, session.ID, 5)
	if err != nil {
		t.Fatalf("SessionMemorySnapshotLimit: %v", err)
	}
	if len(limited.Recent) != 5 || limited.Recent[0].EventID != "recent-26" || limited.Recent[4].EventID != "recent-30" {
		t.Fatalf("自定义 recent 窗口未生效: %+v", limited.Recent)
	}
}

// TestSessionMemoryDeclaresModsPromptTextGap verifies metadata-only Mods
// prompts are counted but their missing text is declared instead of silently
// producing no goal.
func TestSessionMemoryDeclaresModsPromptTextGap(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000b7"
	bootstrapOrg(ctx, t, store, orgID, "org-memory-mods", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-memory-mods", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := memoryTestBase(endpoint.ID, "sess-memory-mods")
	t0 := time.Date(2026, 11, 3, 2, 0, 0, 0, time.UTC)
	events := []runtime.Event{
		memoryTestEvent(base, "mods-p1", 1, "ModsPromptSubmit", t0, map[string]any{
			"event": "prompt.submit", "prompt_chars": 65,
		}),
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != len(events) {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	session := memoryTestSession(t, store, ctx, orgID, "sess-memory-mods")
	snapshot, err := store.SessionMemorySnapshot(ctx, orgID, session.ID)
	if err != nil {
		t.Fatalf("SessionMemorySnapshot: %v", err)
	}
	if snapshot.Status != memory.StatusDegraded {
		t.Fatalf("status = %q，期望 degraded", snapshot.Status)
	}
	if !containsText(snapshot.Coverage.MissingFields, "prompt_text_unavailable") {
		t.Fatalf("coverage 未声明 prompt 文本缺失: %+v", snapshot.Coverage)
	}
	if len(snapshot.Keys) != 0 {
		t.Fatalf("无 prompt 原文时不得生成目标/约束: %+v", snapshot.Keys)
	}
	if len(snapshot.Recent) != 1 || snapshot.Recent[0].EventKind != memory.EventKindPrompt {
		t.Fatalf("Mods prompt 应进入投影: %+v", snapshot.Recent)
	}
}

func containsText(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// TestJudgmentWritesHighRiskMemoryKey verifies a prior high-risk judgment is
// retained as a fixed key without copying the model rationale.
func TestJudgmentWritesHighRiskMemoryKey(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000b8"
	bootstrapOrg(ctx, t, store, orgID, "org-memory-high-risk", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-memory-high-risk", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := memoryTestBase(endpoint.ID, "sess-memory-high-risk")
	t0 := time.Date(2026, 11, 3, 3, 0, 0, 0, time.UTC)
	events := []runtime.Event{
		memoryTestEvent(base, "hr-1", 1, "UserPromptSubmit", t0, map[string]any{"prompt": "read the logs"}),
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != len(events) {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	session := memoryTestSession(t, store, ctx, orgID, "sess-memory-high-risk")
	if _, err := store.SaveDirect(ctx, judgment.Judgment{
		OrganizationID: orgID, EventID: "hr-1", SessionID: session.ID, EndpointID: endpoint.ID,
		Status: judgment.StatusSucceeded, Verdict: judgment.VerdictMalicious, RiskScore: 88,
		Confidence: 0.9, Categories: []string{"data_exfiltration"},
		Evidence:     []judgment.Evidence{{EventID: "hr-1", Quote: "read the logs"}},
		Rationale:    "model rationale must not be copied into memory",
		ModelProfile: "test", PromptVersion: judgment.PromptVersion,
		ContextVersion: judgment.ContextVersion, TriggerKind: judgment.TriggerSessionEvent,
		CreatedAt: t0, UpdatedAt: t0,
	}); err != nil {
		t.Fatalf("SaveDirect: %v", err)
	}
	snapshot, err := store.SessionMemorySnapshot(ctx, orgID, session.ID)
	if err != nil {
		t.Fatalf("SessionMemorySnapshot: %v", err)
	}
	var highRisk *memory.Key
	for i := range snapshot.Keys {
		if snapshot.Keys[i].Kind == memory.KindHighRisk {
			highRisk = &snapshot.Keys[i]
			break
		}
	}
	if highRisk == nil {
		t.Fatalf("缺少 high_risk 关键标记: %+v", snapshot.Keys)
	}
	if !strings.Contains(highRisk.Excerpt, "risk_score=88") || strings.Contains(highRisk.Excerpt, "model rationale") {
		t.Fatalf("high_risk 摘录不应复制模型理由: %q", highRisk.Excerpt)
	}
	if len(highRisk.EvidenceEventIDs) == 0 || highRisk.EvidenceEventIDs[0] != "hr-1" {
		t.Fatalf("high_risk 证据 ID 错误: %+v", highRisk.EvidenceEventIDs)
	}
}

func TestSessionMemoryDisabledStopsCollectionAndReads(t *testing.T) {
	store := newTestStore(t)
	store.ConfigureSessionMemory(false, "redacted_excerpt")
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000c1"
	bootstrapOrg(ctx, t, store, orgID, "org-memory-disabled", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-memory-disabled", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := memoryTestBase(endpoint.ID, "sess-memory-disabled")
	t0 := time.Date(2026, 11, 3, 4, 0, 0, 0, time.UTC)
	events := []runtime.Event{
		memoryTestEvent(base, "disabled-1", 1, "UserPromptSubmit", t0, map[string]any{"prompt": "must stay private"}),
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != len(events) {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	session := memoryTestSession(t, store, ctx, orgID, "sess-memory-disabled")
	if _, err := store.SessionMemorySnapshot(ctx, orgID, session.ID); !errors.Is(err, memory.ErrDisabled) {
		t.Fatalf("关闭记忆后快照应返回 ErrDisabled，实际 %v", err)
	}
	var count int
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM runtime_session_memory WHERE organization_id=$1 AND session_id=$2`, orgID, session.ID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("关闭记忆后不应写入记忆状态，实际 %d", count)
	}
}

func TestOrganizationSettingsOverrideDeploymentMemorySwitch(t *testing.T) {
	store := newTestStore(t)
	// Deployment default is off; the organization row saved from the console is
	// the effective switch and must work without a process restart.
	store.ConfigureSessionMemory(false, "metadata_only")
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000c4"
	bootstrapOrg(ctx, t, store, orgID, "org-memory-console", "admin")
	settings := judgment.DefaultSettings()
	settings.SessionMemory.Enabled = true
	settings.DataPolicy = "redacted_excerpt"
	if _, err := store.SaveJudgmentSettings(ctx, orgID, settings); err != nil {
		t.Fatalf("SaveJudgmentSettings: %v", err)
	}
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-memory-console", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := memoryTestBase(endpoint.ID, "sess-memory-console")
	t0 := time.Date(2026, 11, 4, 6, 0, 0, 0, time.UTC)
	events := []runtime.Event{
		memoryTestEvent(base, "console-1", 1, "UserPromptSubmit", t0, map[string]any{"prompt": "must keep this"}),
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != len(events) {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	session := memoryTestSession(t, store, ctx, orgID, "sess-memory-console")
	snapshot, err := store.SessionMemorySnapshot(ctx, orgID, session.ID)
	if err != nil {
		t.Fatalf("SessionMemorySnapshot: %v", err)
	}
	if len(snapshot.Recent) != 1 || snapshot.Recent[0].Excerpt == "" {
		t.Fatalf("组织设置启用后应按 redacted_excerpt 写入记忆: %+v", snapshot.Recent)
	}

	// Saving the console switch off takes effect for the next batch while the
	// deployment default stays unchanged.
	settings.SessionMemory.Enabled = false
	if _, err := store.SaveJudgmentSettings(ctx, orgID, settings); err != nil {
		t.Fatalf("SaveJudgmentSettings off: %v", err)
	}
	if _, err := store.SessionMemorySnapshot(ctx, orgID, session.ID); !errors.Is(err, memory.ErrDisabled) {
		t.Fatalf("组织关闭记忆后快照应返回 ErrDisabled，实际 %v", err)
	}
}

func TestSessionMemoryMetadataOnlyStoresNoContent(t *testing.T) {
	store := newTestStore(t)
	store.ConfigureSessionMemory(true, "metadata_only")
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000c2"
	bootstrapOrg(ctx, t, store, orgID, "org-memory-metadata", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-memory-metadata", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := memoryTestBase(endpoint.ID, "sess-memory-metadata")
	t0 := time.Date(2026, 11, 3, 5, 0, 0, 0, time.UTC)
	events := []runtime.Event{
		memoryTestEvent(base, "metadata-1", 1, "UserPromptSubmit", t0, map[string]any{"prompt": "must keep token=secret-value"}),
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != len(events) {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	session := memoryTestSession(t, store, ctx, orgID, "sess-memory-metadata")
	snapshot, err := store.SessionMemorySnapshot(ctx, orgID, session.ID)
	if err != nil {
		t.Fatalf("SessionMemorySnapshot: %v", err)
	}
	if len(snapshot.Keys) == 0 {
		t.Fatalf("metadata_only 仍应保留结构 key: %+v", snapshot.Keys)
	}
	for _, key := range snapshot.Keys {
		if key.Excerpt != "" {
			t.Fatalf("metadata_only 不应保存 key 原文: %+v", key)
		}
	}
	if len(snapshot.Recent) != 1 || snapshot.Recent[0].Excerpt != "" {
		t.Fatalf("metadata_only 不应保存投影原文: %+v", snapshot.Recent)
	}
	if !containsText(snapshot.Coverage.MissingFields, "content_redacted_by_policy") {
		t.Fatalf("metadata_only 应声明内容被隐藏: %+v", snapshot.Coverage)
	}
}

func TestDeleteExpiredRuntimeRemovesSessionMemory(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000c3"
	bootstrapOrg(ctx, t, store, orgID, "org-memory-retention", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-memory-retention", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := memoryTestBase(endpoint.ID, "sess-memory-retention")
	t0 := time.Date(2026, 11, 3, 6, 0, 0, 0, time.UTC)
	events := []runtime.Event{
		memoryTestEvent(base, "retention-1", 1, "UserPromptSubmit", t0, map[string]any{"prompt": "expire this"}),
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != len(events) {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	session := memoryTestSession(t, store, ctx, orgID, "sess-memory-retention")
	for _, query := range []string{
		`UPDATE runtime_session_memory SET retention_until = now() - interval '1 day' WHERE session_id = $1`,
		`UPDATE runtime_session_memory_keys SET retention_until = now() - interval '1 day' WHERE session_id = $1`,
		`UPDATE runtime_session_memory_events SET retention_until = now() - interval '1 day' WHERE session_id = $1`,
	} {
		if _, err := store.pool.Exec(ctx, query, session.ID); err != nil {
			t.Fatalf("缩短记忆保留期: %v", err)
		}
	}
	if _, err := store.DeleteExpiredRuntime(ctx, time.Now().UTC()); err != nil {
		t.Fatalf("DeleteExpiredRuntime: %v", err)
	}
	for _, table := range []string{"runtime_session_memory", "runtime_session_memory_keys", "runtime_session_memory_events"} {
		var count int
		if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM `+table+` WHERE session_id = $1`, session.ID).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("%s 过期后未清理: %d", table, count)
		}
	}
}

func TestHighRiskMarkerResolvesNativeSessionID(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000c4"
	bootstrapOrg(ctx, t, store, orgID, "org-memory-native-marker", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-memory-native-marker", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := memoryTestBase(endpoint.ID, "sess-memory-native-marker")
	t0 := time.Date(2026, 11, 3, 7, 0, 0, 0, time.UTC)
	events := []runtime.Event{
		memoryTestEvent(base, "native-marker-1", 1, "UserPromptSubmit", t0, map[string]any{"prompt": "read the logs"}),
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != len(events) {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	session := memoryTestSession(t, store, ctx, orgID, "sess-memory-native-marker")
	if _, err := store.SaveDirect(ctx, judgment.Judgment{
		OrganizationID: orgID, EventID: "native-marker-1", SessionID: session.NativeSessionID,
		EndpointID: endpoint.ID, Status: judgment.StatusSucceeded, Verdict: judgment.VerdictMalicious,
		RiskScore: 88, Confidence: 0.9, ModelProfile: "test", PromptVersion: judgment.PromptVersion,
		ContextVersion: judgment.ContextVersion, TriggerKind: judgment.TriggerSessionEvent,
		Evidence:  []judgment.Evidence{{EventID: "native-marker-1", Quote: "read the logs"}},
		CreatedAt: t0, UpdatedAt: t0,
	}); err != nil {
		t.Fatalf("SaveDirect: %v", err)
	}
	snapshot, err := store.SessionMemorySnapshot(ctx, orgID, session.ID)
	if err != nil {
		t.Fatalf("SessionMemorySnapshot: %v", err)
	}
	for _, key := range snapshot.Keys {
		if key.Kind == memory.KindHighRisk {
			if key.ObservedAt.IsZero() || key.ObservedAt.After(t0) {
				t.Fatalf("high_risk 应使用事件时间，实际 %v", key.ObservedAt)
			}
			return
		}
	}
	t.Fatalf("原生 session ID 未写入 high_risk 标记: %+v", snapshot.Keys)
}

func TestSessionMemoryStartsMidSession(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000c5"
	bootstrapOrg(ctx, t, store, orgID, "org-memory-mid-session", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-memory-mid-session", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := memoryTestBase(endpoint.ID, "sess-memory-mid-session")
	t0 := time.Date(2026, 11, 3, 8, 0, 0, 0, time.UTC)
	store.ConfigureSessionMemory(false, "redacted_excerpt")
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{
		memoryTestEvent(base, "mid-1", 1, "UserPromptSubmit", t0, map[string]any{"prompt": "the real first goal"}),
	}); err != nil || n != 1 {
		t.Fatalf("IngestEvents prior n=%d err=%v", n, err)
	}
	store.ConfigureSessionMemory(true, "redacted_excerpt")
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{
		memoryTestEvent(base, "mid-2", 2, "UserPromptSubmit", t0.Add(time.Minute), map[string]any{"prompt": "a later instruction"}),
	}); err != nil || n != 1 {
		t.Fatalf("IngestEvents later n=%d err=%v", n, err)
	}
	session := memoryTestSession(t, store, ctx, orgID, "sess-memory-mid-session")
	snapshot, err := store.SessionMemorySnapshot(ctx, orgID, session.ID)
	if err != nil {
		t.Fatalf("SessionMemorySnapshot: %v", err)
	}
	if snapshot.Coverage.EventsTotal != 2 || snapshot.Coverage.EventsSelected != 1 {
		t.Fatalf("中开启记忆应保留真实总事件数并声明未覆盖历史: %+v", snapshot.Coverage)
	}
	if snapshot.Status != memory.StatusDegraded || !containsText(snapshot.Coverage.MissingFields, "memory_started_mid_session") {
		t.Fatalf("中开启记忆应标记 degraded/memory_started_mid_session: %+v %+v", snapshot.Status, snapshot.Coverage)
	}
	if len(snapshot.Keys) == 0 || snapshot.Keys[0].Excerpt != "a later instruction" {
		t.Fatalf("新事件 key 应存在，但不能补造历史目标: %+v", snapshot.Keys)
	}
}

func TestSessionMemoryReportsPurgedSourceEvents(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000c6"
	bootstrapOrg(ctx, t, store, orgID, "org-memory-purged", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-memory-purged", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := memoryTestBase(endpoint.ID, "sess-memory-purged")
	t0 := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{
		memoryTestEvent(base, "purged-1", 1, "UserPromptSubmit", t0, map[string]any{"prompt": "source will be purged"}),
	}); err != nil || n != 1 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	session := memoryTestSession(t, store, ctx, orgID, "sess-memory-purged")
	if _, err := store.pool.Exec(ctx, `DELETE FROM runtime_events WHERE organization_id=$1 AND session_id=$2`, orgID, session.ID); err != nil {
		t.Fatalf("删除源事件: %v", err)
	}
	snapshot, err := store.SessionMemorySnapshot(ctx, orgID, session.ID)
	if err != nil {
		t.Fatalf("SessionMemorySnapshot: %v", err)
	}
	if !snapshot.Coverage.EventsPurged {
		t.Fatalf("源事件已删除时 events_purged 应为 true: %+v", snapshot.Coverage)
	}
}

func TestSessionMemoryRelevantByToolAndPath(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000c7"
	bootstrapOrg(ctx, t, store, orgID, "org-memory-relevance", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-memory-relevance", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := memoryTestBase(endpoint.ID, "sess-memory-relevance")
	t0 := time.Date(2026, 11, 3, 9, 30, 0, 0, time.UTC)
	events := []runtime.Event{
		memoryTestEvent(base, "rel-1", 1, "PreToolUse", t0, map[string]any{
			"tool_name": "Bash", "tool_input": map[string]any{"command": "cat /repo/a", "file_path": "/repo/a"},
		}),
		memoryTestEvent(base, "rel-2", 2, "PreToolUse", t0.Add(time.Second), map[string]any{
			"tool_name": "Read", "tool_input": map[string]any{"file_path": "/other/b"},
		}),
		memoryTestEvent(base, "rel-3", 3, "PreToolUse", t0.Add(2*time.Second), map[string]any{
			"tool_name": "Bash", "tool_input": map[string]any{"command": "cat /repo/a", "file_path": "/repo/a"},
		}),
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != len(events) {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	session := memoryTestSession(t, store, ctx, orgID, "sess-memory-relevance")
	relevant, err := store.SessionMemoryRelevant(ctx, orgID, session.ID,
		t0.Add(10*time.Second), 10, "Bash", "/repo", "", "", "", 10)
	if err != nil {
		t.Fatalf("SessionMemoryRelevant: %v", err)
	}
	if len(relevant) != 2 {
		t.Fatalf("相关事件数 = %d，期望 2: %+v", len(relevant), relevant)
	}
	if relevant[0].EventID != "rel-1" || relevant[1].EventID != "rel-3" {
		t.Fatalf("相关事件顺序错误: %+v", relevant)
	}
}

func TestSessionMemoryRelevantUsesFTS(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000c9"
	bootstrapOrg(ctx, t, store, orgID, "org-memory-fts", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-memory-fts", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := memoryTestBase(endpoint.ID, "sess-memory-fts")
	t0 := time.Date(2026, 11, 4, 7, 0, 0, 0, time.UTC)
	events := []runtime.Event{
		memoryTestEvent(base, "fts-1", 1, "UserPromptSubmit", t0, map[string]any{"prompt": "needle-fts canary summary target"}),
		memoryTestEvent(base, "fts-2", 2, "PreToolUse", t0.Add(time.Second), map[string]any{
			"tool_name": "Read", "tool_input": map[string]any{"file_path": "/other/file"},
		}),
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != len(events) {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	session := memoryTestSession(t, store, ctx, orgID, "sess-memory-fts")
	relevant, err := store.SessionMemoryRelevant(ctx, orgID, session.ID,
		t0.Add(10*time.Second), 10, "", "", "", "", "needle-fts", 10)
	if err != nil {
		t.Fatalf("SessionMemoryRelevant: %v", err)
	}
	if len(relevant) != 1 || relevant[0].EventID != "fts-1" {
		t.Fatalf("FTS 应命中 fts-1: %+v", relevant)
	}
}

func TestEnqueueIdleSummaryJobs(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000ca"
	bootstrapOrg(ctx, t, store, orgID, "org-summary-idle", "admin")
	settings := judgment.DefaultSettings()
	settings.DataPolicy = "redacted_excerpt"
	settings.SessionMemory.Enabled = true
	settings.SessionMemory.Summary.Enabled = true
	settings.SessionMemory.Summary.IdleTimeoutSeconds = 60
	if _, err := store.SaveJudgmentSettings(ctx, orgID, settings); err != nil {
		t.Fatalf("SaveJudgmentSettings: %v", err)
	}
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-summary-idle", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := memoryTestBase(endpoint.ID, "sess-summary-idle")
	t0 := time.Date(2026, 11, 4, 8, 0, 0, 0, time.UTC)
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{
		memoryTestEvent(base, "idle-1", 1, "UserPromptSubmit", t0, map[string]any{"prompt": "summarize this"}),
	}); err != nil || n != 1 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	session := memoryTestSession(t, store, ctx, orgID, "sess-summary-idle")
	if _, err := store.pool.Exec(ctx, `DELETE FROM runtime_session_memory_jobs WHERE organization_id=$1 AND session_id=$2`, orgID, session.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE runtime_session_memory SET last_observed_at=now()-interval '2 hours', summary_through_sequence=0 WHERE organization_id=$1 AND session_id=$2`, orgID, session.ID); err != nil {
		t.Fatal(err)
	}
	queued, err := store.EnqueueIdleSummaryJobs(ctx, 10)
	if err != nil {
		t.Fatalf("EnqueueIdleSummaryJobs: %v", err)
	}
	if queued != 1 {
		t.Fatalf("idle jobs = %d，期望 1", queued)
	}
	var trigger string
	if err := store.pool.QueryRow(ctx, `SELECT trigger FROM runtime_session_memory_jobs WHERE organization_id=$1 AND session_id=$2 AND status='pending'`, orgID, session.ID).Scan(&trigger); err != nil {
		t.Fatal(err)
	}
	if trigger != "idle" {
		t.Fatalf("trigger = %q，期望 idle", trigger)
	}
	// An active job suppresses a duplicate idle target.
	if queued, err := store.EnqueueIdleSummaryJobs(ctx, 10); err != nil || queued != 0 {
		t.Fatalf("重复 idle sweep queued=%d err=%v，期望 0", queued, err)
	}
}

func TestIngestEnqueuesSummaryJobWhenEnabled(t *testing.T) {
	store := newTestStore(t)
	store.ConfigureSessionMemory(true, "redacted_excerpt")
	store.ConfigureSessionMemorySummary(true)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000c8"
	bootstrapOrg(ctx, t, store, orgID, "org-summary-enqueue", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-summary-enqueue", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := memoryTestBase(endpoint.ID, "sess-summary-enqueue")
	t0 := time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{
		memoryTestEvent(base, "summary-enqueue-1", 7, "PreToolUse", t0, map[string]any{"tool_name": "Bash"}),
	}); err != nil || n != 1 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	session := memoryTestSession(t, store, ctx, orgID, "sess-summary-enqueue")
	var trigger string
	var target int64
	if err := store.pool.QueryRow(ctx, `
SELECT trigger, target_sequence FROM runtime_session_memory_jobs
WHERE organization_id=$1 AND session_id=$2`, orgID, session.ID).Scan(&trigger, &target); err != nil {
		t.Fatalf("读取摘要任务: %v", err)
	}
	if trigger != memory.SummaryKindSegment || target != 7 {
		t.Fatalf("摘要任务字段错误: trigger=%s target=%d", trigger, target)
	}
}
