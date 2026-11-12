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

func decisionEventFor(endpointID, eventID string, seq int64, action, ruleID string, at time.Time, target string) runtime.Event {
	normalized, _ := json.Marshal(map[string]any{
		"action":           action,
		"rule_id":          ruleID,
		"policy_version":   "p-1",
		"model_version":    "m-1",
		"execution_status": "enforced",
		"target_event_id":  target,
	})
	return runtime.Event{
		InstallationID:  "inst-alerts",
		EndpointID:      endpointID,
		EventID:         eventID,
		Sequence:        seq,
		AgentProduct:    "claude-code",
		Surface:         "cli",
		NativeEventName: "AxivowPolicyDecision",
		NormalizedJSON:  normalized,
		ObservedAt:      at,
		NativeSessionID: "sess-alerts",
		OSUserID:        "501",
		AgentInstanceID: "claude-alerts",
		SessionIDSource: "native",
	}
}

func alertTestSetup(t *testing.T) (*Store, context.Context, string, inventory.Endpoint) {
	t.Helper()
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-alerts", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-alerts", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	return store, ctx, orgID, endpoint
}

// TestRuntimeAlertsIngestKeepsPolicyDecisionsOnly verifies rule hits no longer
// create alerts: decision events stay as policy decisions and execution
// evidence, but runtime_alerts is untouched.
func TestRuntimeAlertsIngestKeepsPolicyDecisionsOnly(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	events := []runtime.Event{
		decisionEventFor(endpoint.ID, "e1", 1, "denied", "rule-1", t0, "target-1"),
		decisionEventFor(endpoint.ID, "e2", 2, "denied", "rule-1", t0.Add(time.Minute), "target-2"),
		decisionEventFor(endpoint.ID, "e3", 3, "would_block", "rule-2", t0.Add(2*time.Minute), ""),
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != 3 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}

	page, err := store.ListAlerts(ctx, orgID, runtime.AlertFilter{})
	if err != nil {
		t.Fatalf("ListAlerts: %v", err)
	}
	if page.Total != 0 || len(page.Items) != 0 {
		t.Fatalf("规则决定不得创建告警: %+v", page)
	}

	sessions, _, err := store.ListSessions(ctx, orgID, "", 10, runtime.SessionFilter{})
	if err != nil || len(sessions) != 1 {
		t.Fatalf("ListSessions err=%v len=%d", err, len(sessions))
	}
	decisions, err := store.SessionDecisions(ctx, orgID, sessions[0].ID)
	if err != nil || len(decisions) != 3 {
		t.Fatalf("策略决定审计记录 len=%d err=%v，期望 3", len(decisions), err)
	}
	if _, err := store.ClaimJob(ctx); !errors.Is(err, judgment.ErrNoJob) {
		t.Fatalf("规则决定不应入队研判任务: %v", err)
	}
}

// TestRuntimeAlertListingFilters covers list filters for alerts created by the
// AI path (direct upsert), independent of rule alert derivation.
func TestRuntimeAlertListingFilters(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	first := runtime.Alert{
		DedupKey: endpoint.ID + "|sess|ai-high|PreToolUse", ProtectionID: "ai-high",
		Severity: "high", Status: runtime.AlertOpen,
		FirstSeen: t0, LastSeen: t0, EvidenceEventIDs: []string{"a"},
		EffectStatus: "enforced", PolicyVersion: "p-1",
		Scope: runtime.AlertScope{EndpointID: endpoint.ID, SessionID: "sess-alerts"},
	}
	if _, err := store.UpsertAlert(ctx, orgID, first); err != nil {
		t.Fatalf("UpsertAlert first: %v", err)
	}
	first.LastSeen = t0.Add(time.Minute)
	first.EvidenceEventIDs = []string{"a", "b"}
	if got, err := store.UpsertAlert(ctx, orgID, first); err != nil || got.Count != 2 {
		t.Fatalf("UpsertAlert aggregate count=%d err=%v", got.Count, err)
	}
	second := runtime.Alert{
		DedupKey: endpoint.ID + "|sess|ai-low|PreToolUse", ProtectionID: "ai-low",
		Severity: "low", Status: runtime.AlertOpen,
		FirstSeen: t0.Add(2 * time.Minute), LastSeen: t0.Add(2 * time.Minute),
		EvidenceEventIDs: []string{"c"},
		Scope:            runtime.AlertScope{EndpointID: endpoint.ID, SessionID: "sess-alerts"},
	}
	if _, err := store.UpsertAlert(ctx, orgID, second); err != nil {
		t.Fatalf("UpsertAlert second: %v", err)
	}

	page, err := store.ListAlerts(ctx, orgID, runtime.AlertFilter{})
	if err != nil {
		t.Fatalf("ListAlerts: %v", err)
	}
	if page.Total != 2 || page.Limit != 50 || page.Offset != 0 {
		t.Fatalf("分页默认值错误: %+v", page)
	}
	if page.Items[0].ProtectionID != "ai-low" || page.Items[1].ProtectionID != "ai-high" || page.Items[1].Count != 2 {
		t.Fatalf("排序/聚合错误: %+v", page.Items)
	}

	cases := []struct {
		name   string
		filter runtime.AlertFilter
		total  int
	}{
		{name: "severity", filter: runtime.AlertFilter{Severity: "high"}, total: 1},
		{name: "status", filter: runtime.AlertFilter{Status: runtime.AlertOpen}, total: 2},
		{name: "closed status", filter: runtime.AlertFilter{Status: runtime.AlertResolved}, total: 0},
		{name: "protection", filter: runtime.AlertFilter{ProtectionID: "ai-low"}, total: 1},
		{name: "endpoint", filter: runtime.AlertFilter{EndpointID: endpoint.ID}, total: 2},
		{name: "session", filter: runtime.AlertFilter{SessionID: "sess-alerts"}, total: 2},
		{name: "unknown session", filter: runtime.AlertFilter{SessionID: "sess-other"}, total: 0},
		{name: "limit and offset", filter: runtime.AlertFilter{Limit: 1, Offset: 1}, total: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			page, err := store.ListAlerts(ctx, orgID, tc.filter)
			if err != nil {
				t.Fatalf("ListAlerts: %v", err)
			}
			if page.Total != tc.total {
				t.Fatalf("total=%d，期望 %d", page.Total, tc.total)
			}
			if tc.filter.Limit > 0 && len(page.Items) != 1 {
				t.Fatalf("items=%d，期望 1", len(page.Items))
			}
		})
	}
}

func TestRuntimeAlertTriageLifecycleAndIsolation(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	upsert := func(endpointID, eventID string, at time.Time, protectionID string) runtime.Alert {
		t.Helper()
		alert, err := store.UpsertAlert(ctx, orgID, runtime.Alert{
			DedupKey: endpointID + "|sess-alerts|" + protectionID + "|PreToolUse", ProtectionID: protectionID,
			Severity: "high", Status: runtime.AlertOpen,
			FirstSeen: at, LastSeen: at, EvidenceEventIDs: []string{eventID},
			Scope: runtime.AlertScope{EndpointID: endpointID, SessionID: "sess-alerts"},
		})
		if err != nil {
			t.Fatalf("UpsertAlert: %v", err)
		}
		return alert
	}
	upsert(endpoint.ID, "e1", t0, "rule-1")
	page, err := store.ListAlerts(ctx, orgID, runtime.AlertFilter{})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("ListAlerts err=%v items=%d", err, len(page.Items))
	}
	alert := page.Items[0]

	if _, err := store.TriageAlert(ctx, orgID, alert.ID, runtime.AlertTriage{Status: "bogus"}); !errors.Is(err, runtime.ErrInvalidAlertPatch) {
		t.Fatalf("非法状态 err=%v，期望 ErrInvalidAlertPatch", err)
	}
	if _, err := store.TriageAlert(ctx, orgID, "not-a-uuid", runtime.AlertTriage{Status: runtime.AlertTriaged}); !errors.Is(err, runtime.ErrNotFound) {
		t.Fatalf("非法 ID err=%v，期望 ErrNotFound", err)
	}
	badAssignee := "not-a-user"
	if _, err := store.TriageAlert(ctx, orgID, alert.ID, runtime.AlertTriage{
		Status: runtime.AlertTriaged, AssigneeID: &badAssignee,
	}); !errors.Is(err, runtime.ErrInvalidAlertPatch) {
		t.Fatalf("非法负责人 err=%v，期望 ErrInvalidAlertPatch", err)
	}

	admin, err := store.GetUserByUsername(ctx, orgID, "admin")
	if err != nil {
		t.Fatalf("GetUserByUsername: %v", err)
	}
	comment := "已确认并下发修复"
	triaged, err := store.TriageAlert(ctx, orgID, alert.ID, runtime.AlertTriage{
		Status: runtime.AlertTriaged, AssigneeID: &admin.ID, Comment: &comment,
	})
	if err != nil {
		t.Fatalf("TriageAlert: %v", err)
	}
	if triaged.Status != runtime.AlertTriaged || triaged.AssigneeID == nil || *triaged.AssigneeID != admin.ID || triaged.Comment != comment {
		t.Fatalf("分诊结果错误: %+v", triaged)
	}

	// 关闭后释放 dedup key；再次命中创建新告警，历史告警不被复活。
	if _, err := store.TriageAlert(ctx, orgID, alert.ID, runtime.AlertTriage{Status: runtime.AlertResolved}); err != nil {
		t.Fatalf("关闭告警: %v", err)
	}
	upsert(endpoint.ID, "e2", t0.Add(time.Minute), "rule-1")
	page, err = store.ListAlerts(ctx, orgID, runtime.AlertFilter{})
	if err != nil || page.Total != 2 {
		t.Fatalf("重新命中后 total=%d err=%v，期望 2", page.Total, err)
	}
	var active runtime.Alert
	for _, a := range page.Items {
		if runtime.IsActiveAlertStatus(a.Status) {
			active = a
		}
	}
	if active.ID == "" || active.ID == alert.ID || active.Count != 1 {
		t.Fatalf("新的活动告警错误: %+v", active)
	}

	// 重新打开历史告警会与当前活动告警冲突。
	if _, err := store.TriageAlert(ctx, orgID, alert.ID, runtime.AlertTriage{Status: runtime.AlertOpen}); !errors.Is(err, runtime.ErrAlertConflict) {
		t.Fatalf("重开历史告警 err=%v，期望 ErrAlertConflict", err)
	}

	// 组织隔离：另一个组织看不到本组织的告警。
	otherOrgID := "00000000-0000-4000-8000-0000000000b2"
	bootstrapOrg(ctx, t, store, otherOrgID, "org-other", "admin")
	otherEndpoint, err := store.CreateEndpoint(ctx, otherOrgID, inventory.Endpoint{
		Hostname: "host-other", OS: "linux", Architecture: "amd64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint(other): %v", err)
	}
	otherAlert, err := store.UpsertAlert(ctx, otherOrgID, runtime.Alert{
		DedupKey: otherEndpoint.ID + "|sess-other|ai|PreToolUse", ProtectionID: "runtime.ai-context",
		Severity: "high", Status: runtime.AlertOpen,
		FirstSeen: t0, LastSeen: t0, EvidenceEventIDs: []string{"other-1"},
		Scope: runtime.AlertScope{EndpointID: otherEndpoint.ID, SessionID: "sess-other"},
	})
	if err != nil {
		t.Fatalf("UpsertAlert(other): %v", err)
	}
	otherPage, err := store.ListAlerts(ctx, otherOrgID, runtime.AlertFilter{})
	if err != nil || otherPage.Total != 1 || otherPage.Items[0].ID != otherAlert.ID {
		t.Fatalf("other ListAlerts total=%d err=%v", otherPage.Total, err)
	}
	if _, err := store.GetAlert(ctx, otherOrgID, alert.ID); !errors.Is(err, runtime.ErrNotFound) {
		t.Fatalf("跨组织 GetAlert err=%v，期望 ErrNotFound", err)
	}
	if _, err := store.TriageAlert(ctx, otherOrgID, alert.ID, runtime.AlertTriage{Status: runtime.AlertTriaged}); !errors.Is(err, runtime.ErrNotFound) {
		t.Fatalf("跨组织 TriageAlert err=%v，期望 ErrNotFound", err)
	}
}

func TestUpsertAlertAccumulatesActiveKey(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	alert := runtime.Alert{
		DedupKey:         endpoint.ID + "|sess|ai|denied",
		ProtectionID:     "runtime.ai-context",
		Severity:         "high",
		Status:           runtime.AlertOpen,
		FirstSeen:        t0,
		LastSeen:         t0,
		EvidenceEventIDs: []string{"a"},
		Scope:            runtime.AlertScope{EndpointID: endpoint.ID},
	}
	first, err := store.UpsertAlert(ctx, orgID, alert)
	if err != nil || first.Count != 1 {
		t.Fatalf("UpsertAlert first count=%d err=%v", first.Count, err)
	}
	alert.LastSeen = t0.Add(time.Minute)
	alert.EvidenceEventIDs = []string{"a", "b"}
	second, err := store.UpsertAlert(ctx, orgID, alert)
	if err != nil {
		t.Fatalf("UpsertAlert second: %v", err)
	}
	if second.ID != first.ID || second.Count != 2 {
		t.Fatalf("累加结果错误: id=%s count=%d", second.ID, second.Count)
	}
	if len(second.EvidenceEventIDs) != 2 || !second.LastSeen.Equal(t0.Add(time.Minute)) {
		t.Fatalf("证据/时间未更新: %+v", second)
	}
}

// Exercise the exact references used by the alert investigation UI, including
// the observation body (not just the generated policy-decision event).
func TestAlertInvestigationReferencesRoundTrip(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	at := time.Now().UTC()
	decision := decisionEventFor(endpoint.ID, "decision-investigation", 2, "would_block", "rt.command.recursive_delete", at, "observation-investigation")
	decision.NormalizedJSON = []byte(`{"action":"would_block","rule_id":"rt.command.recursive_delete","execution_status":"not_applied","target_event_id":"observation-investigation","findings":[{"rule_id":"rt.command.recursive_delete","category":"command","severity":"high","mode":"observe","reason":"outside workspace","evidence":["/tmp/demo"]}]}`)
	observation := decision
	observation.EventID = "observation-investigation"
	observation.Sequence = 1
	observation.NativeEventName = "PreToolUse"
	observation.NativeToolID = "tool-call-1"
	observation.ProductVersion = "reported-version"
	observation.NormalizedJSON = []byte(`{"cwd":"/workspace/demo","tool_name":"Bash","tool_input":{"command":"example"}}`)
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{observation, decision}); err != nil || n != 2 {
		t.Fatalf("ingest n=%d err=%v", n, err)
	}
	sessions, _, err := store.ListSessions(ctx, orgID, "", 10, runtime.SessionFilter{})
	if err != nil || len(sessions) != 1 {
		t.Fatalf("ListSessions err=%v len=%d", err, len(sessions))
	}
	alert, err := store.UpsertAlert(ctx, orgID, runtime.Alert{
		DedupKey:     endpoint.ID + "|" + decision.NativeSessionID + "|ai-context|PreToolUse",
		ProtectionID: "runtime.ai-context",
		Severity:     "high", Status: runtime.AlertOpen, FirstSeen: at, LastSeen: at,
		EvidenceEventIDs: []string{decision.EventID, observation.EventID},
		EffectStatus:     "not_applied",
		Scope: runtime.AlertScope{
			EndpointID:       endpoint.ID,
			SessionID:        decision.NativeSessionID,
			RuntimeSessionID: sessions[0].ID,
		},
	})
	if err != nil {
		t.Fatalf("UpsertAlert: %v", err)
	}
	if alert.Scope.RuntimeSessionID == "" || alert.Scope.SessionID != decision.NativeSessionID || alert.Severity != "high" || alert.EffectStatus != "not_applied" {
		t.Fatalf("incorrect alert projection: %+v", alert)
	}
	for _, id := range alert.EvidenceEventIDs {
		if _, err := store.SessionEvent(ctx, orgID, alert.Scope.RuntimeSessionID, id); err != nil {
			t.Fatalf("broken evidence reference %s: %v", id, err)
		}
	}
	event, err := store.SessionEvent(ctx, orgID, alert.Scope.RuntimeSessionID, observation.EventID)
	if err != nil || event.NativeToolID != observation.NativeToolID || event.ProductVersion != observation.ProductVersion {
		t.Fatalf("lost event metadata: %+v err=%v", event, err)
	}
	var fields map[string]any
	if err := json.Unmarshal(event.Normalized, &fields); err != nil || fields["cwd"] != "/workspace/demo" {
		t.Fatalf("lost cwd: %s err=%v", event.Normalized, err)
	}
	decisions, err := store.SessionDecisions(ctx, orgID, alert.Scope.RuntimeSessionID)
	if err != nil || len(decisions) != 1 || decisions[0].EventID != observation.EventID {
		t.Fatalf("broken decision link: %+v err=%v", decisions, err)
	}
	if _, err := store.SessionEvent(ctx, "00000000-0000-4000-8000-000000000099", alert.Scope.RuntimeSessionID, observation.EventID); !errors.Is(err, runtime.ErrNotFound) {
		t.Fatalf("cross-org event must be hidden: %v", err)
	}
}

// TestRuntimeAlertQueryFilter covers the case-insensitive q search over alert
// identity, detection names, reason and scope identifiers, plus its AND
// combination with structured filters.
func TestRuntimeAlertQueryFilter(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

	credential, err := store.UpsertAlert(ctx, orgID, runtime.Alert{
		DedupKey: endpoint.ID + "|sess-alpha|ai|credential-exfil", ProtectionID: "runtime.ai-context",
		DetectionName: "凭据窃取与外传", LatestDetectionName: "凭据外传复核", Severity: "high", Status: runtime.AlertOpen,
		Reason: "读取 ~/.ssh/id_rsa 并外传", FirstSeen: t0, LastSeen: t0, EvidenceEventIDs: []string{"q1"},
		Scope: runtime.AlertScope{
			EndpointID: endpoint.ID, SessionID: "sess-alpha",
			RuntimeSessionID: "runtime-beta", AgentProduct: "claude-code",
		},
	})
	if err != nil {
		t.Fatalf("UpsertAlert credential: %v", err)
	}
	if _, err := store.UpsertAlert(ctx, orgID, runtime.Alert{
		DedupKey: endpoint.ID + "|sess-gamma|ai|egress", ProtectionID: "runtime.ai-context",
		DetectionName: "可疑外联", Severity: "low", Status: runtime.AlertOpen,
		Reason: "连接未知主机", FirstSeen: t0.Add(time.Minute), LastSeen: t0.Add(time.Minute),
		EvidenceEventIDs: []string{"q2"},
		Scope:            runtime.AlertScope{EndpointID: endpoint.ID, SessionID: "sess-gamma", AgentProduct: "openclaw"},
	}); err != nil {
		t.Fatalf("UpsertAlert egress: %v", err)
	}

	cases := []struct {
		name   string
		filter runtime.AlertFilter
		total  int
	}{
		{name: "reason case-insensitive", filter: runtime.AlertFilter{Query: "SSH"}, total: 1},
		{name: "detection name", filter: runtime.AlertFilter{Query: "凭据窃取"}, total: 1},
		{name: "latest detection name", filter: runtime.AlertFilter{Query: "凭据外传复核"}, total: 1},
		{name: "native session", filter: runtime.AlertFilter{Query: "sess-alpha"}, total: 1},
		{name: "runtime session case-insensitive", filter: runtime.AlertFilter{Query: "RUNTIME-BETA"}, total: 1},
		{name: "agent product", filter: runtime.AlertFilter{Query: "Claude-Code"}, total: 1},
		{name: "dedup key", filter: runtime.AlertFilter{Query: "credential-exfil"}, total: 1},
		{name: "alert id", filter: runtime.AlertFilter{Query: credential.ID}, total: 1},
		{name: "no match", filter: runtime.AlertFilter{Query: "nonexistent"}, total: 0},
		{name: "q AND severity", filter: runtime.AlertFilter{Query: "ssh", Severity: "low"}, total: 0},
		{name: "q AND session", filter: runtime.AlertFilter{Query: "ssh", SessionID: "sess-alpha"}, total: 1},
		{name: "q AND endpoint", filter: runtime.AlertFilter{Query: "sess", EndpointID: endpoint.ID}, total: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			page, err := store.ListAlerts(ctx, orgID, tc.filter)
			if err != nil {
				t.Fatalf("ListAlerts: %v", err)
			}
			if page.Total != tc.total || len(page.Items) != tc.total {
				t.Fatalf("total=%d items=%d，期望 %d", page.Total, len(page.Items), tc.total)
			}
		})
	}

	// Organization isolation applies to text search as well.
	otherOrgID := "00000000-0000-4000-8000-0000000000b3"
	bootstrapOrg(ctx, t, store, otherOrgID, "org-alerts-query", "admin")
	page, err := store.ListAlerts(ctx, otherOrgID, runtime.AlertFilter{Query: "ssh"})
	if err != nil || page.Total != 0 {
		t.Fatalf("跨组织 q 搜索 total=%d err=%v，期望 0", page.Total, err)
	}
}
