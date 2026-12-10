package postgres

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

// TestIngestDecisionDoesNotCreateAlertJob verifies rule decisions only enqueue
// continuous session adjudication; they never create an alert or an
// alert-scoped judgment job.
func TestIngestDecisionDoesNotCreateAlertJob(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	settings := judgment.DefaultSettings()
	settings.AsyncEnabled = true
	if _, err := store.SaveJudgmentSettings(ctx, orgID, settings); err != nil {
		t.Fatalf("SaveJudgmentSettings: %v", err)
	}
	at := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	fields, _ := json.Marshal(map[string]any{
		"tool_name": "Bash", "tool_input": map[string]any{"command": "echo hi"},
	})
	target := runtime.Event{
		InstallationID: "inst-alerts", EndpointID: endpoint.ID, EventID: "target-1", Sequence: 1,
		AgentProduct: "claude-code", Surface: "cli", NativeEventName: "PreToolUse",
		NormalizedJSON: fields, ObservedAt: at, NativeSessionID: "sess-alerts",
		OSUserID: "501", AgentInstanceID: "claude-alerts", SessionIDSource: "native",
	}
	decision := decisionEventFor(endpoint.ID, "decision-1", 2, "would_block", "rule-1", at, "target-1")
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{target, decision}); err != nil || n != 2 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	claimed, err := store.ClaimJob(ctx)
	if err != nil {
		t.Fatalf("ClaimJob: %v", err)
	}
	if claimed.EventID != "target-1" || claimed.AlertID != "" || claimed.SessionID == "" ||
		claimed.TriggerKind != judgment.TriggerSessionEvent {
		t.Fatalf("任务应为无告警的持续研判: %+v", claimed)
	}
	if _, err := store.ClaimJob(ctx); !errors.Is(err, judgment.ErrNoJob) {
		t.Fatalf("不应有规则告警任务: %v", err)
	}
	page, err := store.ListAlerts(ctx, orgID, runtime.AlertFilter{})
	if err != nil || page.Total != 0 {
		t.Fatalf("规则决定不得创建告警: total=%d err=%v", page.Total, err)
	}
}

func TestAlertCarriesLatestJudgmentAndStale(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	t0 := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	alert, err := store.UpsertAlert(ctx, orgID, runtime.Alert{
		DedupKey: endpoint.ID + "|sess-ai|ai-context|PreToolUse", ProtectionID: "runtime.ai-context",
		Severity: "high", Status: runtime.AlertOpen,
		FirstSeen: t0, LastSeen: t0.Add(2 * time.Minute),
		EvidenceEventIDs: []string{"d1", "d2"},
		Scope: runtime.AlertScope{
			EndpointID: endpoint.ID, SessionID: "sess-alerts", RuntimeSessionID: "runtime-session-1",
		},
	})
	if err != nil {
		t.Fatalf("UpsertAlert: %v", err)
	}
	if alert.Judgment != nil {
		t.Fatalf("没有研判时 judgment 应为 nil: %+v", alert.Judgment)
	}

	older := judgment.Judgment{
		OrganizationID: orgID, AlertID: alert.ID, EventID: "judgment-old",
		SessionID: alert.Scope.RuntimeSessionID,
		Status:    judgment.StatusSucceeded, Verdict: judgment.VerdictSuspicious,
		RiskScore: 40, Confidence: 0.6, RecommendedAction: "review",
		TriggerKind: judgment.TriggerPolicyDecision, PromptVersion: judgment.PromptVersion,
		ModelProfile: "test", CreatedAt: t0.Add(time.Minute), UpdatedAt: t0.Add(time.Minute),
	}
	savedOlder, err := store.SaveDirect(ctx, older)
	if err != nil {
		t.Fatalf("SaveDirect older: %v", err)
	}
	got, err := store.GetAlert(ctx, orgID, alert.ID)
	if err != nil {
		t.Fatalf("GetAlert: %v", err)
	}
	if got.Judgment == nil {
		t.Fatal("详情应带最新研判")
	}
	if got.Judgment.ID != savedOlder.ID || got.Judgment.Verdict != string(judgment.VerdictSuspicious) ||
		got.Judgment.Status != string(judgment.StatusSucceeded) || got.Judgment.RiskScore != 40 ||
		got.Judgment.Confidence != 0.6 || got.Judgment.RecommendedAction != "review" ||
		got.Judgment.TriggerKind != string(judgment.TriggerPolicyDecision) {
		t.Fatalf("研判摘要字段错误: %+v", got.Judgment)
	}
	// The judgment predates the alert's last hit, so it may miss newer events.
	if !got.Judgment.Stale || !got.Judgment.CreatedAt.Equal(t0.Add(time.Minute)) {
		t.Fatalf("stale/created_at 错误: %+v", got.Judgment)
	}

	newer := older
	newer.EventID = "judgment-new"
	newer.Verdict = judgment.VerdictMalicious
	newer.RiskScore = 85
	newer.Confidence = 0.9
	newer.RecommendedAction = "block"
	newer.CreatedAt = t0.Add(3 * time.Minute)
	newer.UpdatedAt = newer.CreatedAt
	savedNewer, err := store.SaveDirect(ctx, newer)
	if err != nil {
		t.Fatalf("SaveDirect newer: %v", err)
	}
	got, err = store.GetAlert(ctx, orgID, alert.ID)
	if err != nil || got.Judgment == nil {
		t.Fatalf("GetAlert err=%v judgment=%+v", err, got.Judgment)
	}
	if got.Judgment.ID != savedNewer.ID || got.Judgment.Verdict != string(judgment.VerdictMalicious) || got.Judgment.Stale {
		t.Fatalf("应取最新且非 stale 的研判: %+v", got.Judgment)
	}
	page, err := store.ListAlerts(ctx, orgID, runtime.AlertFilter{})
	if err != nil || len(page.Items) != 1 || page.Items[0].Judgment == nil || page.Items[0].Judgment.ID != savedNewer.ID {
		t.Fatalf("列表应带最新研判: err=%v page=%+v", err, page.Items)
	}
}

func TestListForAlertIncludesSynchronousJudgment(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	t0 := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	alert, err := store.UpsertAlert(ctx, orgID, runtime.Alert{
		DedupKey: endpoint.ID + "|sess-alerts|ai-context|PreToolUse", ProtectionID: "runtime.ai-context",
		Severity: "high", Status: runtime.AlertOpen,
		FirstSeen: t0, LastSeen: t0, EvidenceEventIDs: []string{"d1"},
		Scope: runtime.AlertScope{
			EndpointID: endpoint.ID, SessionID: "sess-alerts", RuntimeSessionID: "runtime-session-1",
		},
	})
	if err != nil {
		t.Fatalf("UpsertAlert: %v", err)
	}
	if alert.Scope.SessionID == "" {
		t.Fatalf("告警缺少原生会话: %+v", alert)
	}
	makeJudgment := func(eventID, alertID, sessionID string, at time.Time, verdict judgment.Verdict) judgment.Judgment {
		return judgment.Judgment{
			OrganizationID: orgID, AlertID: alertID, EventID: eventID,
			SessionID: sessionID,
			Status:    judgment.StatusSucceeded, Verdict: verdict,
			RiskScore: 70, Confidence: 0.8, RecommendedAction: "review",
			TriggerKind: judgment.TriggerPolicyDecision, PromptVersion: judgment.PromptVersion,
			ModelProfile: "test", CreatedAt: at, UpdatedAt: at,
		}
	}
	syncItem, err := store.SaveDirect(ctx, makeJudgment("sync-1", "", alert.Scope.SessionID, t0.Add(time.Minute), judgment.VerdictSuspicious))
	if err != nil {
		t.Fatalf("SaveDirect sync: %v", err)
	}
	asyncItem, err := store.SaveDirect(ctx, makeJudgment("async-1", alert.ID, alert.Scope.RuntimeSessionID, t0.Add(2*time.Minute), judgment.VerdictMalicious))
	if err != nil {
		t.Fatalf("SaveDirect async: %v", err)
	}

	items, err := store.ListForAlert(ctx, orgID, alert.ID, alert.Scope.SessionID, 10)
	if err != nil {
		t.Fatalf("ListForAlert: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("items=%d，期望直接研判与同步研判各 1 条: %+v", len(items), items)
	}
	if items[0].ID != asyncItem.ID || items[1].ID != syncItem.ID {
		t.Fatalf("应按 created_at 倒序返回: %+v", items)
	}
	if items[1].AlertID != "" {
		t.Fatalf("同步研判的 alert_id 应为空: %+v", items[1])
	}

	// The alert-linked listing keeps its previous direct-only contract.
	direct, err := store.ListByAlert(ctx, orgID, alert.ID, 10)
	if err != nil || len(direct) != 1 || direct[0].ID != asyncItem.ID {
		t.Fatalf("ListByAlert len=%d err=%v", len(direct), err)
	}
}

func sessionEventFor(endpointID, eventID string, seq int64, name string, at time.Time) runtime.Event {
	return runtime.Event{
		InstallationID: "inst-alerts", EndpointID: endpointID, EventID: eventID, Sequence: seq,
		AgentProduct: "claude-code", Surface: "cli", NativeEventName: name,
		ObservedAt: at, NativeSessionID: "sess-continuous",
		OSUserID: "501", AgentInstanceID: "claude-continuous", SessionIDSource: "native",
	}
}

// TestIngestEnqueuesContinuousJudgmentForPromptToolResult covers continuous
// adjudication: a batch of prompt/tool-call/tool-result is merged into one
// alert-free shadow session job for the latest event, lifecycle noise gets
// none, and re-ingest stays deduped.
func TestIngestEnqueuesContinuousJudgmentForPromptToolResult(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	settings := judgment.DefaultSettings()
	settings.AsyncEnabled = true
	if _, err := store.SaveJudgmentSettings(ctx, orgID, settings); err != nil {
		t.Fatalf("SaveJudgmentSettings: %v", err)
	}
	at := time.Date(2026, 11, 2, 1, 0, 0, 0, time.UTC)
	events := []runtime.Event{
		sessionEventFor(endpoint.ID, "prompt-1", 1, "UserPromptSubmit", at),
		sessionEventFor(endpoint.ID, "tool-1", 2, "PreToolUse", at.Add(time.Second)),
		sessionEventFor(endpoint.ID, "result-1", 3, "PostToolUse", at.Add(2*time.Second)),
		// Lifecycle noise must not enqueue.
		sessionEventFor(endpoint.ID, "lifecycle-start", 4, "SessionStart", at.Add(3*time.Second)),
		sessionEventFor(endpoint.ID, "lifecycle-stop", 5, "Stop", at.Add(4*time.Second)),
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != 5 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	job, err := store.ClaimJob(ctx)
	if err != nil {
		t.Fatalf("ClaimJob: %v", err)
	}
	if job.EventID != "result-1" {
		t.Fatalf("per-turn merge should keep the latest continuous event, got %+v", job)
	}
	// The job row does not hardcode shadow; the worker derives it from the
	// current async shadow switch and detection plan.
	if job.AlertID != "" || job.SessionID == "" || job.Shadow || job.TriggerKind != judgment.TriggerSessionEvent {
		t.Fatalf("merged job fields wrong: %+v", job)
	}
	if _, err := store.ClaimJob(ctx); !errors.Is(err, judgment.ErrNoJob) {
		t.Fatalf("batch must merge to one job, ClaimJob err=%v", err)
	}

	// Duplicate delivery is idempotent and does not enqueue a second job.
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != 0 {
		t.Fatalf("重复上报 n=%d err=%v", n, err)
	}
	if _, err := store.ClaimJob(ctx); !errors.Is(err, judgment.ErrNoJob) {
		t.Fatalf("重复上报不应新增任务，ClaimJob err=%v", err)
	}
}

func TestIngestEnqueuesDeepJudgmentForSessionEnd(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	settings := judgment.DefaultSettings()
	settings.AsyncEnabled = true
	if _, err := store.SaveJudgmentSettings(ctx, orgID, settings); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 2, 3, 0, 0, 0, time.UTC)
	if _, err := store.IngestEvents(ctx, orgID, []runtime.Event{
		sessionEventFor(endpoint.ID, "deep-end", 1, "SessionEnd", at),
	}); err != nil {
		t.Fatal(err)
	}
	job, err := store.ClaimJob(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if job.TriggerKind != judgment.TriggerSessionEnd || job.EventID != "deep-end" {
		t.Fatalf("expected deep session-end job, got %+v", job)
	}
}

func TestSemanticDetectionDoesNotCreateRuleAlerts(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	settings := judgment.DefaultSettings()
	settings.AsyncEnabled = true
	settings.SemanticDetectionEnabled = true
	settings.DetectionPlan.Mode = "primary"
	if _, err := store.SaveJudgmentSettings(ctx, orgID, settings); err != nil {
		t.Fatalf("SaveJudgmentSettings: %v", err)
	}
	at := time.Date(2026, 11, 2, 4, 0, 0, 0, time.UTC)
	target := sessionEventFor(endpoint.ID, "rule-off-target", 1, "PreToolUse", at)
	decision := decisionEventFor(endpoint.ID, "rule-off-decision", 2, "would_block", "rule-1", at, "rule-off-target")
	if _, err := store.IngestEvents(ctx, orgID, []runtime.Event{target, decision}); err != nil {
		t.Fatal(err)
	}
	job, err := store.ClaimJob(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if job.TriggerKind != judgment.TriggerSessionEvent || job.AlertID != "" {
		t.Fatalf("语义检测路径不得创建规则告警/任务: %+v", job)
	}
	if _, err := store.ClaimJob(ctx); !errors.Is(err, judgment.ErrNoJob) {
		t.Fatalf("unexpected second job: %v", err)
	}
	page, err := store.ListAlerts(ctx, orgID, runtime.AlertFilter{})
	if err != nil || page.Total != 0 {
		t.Fatalf("规则决定不得创建告警: total=%d err=%v", page.Total, err)
	}
}
