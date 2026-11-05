package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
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

func TestRuntimeAlertsIngestAggregationAndFilters(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	events := []runtime.Event{
		decisionEventFor(endpoint.ID, "e1", 1, "denied", "rule-1", t0, "target-1"),
		decisionEventFor(endpoint.ID, "e2", 2, "denied", "rule-1", t0.Add(time.Minute), "target-2"),
		// 重复的 target 不应在证据中重复出现。
		decisionEventFor(endpoint.ID, "e3", 3, "denied", "rule-1", t0.Add(2*time.Minute), "target-1"),
		// detected 不生成告警。
		decisionEventFor(endpoint.ID, "e4", 4, "detected", "rule-1", t0.Add(3*time.Minute), "target-3"),
		// 影子动作生成低危告警，并按自己的 dedup key 聚合。
		decisionEventFor(endpoint.ID, "e5", 5, "would_block", "rule-2", t0.Add(4*time.Minute), ""),
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != 5 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}

	page, err := store.ListAlerts(ctx, orgID, runtime.AlertFilter{})
	if err != nil {
		t.Fatalf("ListAlerts: %v", err)
	}
	if page.Total != 2 || len(page.Items) != 2 {
		t.Fatalf("total=%d items=%d，期望 2", page.Total, len(page.Items))
	}
	if page.Limit != 50 || page.Offset != 0 {
		t.Fatalf("分页默认值错误: %+v", page)
	}
	// last_seen 倒序：rule-2 的最后命中更晚。
	if page.Items[0].RuleID != "rule-2" || page.Items[1].RuleID != "rule-1" {
		t.Fatalf("排序错误: %s, %s", page.Items[0].RuleID, page.Items[1].RuleID)
	}

	var high runtime.Alert
	for _, a := range page.Items {
		if a.RuleID == "rule-1" {
			high = a
		}
	}
	if high.Severity != "high" || high.Status != runtime.AlertOpen || high.Count != 3 {
		t.Fatalf("rule-1 聚合错误: %+v", high)
	}
	if high.ProtectionID != "rule-1" || high.EffectStatus != "enforced" || high.PolicyVersion != "p-1" {
		t.Fatalf("字段映射错误: %+v", high)
	}
	if !high.FirstSeen.Equal(t0) || !high.LastSeen.Equal(t0.Add(2*time.Minute)) {
		t.Fatalf("first_seen/last_seen = %v/%v", high.FirstSeen, high.LastSeen)
	}
	if len(high.EvidenceEventIDs) != 5 {
		t.Fatalf("evidence_event_ids = %v，期望 5 个去重后的 id", high.EvidenceEventIDs)
	}
	seenTarget := 0
	for _, id := range high.EvidenceEventIDs {
		if id == "target-1" {
			seenTarget++
		}
	}
	if seenTarget != 1 {
		t.Fatalf("target-1 在证据中出现 %d 次，期望去重为 1", seenTarget)
	}
	if high.Scope.EndpointID != endpoint.ID || high.Scope.SessionID != "sess-alerts" {
		t.Fatalf("scope = %+v", high.Scope)
	}
	sessions, _, err := store.ListSessions(ctx, orgID, "", 10, runtime.SessionFilter{})
	if err != nil || len(sessions) != 1 {
		t.Fatalf("ListSessions err=%v len=%d", err, len(sessions))
	}
	if high.Scope.RuntimeSessionID != sessions[0].ID {
		t.Fatalf("scope.runtime_session_id = %q，期望内部会话 %q", high.Scope.RuntimeSessionID, sessions[0].ID)
	}

	// 重复上报同一事件不重复计数。
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{events[0]}); err != nil || n != 0 {
		t.Fatalf("重复事件 n=%d err=%v", n, err)
	}
	got, err := store.GetAlert(ctx, orgID, high.ID)
	if err != nil || got.Count != 3 {
		t.Fatalf("重复事件后 count=%d err=%v", got.Count, err)
	}

	cases := []struct {
		name   string
		filter runtime.AlertFilter
		total  int
	}{
		{name: "severity", filter: runtime.AlertFilter{Severity: "high"}, total: 1},
		{name: "status", filter: runtime.AlertFilter{Status: runtime.AlertOpen}, total: 2},
		{name: "closed status", filter: runtime.AlertFilter{Status: runtime.AlertResolved}, total: 0},
		{name: "protection", filter: runtime.AlertFilter{ProtectionID: "rule-2"}, total: 1},
		{name: "endpoint", filter: runtime.AlertFilter{EndpointID: endpoint.ID}, total: 2},
		{name: "session", filter: runtime.AlertFilter{SessionID: "sess-alerts"}, total: 2},
		{name: "internal session", filter: runtime.AlertFilter{SessionID: sessions[0].ID}, total: 2},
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
	mustIngest := func(events ...runtime.Event) {
		t.Helper()
		if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != len(events) {
			t.Fatalf("IngestEvents n=%d err=%v", n, err)
		}
	}
	mustIngest(decisionEventFor(endpoint.ID, "e1", 1, "denied", "rule-1", t0, "target-1"))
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
	mustIngest(decisionEventFor(endpoint.ID, "e2", 2, "denied", "rule-1", t0.Add(time.Minute), "target-2"))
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
	otherEvent := decisionEventFor(otherEndpoint.ID, "other-1", 1, "denied", "rule-9", t0, "")
	otherEvent.InstallationID = "inst-other"
	if n, err := store.IngestEvents(ctx, otherOrgID, []runtime.Event{otherEvent}); err != nil || n != 1 {
		t.Fatalf("other IngestEvents n=%d err=%v", n, err)
	}
	otherPage, err := store.ListAlerts(ctx, otherOrgID, runtime.AlertFilter{})
	if err != nil || otherPage.Total != 1 || otherPage.Items[0].RuleID != "rule-9" {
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
		DedupKey:         endpoint.ID + "|sess|rule-1|denied",
		ProtectionID:     "rule-1",
		RuleID:           "rule-1",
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
	page, err := store.ListAlerts(ctx, orgID, runtime.AlertFilter{EndpointID: endpoint.ID})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("alerts=%+v err=%v", page, err)
	}
	alert := page.Items[0]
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
