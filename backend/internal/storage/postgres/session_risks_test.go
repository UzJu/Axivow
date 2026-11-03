package postgres

import (
	"context"
	"testing"
	"time"
)

func insertRiskTestEndpoint(t *testing.T, store *Store, orgID, hostname string) string {
	t.Helper()
	var id string
	if err := store.pool.QueryRow(context.Background(),
		`INSERT INTO endpoints (organization_id, hostname, os, architecture)
		 VALUES ($1, $2, 'darwin', 'arm64') RETURNING id`,
		orgID, hostname).Scan(&id); err != nil {
		t.Fatalf("插入 endpoint %s: %v", hostname, err)
	}
	return id
}

func insertRiskTestSession(t *testing.T, store *Store, orgID, endpointID, nativeID string, lastEventAt time.Time) string {
	t.Helper()
	var id string
	if err := store.pool.QueryRow(context.Background(), `
INSERT INTO agent_sessions
  (organization_id, endpoint_id, os_user_id, agent_instance_id, agent_product, native_session_id, last_event_at)
VALUES ($1, $2, '501', 'inst-1', 'claude-code', $3, $4)
RETURNING id`, orgID, endpointID, nativeID, lastEventAt).Scan(&id); err != nil {
		t.Fatalf("插入 session %s: %v", nativeID, err)
	}
	return id
}

func insertRiskTestJudgment(t *testing.T, store *Store, orgID, endpointID, eventID, sessionID, verdict string, risk int, controlPoint, ruleID string, createdAt time.Time) {
	t.Helper()
	if _, err := store.pool.Exec(context.Background(), `
INSERT INTO runtime_judgments
  (organization_id, event_id, session_id, endpoint_id, rule_id, control_point,
   status, verdict, risk_score, trigger_kind, created_at, updated_at)
VALUES ($1, $2, $3, NULLIF($4, '')::uuid, NULLIF($5, ''), NULLIF($6, ''),
        'succeeded', $7, $8, 'session_event', $9, $9)`,
		orgID, eventID, sessionID, endpointID, ruleID, controlPoint, verdict, risk, createdAt); err != nil {
		t.Fatalf("插入 judgment %s: %v", eventID, err)
	}
}

// TestListEndpointSessionRisks covers the Agent pull path: only sessions with a
// recent event and a malicious/suspicious judgment are returned, the highest
// risk row supplies the reported fields, and both continuous (internal UUID)
// and synchronous (native id) judgment keying are matched without crossing
// endpoints.
func TestListEndpointSessionRisks(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	endpointA := insertRiskTestEndpoint(t, store, orgID, "host-a")
	endpointB := insertRiskTestEndpoint(t, store, orgID, "host-b")
	now := time.Now().UTC()

	// Session A: continuous judgments keyed by the internal session UUID.
	sessionA := insertRiskTestSession(t, store, orgID, endpointA, "native-a", now.Add(-time.Hour))
	insertRiskTestJudgment(t, store, orgID, endpointA, "evt-a-1", sessionA,
		"malicious", 60, "pre_tool_call", "rt-shell", now.Add(-50*time.Minute))
	insertRiskTestJudgment(t, store, orgID, endpointA, "evt-a-2", sessionA,
		"malicious", 82, "pre_tool_call", "rt-exfil", now.Add(-40*time.Minute))
	insertRiskTestJudgment(t, store, orgID, endpointA, "evt-a-3", sessionA,
		"benign", 99, "pre_tool_call", "rt-benign", now.Add(-30*time.Minute))

	// Session B: synchronous judgment keyed by the native session id.
	insertRiskTestSession(t, store, orgID, endpointA, "native-b", now.Add(-2*time.Hour))
	insertRiskTestJudgment(t, store, orgID, endpointA, "evt-b-1", "native-b",
		"suspicious", 45, "user_prompt_submit", "rt-prompt", now.Add(-90*time.Minute))
	// Same native id on another endpoint must not leak into endpoint A.
	insertRiskTestJudgment(t, store, orgID, endpointB, "evt-b-leak", "native-b",
		"malicious", 97, "pre_tool_call", "rt-leak", now.Add(-10*time.Minute))

	// Session C: recent but no risky judgment.
	insertRiskTestSession(t, store, orgID, endpointA, "native-c", now.Add(-time.Hour))
	insertRiskTestJudgment(t, store, orgID, endpointA, "evt-c-1", "native-c",
		"benign", 80, "pre_tool_call", "rt-benign", now.Add(-20*time.Minute))

	// Session D: risky but no event in the last 24 hours.
	sessionD := insertRiskTestSession(t, store, orgID, endpointA, "native-d", now.Add(-48*time.Hour))
	insertRiskTestJudgment(t, store, orgID, endpointA, "evt-d-1", sessionD,
		"malicious", 90, "pre_tool_call", "rt-old", now.Add(-47*time.Hour))

	// Session E: recent and risky, but on another endpoint.
	sessionE := insertRiskTestSession(t, store, orgID, endpointB, "native-e", now.Add(-time.Hour))
	insertRiskTestJudgment(t, store, orgID, endpointB, "evt-e-1", sessionE,
		"malicious", 88, "pre_tool_call", "rt-other", now.Add(-30*time.Minute))

	risks, err := store.ListEndpointSessionRisks(ctx, orgID, endpointA, now.Add(-24*time.Hour), 200)
	if err != nil {
		t.Fatalf("ListEndpointSessionRisks: %v", err)
	}
	if len(risks) != 2 {
		t.Fatalf("返回会话数 = %d，期望 2: %+v", len(risks), risks)
	}
	// Ordered by the highest-risk judgment time desc: B (-90m) after A (-40m).
	byNative := map[string]EndpointSessionRisk{}
	for _, item := range risks {
		byNative[item.NativeSessionID] = item
	}
	riskA, ok := byNative["native-a"]
	if !ok {
		t.Fatalf("缺少 native-a: %+v", risks)
	}
	if riskA.RiskScore != 82 || riskA.Verdict != "malicious" ||
		riskA.ControlPoint != "pre_tool_call" || riskA.RuleID != "rt-exfil" {
		t.Fatalf("native-a 应取最高风险行，实际 %+v", riskA)
	}
	if want := now.Add(-40 * time.Minute); riskA.UpdatedAt.Sub(want).Abs() > time.Minute {
		t.Fatalf("native-a updated_at = %v，期望约 %v", riskA.UpdatedAt, want)
	}
	riskB, ok := byNative["native-b"]
	if !ok {
		t.Fatalf("缺少 native-b: %+v", risks)
	}
	if riskB.RiskScore != 45 || riskB.Verdict != "suspicious" || riskB.RuleID != "rt-prompt" {
		t.Fatalf("native-b 结果错误: %+v", riskB)
	}
	if risks[0].NativeSessionID != "native-a" {
		t.Fatalf("结果应按研判处时间倒序，实际首项 %s", risks[0].NativeSessionID)
	}

	// A non-positive limit still bounds the result.
	limited, err := store.ListEndpointSessionRisks(ctx, orgID, endpointA, now.Add(-24*time.Hour), 0)
	if err != nil {
		t.Fatalf("ListEndpointSessionRisks(limit=0): %v", err)
	}
	if len(limited) != 2 {
		t.Fatalf("limit=0 时返回 %d 条，期望默认上限内的 2 条", len(limited))
	}

	// Endpoint B only sees its own sessions.
	risksB, err := store.ListEndpointSessionRisks(ctx, orgID, endpointB, now.Add(-24*time.Hour), 200)
	if err != nil {
		t.Fatalf("ListEndpointSessionRisks(endpoint B): %v", err)
	}
	if len(risksB) != 1 || risksB[0].NativeSessionID != "native-e" {
		t.Fatalf("endpoint B 结果 = %+v，期望只有 native-e", risksB)
	}

	// Empty endpoint returns an empty, non-nil slice.
	empty, err := store.ListEndpointSessionRisks(ctx, "00000000-0000-4000-8000-0000000000ff", endpointA, now.Add(-24*time.Hour), 200)
	if err != nil {
		t.Fatalf("ListEndpointSessionRisks(empty): %v", err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("空结果应为空切片，实际 %#v", empty)
	}
}
