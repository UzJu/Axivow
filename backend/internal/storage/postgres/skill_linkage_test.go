package postgres

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func skillPreToolUseEvent(t *testing.T, endpointID, sessionID, eventID, toolUseID, skill, product string, sequence int64, at time.Time) runtime.Event {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"tool_name":  "Skill",
		"tool_input": map[string]any{"skill": skill},
	})
	if err != nil {
		t.Fatalf("marshal normalized_fields: %v", err)
	}
	return runtime.Event{
		InstallationID:  "inst-skill-linkage",
		EndpointID:      endpointID,
		EventID:         eventID,
		Sequence:        sequence,
		AgentProduct:    product,
		Surface:         "cli",
		NativeEventName: "PreToolUse",
		NativeToolID:    toolUseID,
		NormalizedJSON:  raw,
		ObservedAt:      at,
		NativeSessionID: sessionID,
		OSUserID:        "501",
		AgentInstanceID: "claude-" + product,
		SessionIDSource: "native",
	}
}

// seedObservedSkill creates one Skill asset and observes it on an endpoint.
// The returned asset id is reused when the same Skill is observed elsewhere.
func seedObservedSkill(t *testing.T, store *Store, orgID, endpointID, assetID, name, product, sourcePath string) string {
	t.Helper()
	ctx := context.Background()
	asset := inventory.Asset{
		ID: assetID, AssetType: inventory.AssetTypeSkill, Name: name,
		AgentProduct: product, Observed: true,
	}
	if err := store.UpsertAssetObservation(ctx, orgID, asset,
		inventory.AssetVersion{Version: "1.0.0", ContentHash: "hash-" + name},
		inventory.EndpointAssetObservation{
			EndpointID: endpointID, AgentProduct: product, SourceScope: "skill",
			SourceKey: sourcePath, SourcePath: sourcePath,
			PermissionState: "observed", State: "observed",
		}); err != nil {
		t.Fatalf("UpsertAssetObservation(%s): %v", sourcePath, err)
	}
	if assetID != "" {
		return assetID
	}
	var id string
	if err := store.pool.QueryRow(ctx,
		`SELECT id FROM assets WHERE organization_id = $1 AND name = $2 AND asset_type = 'skill' AND agent_product = $3`,
		orgID, name, product).Scan(&id); err != nil {
		t.Fatalf("查询资产 %s: %v", name, err)
	}
	return id
}

func TestSkillRuntimeInvocationsLinkage(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000010"
	bootstrapOrg(ctx, t, store, orgID, "org-skill-linkage", "admin")

	endpointA, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-a", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint A: %v", err)
	}
	endpointB, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-b", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint B: %v", err)
	}
	endpointC, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-c", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint C: %v", err)
	}

	assetID := seedObservedSkill(t, store, orgID, endpointA.ID, "", "update-config", "claude-code", "/skills/update-config")
	seedObservedSkill(t, store, orgID, endpointB.ID, assetID, "update-config", "claude-code", "/skills/update-config")

	t0 := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	events := []runtime.Event{
		skillPreToolUseEvent(t, endpointA.ID, "sess-a", "a1", "tool-a1", "update-config", "claude-code", 1, t0),
		skillPreToolUseEvent(t, endpointA.ID, "sess-a", "a2", "tool-a2", "update-config", "claude-code", 2, t0.Add(time.Minute)),
		skillPreToolUseEvent(t, endpointA.ID, "sess-codex", "a3", "tool-a3", "update-config", "codex", 3, t0.Add(2*time.Minute)),
		skillPreToolUseEvent(t, endpointB.ID, "sess-b", "b1", "tool-b1", "update-config", "claude-code", 4, t0.Add(3*time.Minute)),
		// Endpoint C never observed the asset: its call must not count.
		skillPreToolUseEvent(t, endpointC.ID, "sess-c", "c1", "tool-c1", "update-config", "claude-code", 5, t0.Add(4*time.Minute)),
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != len(events) {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}

	page, err := store.ListSkillRuntimeInvocations(ctx, orgID, assetID, 10, 0)
	if err != nil {
		t.Fatalf("ListSkillRuntimeInvocations: %v", err)
	}
	if page.Total != 2 || len(page.Items) != 2 {
		t.Fatalf("total=%d items=%d，期望 2 个会话（product 不匹配与未观测端点均不计入）", page.Total, len(page.Items))
	}
	if page.Items[0].EndpointHostname != "host-b" || page.Items[0].InvocationCount != 1 {
		t.Fatalf("items[0]=%+v，期望 host-b 最近一次调用", page.Items[0])
	}
	if page.Items[1].EndpointHostname != "host-a" || page.Items[1].InvocationCount != 2 {
		t.Fatalf("items[1]=%+v，期望 host-a 聚合两次调用", page.Items[1])
	}
	if page.Items[1].ToolUseID != "tool-a2" {
		t.Fatalf("tool_use_id=%q，期望最近一次调用的 tool-a2", page.Items[1].ToolUseID)
	}

	// Pagination keeps the total over all sessions.
	first, err := store.ListSkillRuntimeInvocations(ctx, orgID, assetID, 1, 0)
	if err != nil || first.Total != 2 || len(first.Items) != 1 {
		t.Fatalf("分页 first=%+v err=%v", first, err)
	}
	second, err := store.ListSkillRuntimeInvocations(ctx, orgID, assetID, 1, 1)
	if err != nil || len(second.Items) != 1 || second.Items[0].SessionID != page.Items[1].SessionID {
		t.Fatalf("分页 second=%+v err=%v", second, err)
	}

	// Alert count uses the internal session id.
	var sessionA string
	for _, item := range page.Items {
		if item.EndpointHostname == "host-a" {
			sessionA = item.SessionID
		}
	}
	if _, err := store.UpsertAlert(ctx, orgID, runtime.Alert{
		DedupKey: "alert-skill-a", ProtectionID: "rule-1", RuleID: "rule-1",
		Severity: "high", Status: runtime.AlertOpen, Count: 1,
		FirstSeen: t0, LastSeen: t0,
		Scope: runtime.AlertScope{EndpointID: endpointA.ID, SessionID: "sess-a", RuntimeSessionID: sessionA},
	}); err != nil {
		t.Fatalf("UpsertAlert: %v", err)
	}
	afterAlert, err := store.ListSkillRuntimeInvocations(ctx, orgID, assetID, 10, 0)
	if err != nil {
		t.Fatalf("ListSkillRuntimeInvocations after alert: %v", err)
	}
	for _, item := range afterAlert.Items {
		if item.SessionID == sessionA && item.AlertCount != 1 {
			t.Fatalf("会话告警数=%d，期望 1", item.AlertCount)
		}
	}

	// A missing or non-Skill asset is not a wildcard match.
	if _, err := store.ListSkillRuntimeInvocations(ctx, orgID, "00000000-0000-4000-8000-000000000000", 10, 0); err != runtime.ErrNotFound {
		t.Fatalf("缺失资产 err=%v，期望 ErrNotFound", err)
	}
}

func TestAlertRelatedSkillsLinkage(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000011"
	bootstrapOrg(ctx, t, store, orgID, "org-alert-skills", "admin")

	endpointA, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-alert-a", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint A: %v", err)
	}
	endpointB, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-alert-b", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint B: %v", err)
	}

	updateConfigID := seedObservedSkill(t, store, orgID, endpointA.ID, "", "update-config", "claude-code", "/skills/update-config")
	// Same-name asset only on another endpoint must not match.
	seedObservedSkill(t, store, orgID, endpointB.ID, "", "remote-only", "claude-code", "/skills/remote-only")
	// Two same-name assets on the alert endpoint make the match ambiguous.
	seedObservedSkill(t, store, orgID, endpointA.ID, "", "dup-skill", "claude-code", "/skills/dup-a")
	seedObservedSkill(t, store, orgID, endpointA.ID, "", "dup-skill", "claude-code", "/skills/dup-b")

	t0 := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	events := []runtime.Event{
		skillPreToolUseEvent(t, endpointA.ID, "sess-alert", "e1", "tool-1", "update-config", "claude-code", 1, t0),
		skillPreToolUseEvent(t, endpointA.ID, "sess-alert", "e2", "tool-2", "update-config", "claude-code", 2, t0.Add(time.Minute)),
		skillPreToolUseEvent(t, endpointA.ID, "sess-alert", "e3", "tool-3", "remote-only", "claude-code", 3, t0.Add(2*time.Minute)),
		skillPreToolUseEvent(t, endpointA.ID, "sess-alert", "e4", "tool-4", "dup-skill", "claude-code", 4, t0.Add(3*time.Minute)),
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != len(events) {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	sessions, _, err := store.ListSessions(ctx, orgID, "", 10, runtime.SessionFilter{})
	if err != nil || len(sessions) != 1 {
		t.Fatalf("ListSessions sessions=%d err=%v", len(sessions), err)
	}
	session := sessions[0]

	alert, err := store.UpsertAlert(ctx, orgID, runtime.Alert{
		DedupKey: "alert-related-skills", ProtectionID: "rule-x", RuleID: "rule-x",
		Severity: "high", Status: runtime.AlertOpen, Count: 1,
		FirstSeen: t0, LastSeen: t0,
		Scope: runtime.AlertScope{
			EndpointID: endpointA.ID, SessionID: "sess-alert", RuntimeSessionID: session.ID,
		},
	})
	if err != nil {
		t.Fatalf("UpsertAlert: %v", err)
	}
	related, err := store.ListAlertRelatedSkills(ctx, orgID, alert.ID, 20)
	if err != nil {
		t.Fatalf("ListAlertRelatedSkills: %v", err)
	}
	if related.SessionID != session.ID {
		t.Fatalf("session_id=%q，期望内部会话 %q", related.SessionID, session.ID)
	}
	if len(related.Matched) != 3 {
		t.Fatalf("matched=%d，期望 update-config 1 + dup-skill 2: %+v", len(related.Matched), related.Matched)
	}
	var sawUpdateConfig, sawRemoteOnly bool
	ambiguous := 0
	for _, item := range related.Matched {
		switch item.Name {
		case "update-config":
			sawUpdateConfig = true
			if item.AssetID != updateConfigID || item.Ambiguous || item.EndpointID != endpointA.ID {
				t.Fatalf("update-config 匹配错误: %+v", item)
			}
			if item.InvocationCount != 2 || item.AlertCount != 1 {
				t.Fatalf("update-config 聚合错误: %+v", item)
			}
			if len(item.Evidence) == 0 {
				t.Fatal("匹配结果缺少证据")
			}
		case "remote-only":
			sawRemoteOnly = true
		case "dup-skill":
			ambiguous++
			if !item.Ambiguous || len(item.Candidates) != 2 {
				t.Fatalf("dup-skill 应标记 ambiguous 并列出 2 个候选: %+v", item)
			}
		}
	}
	if !sawUpdateConfig {
		t.Fatal("缺少 update-config 匹配")
	}
	if sawRemoteOnly {
		t.Fatal("其他终端的同名资产不应计入 matched")
	}
	if ambiguous != 2 {
		t.Fatalf("dup-skill 条目=%d，期望 2", ambiguous)
	}
	if len(related.Unmatched) != 1 || related.Unmatched[0].Name != "remote-only" {
		t.Fatalf("unmatched=%+v，期望 remote-only", related.Unmatched)
	}
	if related.Note == "" {
		t.Fatal("响应缺少因果边界说明")
	}

	// Fallback: no internal session id, only native session + endpoint.
	fallbackAlert, err := store.UpsertAlert(ctx, orgID, runtime.Alert{
		DedupKey: "alert-related-skills-fallback", ProtectionID: "rule-y", RuleID: "rule-y",
		Severity: "medium", Status: runtime.AlertOpen, Count: 1,
		FirstSeen: t0, LastSeen: t0,
		Scope: runtime.AlertScope{EndpointID: endpointA.ID, SessionID: "sess-alert"},
	})
	if err != nil {
		t.Fatalf("UpsertAlert fallback: %v", err)
	}
	fallback, err := store.ListAlertRelatedSkills(ctx, orgID, fallbackAlert.ID, 20)
	if err != nil {
		t.Fatalf("ListAlertRelatedSkills fallback: %v", err)
	}
	if fallback.SessionID != session.ID || len(fallback.Matched) != 3 {
		t.Fatalf("原生会话回退结果=%+v", fallback)
	}

	if _, err := store.ListAlertRelatedSkills(ctx, orgID, "00000000-0000-4000-8000-000000000000", 20); err != runtime.ErrNotFound {
		t.Fatalf("缺失告警 err=%v，期望 ErrNotFound", err)
	}
}

// TestDSHSkillInvocationEvidence 验证产品无关的调用事实：
// attempted + 成功结果合并为一次 loaded；纯 attempted / failed 单独计数，
// 目录发布不产生调用。
func TestDSHSkillInvocationEvidence(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000004"
	bootstrapOrg(ctx, t, store, orgID, "org-dsh-skills", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-dsh-skills", OS: "linux", Architecture: "amd64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	endpointID := endpoint.ID
	assetID := seedObservedSkill(t, store, orgID, endpointID, "", "review", "deepseek-harness", "/skills/review")
	t0 := time.Now().UTC().Add(-time.Hour)

	build := func(eventID, nativeEvent, occurrence, outcome string, seq int64) runtime.Event {
		fields := map[string]any{
			"tool_name": "skill",
			"skill_invocation": map[string]any{
				"schema_version": "axivow.skill-invocation/v1",
				"name":           "review",
				"invocation_kind": "tool",
				"outcome":        outcome,
				"occurrence_id":  occurrence,
			},
		}
		raw, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		return runtime.Event{
			InstallationID: "inst-dsh-skill", EndpointID: endpointID, EventID: eventID,
			Sequence: seq, AgentProduct: "deepseek-harness", Surface: "unknown",
			NativeEventName: nativeEvent, NativeToolID: occurrence,
			NormalizedJSON: raw, ObservedAt: t0.Add(time.Duration(seq) * time.Second),
			NativeSessionID: "sess-dsh-skill", OSUserID: "1000",
			AgentInstanceID: "dsh-1", SessionIDSource: "native",
		}
	}
	events := []runtime.Event{
		build("d1", "tool/call", "occ-loaded", "attempted", 1),
		build("d2", "AxivowToolOutcome", "occ-loaded", "loaded", 2),
		build("d3", "tool/call", "occ-attempted", "attempted", 3),
		build("d4", "AxivowToolOutcome", "occ-failed", "failed", 4),
	}
	// 目录发布：user/message 且 source_kind=skill-catalog，没有 skill_invocation。
	catalogRaw, _ := json.Marshal(map[string]any{
		"prompt": "<available_skills>review</available_skills>", "source_kind": "skill-catalog",
	})
	catalog := runtime.Event{
		InstallationID: "inst-dsh-skill", EndpointID: endpointID, EventID: "d5", Sequence: 5,
		AgentProduct: "deepseek-harness", Surface: "unknown", NativeEventName: "user/message",
		NormalizedJSON: catalogRaw, ObservedAt: t0.Add(5 * time.Second),
		NativeSessionID: "sess-dsh-skill", OSUserID: "1000",
		AgentInstanceID: "dsh-1", SessionIDSource: "native",
	}
	events = append(events, catalog)
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != len(events) {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}

	page, err := store.ListSkillRuntimeInvocations(ctx, orgID, assetID, 10, 0)
	if err != nil {
		t.Fatalf("ListSkillRuntimeInvocations: %v", err)
	}
	if page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("page = %+v", page)
	}
	item := page.Items[0]
	if item.InvocationCount != 1 || item.FailedCount != 1 || item.AttemptedCount != 1 {
		t.Fatalf("counts = loaded:%d failed:%d attempted:%d", item.InvocationCount, item.FailedCount, item.AttemptedCount)
	}
}
