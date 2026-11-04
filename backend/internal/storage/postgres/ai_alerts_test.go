package postgres

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

func internalSessionID(t *testing.T, store *Store, orgID, nativeSession string) string {
	t.Helper()
	var id string
	err := store.pool.QueryRow(t.Context(), `
SELECT id::text FROM agent_sessions
WHERE organization_id = $1 AND native_session_id = $2
ORDER BY started_at DESC LIMIT 1`, orgID, nativeSession).Scan(&id)
	if err != nil {
		t.Fatalf("internalSessionID: %v", err)
	}
	return id
}

func TestSaveDirectCreatesAIOnlyAlert(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	t0 := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{
		decisionEventFor(endpoint.ID, "d-ai", 1, "denied", "rule-ai", t0, "target-ai"),
	}); err != nil || n != 1 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	internalID := internalSessionID(t, store, orgID, "sess-alerts")

	save := func(eventID, category string, at time.Time) judgment.Judgment {
		t.Helper()
		item, err := store.SaveDirect(ctx, judgment.Judgment{
			OrganizationID: orgID, EventID: eventID, SessionID: internalID,
			EndpointID: endpoint.ID, RuleID: "", ControlPoint: "PreToolUse",
			Status: judgment.StatusSucceeded, Verdict: judgment.VerdictMalicious,
			RiskScore: 82, Confidence: 0.91, RecommendedAction: "block",
			DetectionName: "凭据窃取与外传", Categories: []string{category}, Rationale: "模型判断该会话在窃取凭证",
			Evidence:    []judgment.Evidence{{EventID: eventID, Quote: "cat ~/.ssh/id_rsa"}},
			TriggerKind: judgment.TriggerSessionEvent, ModelName: "test-model",
			CreatedAt: at, UpdatedAt: at,
		})
		if err != nil {
			t.Fatalf("SaveDirect: %v", err)
		}
		return item
	}

	first := save("ai-1", "prompt_injection", t0.Add(time.Minute))
	if first.AlertID == "" {
		t.Fatalf("AI-only 研判应生成告警: %+v", first)
	}

	page, err := store.ListAlerts(ctx, orgID, runtime.AlertFilter{})
	if err != nil {
		t.Fatalf("ListAlerts: %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("total=%d，期望规则告警与 AI 告警各 1 条: %+v", page.Total, page.Items)
	}
	var aiAlert runtime.Alert
	for _, alert := range page.Items {
		if alert.ID == first.AlertID {
			aiAlert = alert
		}
	}
	if aiAlert.ID == "" {
		t.Fatalf("未找到 AI 告警 %s: %+v", first.AlertID, page.Items)
	}
	if aiAlert.ProtectionID != aiAlertProtectionID || aiAlert.RuleID != "" {
		t.Fatalf("AI 告警来源字段错误: %+v", aiAlert)
	}
	if aiAlert.DetectionName != "凭据窃取与外传" {
		t.Fatalf("AI 告警应保存模型生成的检测名称: %+v", aiAlert)
	}
	if aiAlert.Scope.RuntimeSessionID != internalID || aiAlert.Scope.SessionID != "sess-alerts" {
		t.Fatalf("AI 告警会话作用域错误: %+v", aiAlert.Scope)
	}
	if aiAlert.Severity != "critical" || aiAlert.Category != "prompt_injection" {
		t.Fatalf("AI 告警严重度/分类错误: %+v", aiAlert)
	}
	if aiAlert.Judgment == nil || aiAlert.Judgment.ID != first.ID {
		t.Fatalf("AI 告警应关联自身研判: %+v", aiAlert.Judgment)
	}

	var storedAlertID string
	if err := store.pool.QueryRow(ctx,
		`SELECT COALESCE(alert_id::text, '') FROM runtime_judgments WHERE id = $1`, first.ID,
	).Scan(&storedAlertID); err != nil {
		t.Fatalf("读取研判 alert_id: %v", err)
	}
	if storedAlertID != first.AlertID {
		t.Fatalf("研判 alert_id=%q，期望 %q", storedAlertID, first.AlertID)
	}

	// The same session and category must aggregate instead of creating a
	// second AI alert.
	second := save("ai-2", "prompt_injection", t0.Add(2*time.Minute))
	if second.AlertID != first.AlertID {
		t.Fatalf("重复 AI 命中应聚合到同一告警: first=%s second=%s", first.AlertID, second.AlertID)
	}
	page, err = store.ListAlerts(ctx, orgID, runtime.AlertFilter{})
	if err != nil || page.Total != 2 {
		t.Fatalf("聚合后 total=%d err=%v", page.Total, err)
	}
	for _, alert := range page.Items {
		if alert.ID == first.AlertID && alert.Count != 2 {
			t.Fatalf("AI 告警 count=%d，期望 2", alert.Count)
		}
	}

	detections, err := store.ListAlertDetections(ctx, orgID, first.AlertID, 10)
	if err != nil || len(detections) != 2 {
		t.Fatalf("detections=%d err=%v", len(detections), err)
	}
	if detections[0].DetectionName != "凭据窃取与外传" || detections[0].Shadow {
		t.Fatalf("detection history = %+v", detections[0])
	}
	for _, alert := range page.Items {
		if alert.ID == first.AlertID && (alert.AggregationVersion != 2 || alert.DetectionKey == "") {
			t.Fatalf("AI alert aggregation fields = %+v", alert)
		}
	}

	// The endpoint reports the actual execution result for the same AI alert.
	// Ingestion must update that alert, not create a second rule-less alert.
	decision, _ := json.Marshal(map[string]any{
		"action":           "denied",
		"alert_id":         first.AlertID,
		"rule_id":          "",
		"policy_version":   "p-1",
		"execution_status": "enforced",
		"control_point":    "PreToolUse",
		"reason":           "contextual risk: 模型判定为恶意",
		"target_event_id":  "ai-1",
	})
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{{
		InstallationID: "inst-alerts", EndpointID: endpoint.ID, EventID: "ai-exec-1", Sequence: 99,
		AgentProduct: "claude-code", Surface: "cli", NativeEventName: "AxivowPolicyDecision",
		NormalizedJSON: decision, ObservedAt: t0.Add(3 * time.Minute),
		NativeSessionID: "sess-alerts", OSUserID: "501", AgentInstanceID: "claude-alerts",
		SessionIDSource: "native",
	}}); err != nil || n != 1 {
		t.Fatalf("IngestEvents execution n=%d err=%v", n, err)
	}
	page, err = store.ListAlerts(ctx, orgID, runtime.AlertFilter{})
	if err != nil || page.Total != 2 {
		t.Fatalf("执行回写后 total=%d err=%v，不应新增告警", page.Total, err)
	}
	for _, alert := range page.Items {
		if alert.ID != first.AlertID {
			continue
		}
		if alert.EffectStatus != "enforced" || alert.DecisionAction != "denied" {
			t.Fatalf("AI 告警未回写执行结果: %+v", alert)
		}
		found := false
		for _, id := range alert.EvidenceEventIDs {
			if id == "ai-exec-1" {
				found = true
			}
		}
		if !found {
			t.Fatalf("执行事件未进入告警证据: %+v", alert.EvidenceEventIDs)
		}
	}
}

func TestSaveDirectSkipsAIAlertForBenignOrRuleJudgment(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	t0 := time.Date(2026, 11, 3, 1, 0, 0, 0, time.UTC)
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{
		decisionEventFor(endpoint.ID, "d-ai-skip", 1, "denied", "rule-skip", t0, "target-skip"),
	}); err != nil || n != 1 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	internalID := internalSessionID(t, store, orgID, "sess-alerts")

	benign, err := store.SaveDirect(ctx, judgment.Judgment{
		OrganizationID: orgID, EventID: "ai-benign", SessionID: internalID,
		EndpointID: endpoint.ID, Status: judgment.StatusSucceeded,
		Verdict: judgment.VerdictBenign, RiskScore: 5, Confidence: 0.8,
		Categories: []string{"prompt_injection"}, CreatedAt: t0, UpdatedAt: t0,
	})
	if err != nil {
		t.Fatalf("SaveDirect benign: %v", err)
	}
	if benign.AlertID != "" {
		t.Fatalf("benign 研判不应生成 AI 告警: %+v", benign)
	}

	ruleBound, err := store.SaveDirect(ctx, judgment.Judgment{
		OrganizationID: orgID, EventID: "ai-rule", SessionID: internalID,
		EndpointID: endpoint.ID, RuleID: "rule-skip", Status: judgment.StatusSucceeded,
		Verdict: judgment.VerdictMalicious, RiskScore: 90, Confidence: 0.9,
		Categories: []string{"prompt_injection"}, CreatedAt: t0, UpdatedAt: t0,
	})
	if err != nil {
		t.Fatalf("SaveDirect rule: %v", err)
	}
	if ruleBound.AlertID != "" {
		t.Fatalf("已有规则归属的研判不应另建 AI 告警: %+v", ruleBound)
	}
}

func TestSaveDirectPersistsModelMissingContext(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	t0 := time.Date(2026, 11, 4, 1, 0, 0, 0, time.UTC)
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{
		decisionEventFor(endpoint.ID, "d-missing", 1, "denied", "rule-missing", t0, "target-missing"),
	}); err != nil || n != 1 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	internalID := internalSessionID(t, store, orgID, "sess-alerts")
	item, err := store.SaveDirect(ctx, judgment.Judgment{
		OrganizationID: orgID, EventID: "missing-1", SessionID: internalID,
		EndpointID: endpoint.ID, Status: judgment.StatusSucceeded,
		Verdict: judgment.VerdictUndetermined, RiskScore: 10, Confidence: 0.4,
		Categories:     []string{"prompt_injection"},
		MissingContext: []string{"tool_result", "user_prompt_excerpt"},
		TriggerKind:    judgment.TriggerSessionEvent, CreatedAt: t0, UpdatedAt: t0,
	})
	if err != nil {
		t.Fatalf("SaveDirect: %v", err)
	}
	got, err := store.Get(ctx, orgID, item.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if len(got.MissingContext) != 2 || got.MissingContext[0] != "tool_result" {
		t.Fatalf("missing_context = %+v", got.MissingContext)
	}
}
