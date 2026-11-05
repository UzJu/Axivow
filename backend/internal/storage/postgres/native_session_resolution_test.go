package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

// 本文件的用例是 DB 集成测试，需要 axivow_test 库。它与并行任务共享 schema，
// 本阶段仅编译、不运行；运行前必须确保没有其他任务同时使用测试库。

func nativeSessionEvent(endpointID, eventID string, seq int64, nativeSession, product, osUser, instance string, at time.Time) runtime.Event {
	normalized, _ := json.Marshal(map[string]any{"tool_name": "Read", "tool_input": map[string]any{"file_path": "/tmp/a.md"}})
	return runtime.Event{
		InstallationID:  "inst-native",
		EndpointID:      endpointID,
		EventID:         eventID,
		Sequence:        seq,
		AgentProduct:    product,
		Surface:         "cli",
		NativeEventName: "PreToolUse",
		NormalizedJSON:  normalized,
		ObservedAt:      at,
		NativeSessionID: nativeSession,
		OSUserID:        osUser,
		AgentInstanceID: instance,
		SessionIDSource: "native",
	}
}

func sessionIDByKey(t *testing.T, store *Store, orgID, endpointID, product, instance, nativeSession string) string {
	t.Helper()
	var id string
	err := store.pool.QueryRow(t.Context(), `
SELECT id::text FROM agent_sessions
WHERE organization_id = $1 AND endpoint_id = $2 AND agent_product = $3
  AND agent_instance_id = $4 AND native_session_id = $5`,
		orgID, endpointID, product, instance, nativeSession).Scan(&id)
	if err != nil {
		t.Fatalf("查询内部会话: %v", err)
	}
	return id
}

func saveNativeJudgment(t *testing.T, store *Store, ctx context.Context, orgID, endpointID, sessionID string, at time.Time) judgment.Judgment {
	t.Helper()
	item, err := store.SaveDirect(ctx, judgment.Judgment{
		OrganizationID: orgID, EventID: "native-ai-1", SessionID: sessionID,
		EndpointID: endpointID, Status: judgment.StatusSucceeded,
		Verdict: judgment.VerdictMalicious, RiskScore: 90, Confidence: 0.92,
		Categories: []string{"prompt_injection"}, Rationale: "模型判断会话存在注入",
		DetectionName: "注入窃取", ModelProfile: "test",
		TriggerKind: judgment.TriggerPolicyDecision, CreatedAt: at, UpdatedAt: at,
	})
	if err != nil {
		t.Fatalf("SaveDirect: %v", err)
	}
	return item
}

// TestResolveNativeSessionSelectsByEndpointAndProduct covers the ranking rule:
// endpoint and product scope the match before last_event_at is considered.
func TestResolveNativeSessionSelectsByEndpointAndProduct(t *testing.T) {
	store, ctx, orgID, endpointA := alertTestSetup(t)
	endpointB, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-native-b", OS: "darwin", Architecture: "arm64",
		Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC)
	if _, err := store.IngestEvents(ctx, orgID, []runtime.Event{
		nativeSessionEvent(endpointA.ID, "n-a-1", 1, "sess-native", "claude-code", "501", "inst-a", base),
		nativeSessionEvent(endpointB.ID, "n-b-1", 2, "sess-native", "claude-code", "501", "inst-a", base.Add(time.Minute)),
		nativeSessionEvent(endpointA.ID, "n-a-2", 3, "sess-native", "other-agent", "501", "inst-a", base.Add(2*time.Minute)),
	}); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	internalA := sessionIDByKey(t, store, orgID, endpointA.ID, "claude-code", "inst-a", "sess-native")
	internalB := sessionIDByKey(t, store, orgID, endpointB.ID, "claude-code", "inst-a", "sess-native")

	resolvedA, err := store.ResolveNativeSession(ctx, orgID, endpointA.ID, "", "", "claude-code", "sess-native")
	if err != nil || resolvedA != internalA {
		t.Fatalf("endpoint A 解析=%q err=%v，期望 %q", resolvedA, err, internalA)
	}
	resolvedB, err := store.ResolveNativeSession(ctx, orgID, endpointB.ID, "", "", "claude-code", "sess-native")
	if err != nil || resolvedB != internalB {
		t.Fatalf("endpoint B 解析=%q err=%v，期望 %q", resolvedB, err, internalB)
	}
	// Same endpoint, product must disambiguate before last_event_at.
	resolvedProduct, err := store.ResolveNativeSession(ctx, orgID, endpointA.ID, "", "", "claude-code", "sess-native")
	if err != nil || resolvedProduct != internalA {
		t.Fatalf("product 解析=%q err=%v，期望 %q", resolvedProduct, err, internalA)
	}
	// A malformed endpoint scope must not widen the search.
	if resolved, err := store.ResolveNativeSession(ctx, orgID, "not-a-uuid", "", "", "", "sess-native"); err != nil || resolved != "" {
		t.Fatalf("非法 endpoint 不得解析: resolved=%q err=%v", resolved, err)
	}
}

// TestResolveNativeSessionIsOrganizationScoped verifies cross-organization
// native sessions never resolve.
func TestResolveNativeSessionIsOrganizationScoped(t *testing.T) {
	store, ctx, orgA, endpointA := alertTestSetup(t)
	orgB := "00000000-0000-4000-8000-000000000002"
	bootstrapOrg(ctx, t, store, orgB, "org-native-b", "admin-b")
	endpointB, err := store.CreateEndpoint(ctx, orgB, inventory.Endpoint{
		Hostname: "host-native-org-b", OS: "darwin", Architecture: "arm64",
		Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	at := time.Date(2026, 11, 5, 1, 0, 0, 0, time.UTC)
	if _, err := store.IngestEvents(ctx, orgB, []runtime.Event{
		nativeSessionEvent(endpointB.ID, "cross-1", 1, "sess-cross", "claude-code", "501", "inst-b", at),
	}); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	internalB := sessionIDByKey(t, store, orgB, endpointB.ID, "claude-code", "inst-b", "sess-cross")

	if resolved, err := store.ResolveNativeSession(ctx, orgA, endpointA.ID, "", "", "", "sess-cross"); err != nil || resolved != "" {
		t.Fatalf("跨组织不得解析: resolved=%q err=%v", resolved, err)
	}
	if resolved, err := store.ResolveNativeSession(ctx, orgB, endpointB.ID, "", "", "", "sess-cross"); err != nil || resolved != internalB {
		t.Fatalf("本组织应解析: resolved=%q err=%v", resolved, err)
	}
}

// TestResolveNativeSessionAmbiguousKeepsEmpty covers the explicit ambiguity
// rule: equally-ranked rows return an error and an empty id, never a guess.
func TestResolveNativeSessionAmbiguousKeepsEmpty(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	at := time.Date(2026, 11, 5, 2, 0, 0, 0, time.UTC)
	if _, err := store.IngestEvents(ctx, orgID, []runtime.Event{
		nativeSessionEvent(endpoint.ID, "amb-1", 1, "sess-ambiguous", "claude-code", "501", "inst-hook", at),
		nativeSessionEvent(endpoint.ID, "amb-2", 2, "sess-ambiguous", "claude-code", "501", "inst-mods", at),
	}); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	// Force the same last_event_at so endpoint/product/os/instance rank ties.
	sameSeen := at.Add(5 * time.Minute)
	if _, err := store.pool.Exec(ctx, `
UPDATE agent_sessions SET last_event_at = $3
WHERE organization_id = $1 AND endpoint_id = $2 AND native_session_id = 'sess-ambiguous'`,
		orgID, endpoint.ID, sameSeen); err != nil {
		t.Fatalf("更新 last_event_at: %v", err)
	}
	resolved, err := store.ResolveNativeSession(ctx, orgID, endpoint.ID, "501", "", "claude-code", "sess-ambiguous")
	if !errors.Is(err, errNativeSessionAmbiguous) || resolved != "" {
		t.Fatalf("同等候选应返回歧义错误和空 ID: resolved=%q err=%v", resolved, err)
	}
	// A matching instance id makes the choice deterministic.
	want := sessionIDByKey(t, store, orgID, endpoint.ID, "claude-code", "inst-hook", "sess-ambiguous")
	resolved, err = store.ResolveNativeSession(ctx, orgID, endpoint.ID, "501", "inst-hook", "claude-code", "sess-ambiguous")
	if err != nil || resolved != want {
		t.Fatalf("instance 解析=%q err=%v，期望 %q", resolved, err, want)
	}
	// SaveDirect must not create an alert when the session is ambiguous.
	item := saveNativeJudgment(t, store, ctx, orgID, endpoint.ID, "sess-ambiguous", at.Add(10*time.Minute))
	if item.AlertID != "" {
		t.Fatalf("歧义会话不得生成告警: %+v", item)
	}
}

// TestSaveDirectResolvesNativeSessionAndReturnsAlertID is the end-to-end
// storage fallback: a native session id resolves to the internal id, gets an
// alert, and the conflict path keeps returning the same alert id.
func TestSaveDirectResolvesNativeSessionAndReturnsAlertID(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	at := time.Date(2026, 11, 5, 3, 0, 0, 0, time.UTC)
	if _, err := store.IngestEvents(ctx, orgID, []runtime.Event{
		nativeSessionEvent(endpoint.ID, "direct-1", 1, "sess-direct", "claude-code", "501", "inst-direct", at),
	}); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	internalID := sessionIDByKey(t, store, orgID, endpoint.ID, "claude-code", "inst-direct", "sess-direct")

	first := saveNativeJudgment(t, store, ctx, orgID, endpoint.ID, "sess-direct", at.Add(time.Minute))
	if first.ID == "" || first.AlertID == "" {
		t.Fatalf("原生会话应解析并生成告警: %+v", first)
	}
	if first.SessionID != internalID {
		t.Fatalf("SaveDirect 应写入内部会话 ID，得到 %q", first.SessionID)
	}
	got, err := store.Get(ctx, orgID, first.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.SessionID != internalID || got.AlertID != first.AlertID {
		t.Fatalf("持久化结果错误: session=%q alert=%q", got.SessionID, got.AlertID)
	}
	alert, err := store.GetAlert(ctx, orgID, first.AlertID)
	if err != nil {
		t.Fatalf("GetAlert: %v", err)
	}
	if alert.Scope.RuntimeSessionID != internalID || alert.Scope.SessionID != "sess-direct" {
		t.Fatalf("告警作用域错误: %+v", alert.Scope)
	}

	// Re-saving the same key must not create a second alert and must keep
	// returning the alert id.
	second := saveNativeJudgment(t, store, ctx, orgID, endpoint.ID, "sess-direct", at.Add(time.Minute))
	if second.ID != first.ID || second.AlertID != first.AlertID {
		t.Fatalf("重复保存应幂等返回同一告警: first=%+v second=%+v", first, second)
	}
}

// TestSaveDirectHealsPreFixJudgmentAlertID verifies an existing judgment row
// with a native session and no alert id is repaired on the next save.
func TestSaveDirectHealsPreFixJudgmentAlertID(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	at := time.Date(2026, 11, 5, 4, 0, 0, 0, time.UTC)
	if _, err := store.IngestEvents(ctx, orgID, []runtime.Event{
		nativeSessionEvent(endpoint.ID, "heal-1", 1, "sess-heal", "claude-code", "501", "inst-heal", at),
	}); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	internalID := sessionIDByKey(t, store, orgID, endpoint.ID, "claude-code", "inst-heal", "sess-heal")
	saved := saveNativeJudgment(t, store, ctx, orgID, endpoint.ID, internalID, at.Add(time.Minute))
	if saved.AlertID == "" {
		t.Fatalf("首次保存应生成告警: %+v", saved)
	}
	// Simulate a row written before the fix: native session id, no alert id.
	if _, err := store.pool.Exec(ctx, `
UPDATE runtime_judgments SET alert_id = NULL, session_id = $2 WHERE id = $1`,
		saved.ID, "sess-heal"); err != nil {
		t.Fatalf("模拟旧数据: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `DELETE FROM runtime_alerts WHERE id = $1`, saved.AlertID); err != nil {
		t.Fatalf("清理旧告警: %v", err)
	}
	healed := saveNativeJudgment(t, store, ctx, orgID, endpoint.ID, "sess-heal", at.Add(time.Minute))
	if healed.AlertID == "" {
		t.Fatalf("重复保存应补齐告警 ID: %+v", healed)
	}
	got, err := store.Get(ctx, orgID, saved.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.AlertID != healed.AlertID {
		t.Fatalf("研判 alert_id 未回写: got=%q want=%q", got.AlertID, healed.AlertID)
	}
}

// TestSaveDirectKeepsInternalSessionPath confirms an already-internal session
// id keeps the existing behavior.
func TestSaveDirectKeepsInternalSessionPath(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	at := time.Date(2026, 11, 5, 5, 0, 0, 0, time.UTC)
	if _, err := store.IngestEvents(ctx, orgID, []runtime.Event{
		nativeSessionEvent(endpoint.ID, "internal-1", 1, "sess-internal", "claude-code", "501", "inst-internal", at),
	}); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	internalID := sessionIDByKey(t, store, orgID, endpoint.ID, "claude-code", "inst-internal", "sess-internal")
	item := saveNativeJudgment(t, store, ctx, orgID, endpoint.ID, internalID, at.Add(time.Minute))
	if item.AlertID == "" || item.SessionID != internalID {
		t.Fatalf("内部 ID 路径被改变: %+v", item)
	}
	alert, err := store.GetAlert(ctx, orgID, item.AlertID)
	if err != nil {
		t.Fatalf("GetAlert: %v", err)
	}
	if alert.Scope.RuntimeSessionID != internalID {
		t.Fatalf("内部 ID 应原样写入告警: %+v", alert.Scope)
	}
}
