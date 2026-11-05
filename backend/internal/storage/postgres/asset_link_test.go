package postgres

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func TestParseMCPToolName(t *testing.T) {
	cases := []struct {
		name       string
		input      string
		wantServer string
		wantTool   string
		wantOK     bool
	}{
		{"canonical", "mcp__filesystem__read_file", "filesystem", "read_file", true},
		{"tool with separator", "mcp__filesystem__a__b", "filesystem", "a__b", true},
		{"missing tool", "mcp__filesystem", "", "", false},
		{"empty server", "mcp____read_file", "", "", false},
		{"not mcp", "Bash", "", "", false},
		{"empty suffix", "mcp__filesystem__", "", "", false},
	}
	for _, tc := range cases {
		server, tool, ok := parseMCPToolName(tc.input)
		if ok != tc.wantOK || server != tc.wantServer || tool != tc.wantTool {
			t.Fatalf("%s: got (%q,%q,%v)，期望 (%q,%q,%v)",
				tc.name, server, tool, ok, tc.wantServer, tc.wantTool, tc.wantOK)
		}
	}
}

func TestPickUniqueIDAndSkillAsset(t *testing.T) {
	if id, status := pickUniqueID(nil); id != "" || status != linkNone {
		t.Fatalf("空候选应为 none: id=%q status=%v", id, status)
	}
	if id, status := pickUniqueID([]string{"a", "a", ""}); id != "a" || status != linkUnique {
		t.Fatalf("重复同一资产应为 unique: id=%q status=%v", id, status)
	}
	if id, status := pickUniqueID([]string{"a", "b"}); id != "" || status != linkAmbiguous {
		t.Fatalf("多资产应为 ambiguous: id=%q status=%v", id, status)
	}

	candidates := []runtime.SkillAssetCandidate{
		{AssetID: "asset-1", Name: "demo"},
		{AssetID: "asset-1", Name: "demo"},
	}
	if id, status := pickUniqueSkillAsset(candidates); id != "asset-1" || status != linkUnique {
		t.Fatalf("同一 Skill 资产重复候选应唯一: id=%q status=%v", id, status)
	}
	candidates = append(candidates, runtime.SkillAssetCandidate{AssetID: "asset-2", Name: "demo"})
	if id, status := pickUniqueSkillAsset(candidates); id != "" || status != linkAmbiguous {
		t.Fatalf("同名多 Skill 资产应歧义: id=%q status=%v", id, status)
	}
}

func TestPickUniqueVersion(t *testing.T) {
	if got := pickUniqueVersion(nil); got != "" {
		t.Fatalf("无版本应为空，得到 %q", got)
	}
	if got := pickUniqueVersion([]string{"", "v1", "v1"}); got != "v1" {
		t.Fatalf("唯一版本应返回 v1，得到 %q", got)
	}
	if got := pickUniqueVersion([]string{"v1", "v2"}); got != "" {
		t.Fatalf("多版本应留空，得到 %q", got)
	}
}

func TestParseEventToolFields(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{
		"tool_name":  "Skill",
		"tool_input": map[string]any{"skill": "demo"},
	})
	fields, ok := parseEventToolFields(raw)
	if !ok || fields.ToolName != "Skill" || fields.Skill != "demo" {
		t.Fatalf("解析 Skill 字段失败: %+v ok=%v", fields, ok)
	}
	if _, ok := parseEventToolFields(nil); ok {
		t.Fatal("空字段不应解析成功")
	}
	if _, ok := parseEventToolFields([]byte("{")); ok {
		t.Fatal("非法 JSON 不应解析成功")
	}
	raw, _ = json.Marshal(map[string]any{"tool_name": "Bash", "tool_input": "not-an-object"})
	fields, ok = parseEventToolFields(raw)
	if !ok || fields.ToolName != "Bash" || fields.Skill != "" {
		t.Fatalf("非对象 tool_input 应只保留工具名: %+v ok=%v", fields, ok)
	}
}

func TestDecisionTargetEventID(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"action": "denied", "target_event_id": "event-1"})
	if got := decisionTargetEventID(raw); got != "event-1" {
		t.Fatalf("target_event_id = %q", got)
	}
	if got := decisionTargetEventID([]byte("{")); got != "" {
		t.Fatalf("非法 JSON 应为空，得到 %q", got)
	}
}

// TestIngestLinksSkillEvent verifies the backend resolution path: exact Skill
// name, same endpoint observation, unique product, unique version.
func TestIngestLinksSkillEvent(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	assetID := seedObservedSkill(t, store, orgID, endpoint.ID, "", "demo-skill", "claude-code", "/skills/demo")
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	ev := skillPreToolUseEvent(t, endpoint.ID, "sess-link", "e1", "tool-1", "demo-skill", "claude-code", 1, t0)
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{ev}); err != nil || n != 1 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	events, err := store.EndpointEvents(ctx, orgID, endpoint.ID, "PreToolUse", 10)
	if err != nil || len(events) != 1 {
		t.Fatalf("EndpointEvents len=%d err=%v", len(events), err)
	}
	got := events[0]
	if got.AssetID != assetID || got.AssetLinkSource != runtime.AssetLinkSourceBackend {
		t.Fatalf("asset link = (%q,%q)，期望 (%q,backend)", got.AssetID, got.AssetLinkSource, assetID)
	}
	if got.AssetVersionID == "" {
		t.Fatal("唯一版本应写入 asset_version_id")
	}
}

// seedNamedSkillAsset creates one Skill asset with an explicit id, so a second
// same-name asset can exist on the same endpoint (the shared test helper only
// returns the first match).
func seedNamedSkillAsset(t *testing.T, store *Store, orgID, endpointID, assetID, name, product, sourcePath string) string {
	t.Helper()
	if err := store.UpsertAssetObservation(context.Background(), orgID,
		inventory.Asset{ID: assetID, AssetType: inventory.AssetTypeSkill, Name: name, AgentProduct: product, Observed: true},
		inventory.AssetVersion{Version: "1.0.0", ContentHash: "hash-" + name + "-" + sourcePath},
		inventory.EndpointAssetObservation{
			EndpointID: endpointID, AgentProduct: product, SourceScope: "skill",
			SourceKey: sourcePath, SourcePath: sourcePath,
			PermissionState: "observed", State: "observed",
		}); err != nil {
		t.Fatalf("UpsertAssetObservation(%s): %v", sourcePath, err)
	}
	return assetID
}

// TestIngestAmbiguousSkillLink verifies that same-name assets are never chosen
// arbitrarily and that no asset id is stored.
func TestIngestAmbiguousSkillLink(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	seedObservedSkill(t, store, orgID, endpoint.ID, "", "shared-skill", "claude-code", "/skills/a")
	seedNamedSkillAsset(t, store, orgID, endpoint.ID, "00000000-0000-4000-8000-000000000401", "shared-skill", "claude-code", "/skills/b")
	ev := skillPreToolUseEvent(t, endpoint.ID, "sess-amb", "e1", "tool-1", "shared-skill", "claude-code", 1, time.Now().UTC())
	if _, err := store.IngestEvents(ctx, orgID, []runtime.Event{ev}); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	events, err := store.EndpointEvents(ctx, orgID, endpoint.ID, "PreToolUse", 10)
	if err != nil || len(events) != 1 {
		t.Fatalf("EndpointEvents len=%d err=%v", len(events), err)
	}
	if events[0].AssetID != "" || events[0].AssetLinkSource != runtime.AssetLinkSourceAmbiguous {
		t.Fatalf("歧义事件 = (%q,%q)，期望 (空,ambiguous)", events[0].AssetID, events[0].AssetLinkSource)
	}
}

// TestIngestRejectsCrossOrgAgentAsset verifies that an Agent-reported id outside
// the organization is not trusted and falls back to backend resolution.
func TestIngestRejectsCrossOrgAgentAsset(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	ev := runtime.Event{
		InstallationID: "inst-cross", EndpointID: endpoint.ID, EventID: "e1", Sequence: 1,
		AgentProduct: "claude-code", Surface: "cli", NativeEventName: "UserPromptSubmit",
		ObservedAt:      time.Now().UTC(),
		AssetID:         "00000000-0000-4000-8000-000000009999",
		AssetLinkSource: runtime.AssetLinkSourceAgent,
	}
	if _, err := store.IngestEvents(ctx, orgID, []runtime.Event{ev}); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	events, err := store.EndpointEvents(ctx, orgID, endpoint.ID, "UserPromptSubmit", 10)
	if err != nil || len(events) != 1 {
		t.Fatalf("EndpointEvents len=%d err=%v", len(events), err)
	}
	if events[0].AssetID != "" || events[0].AssetLinkSource != runtime.AssetLinkSourceNone {
		t.Fatalf("跨组织资产不应采用: (%q,%q)", events[0].AssetID, events[0].AssetLinkSource)
	}
}

// TestIngestLinksMCPToolEvent verifies mcp__server__tool resolution against the
// mcp_tool asset observed on the endpoint.
func TestIngestLinksMCPToolEvent(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	assetID := "00000000-0000-4000-8000-000000000301"
	asset := inventory.Asset{ID: assetID, AssetType: inventory.AssetTypeMCPTool, Name: "filesystem/read_file", AgentProduct: "claude-code", Observed: true}
	if err := store.UpsertAssetObservation(ctx, orgID, asset,
		inventory.AssetVersion{Version: "1.0.0", ContentHash: "hash-mcp-tool"},
		inventory.EndpointAssetObservation{
			EndpointID: endpoint.ID, AgentProduct: "claude-code", SourceScope: "mcp_tool",
			SourceKey: "filesystem/read_file", SourcePath: "filesystem/read_file",
			PermissionState: "observed", State: "observed",
		}); err != nil {
		t.Fatalf("UpsertAssetObservation: %v", err)
	}
	normalized, _ := json.Marshal(map[string]any{
		"tool_name":  "mcp__filesystem__read_file",
		"tool_input": map[string]any{"path": "/tmp/x"},
	})
	ev := runtime.Event{
		InstallationID: "inst-mcp", EndpointID: endpoint.ID, EventID: "e1", Sequence: 1,
		AgentProduct: "claude-code", Surface: "cli", NativeEventName: "PreToolUse",
		NormalizedJSON: normalized, ObservedAt: time.Now().UTC(),
	}
	if _, err := store.IngestEvents(ctx, orgID, []runtime.Event{ev}); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	events, err := store.EndpointEvents(ctx, orgID, endpoint.ID, "PreToolUse", 10)
	if err != nil || len(events) != 1 {
		t.Fatalf("EndpointEvents len=%d err=%v", len(events), err)
	}
	if events[0].AssetID != assetID || events[0].AssetLinkSource != runtime.AssetLinkSourceBackend {
		t.Fatalf("MCP 资产关联 = (%q,%q)，期望 (%q,backend)", events[0].AssetID, events[0].AssetLinkSource, assetID)
	}
}

func decisionForTarget(endpointID, eventID string, sequence int64, targetEventID, sessionID string, at time.Time) runtime.Event {
	normalized, _ := json.Marshal(map[string]any{
		"action":           "denied",
		"rule_id":          "rule-1",
		"policy_version":   "p-1",
		"execution_status": "enforced",
		"target_event_id":  targetEventID,
	})
	return runtime.Event{
		InstallationID: "inst-skill-linkage", EndpointID: endpointID, EventID: eventID, Sequence: sequence,
		AgentProduct: "claude-code", Surface: "cli", NativeEventName: "AxivowPolicyDecision",
		NormalizedJSON: normalized, ObservedAt: at, NativeSessionID: sessionID,
		OSUserID: "501", AgentInstanceID: "claude-claude-code", SessionIDSource: "native",
	}
}

// TestAlertInheritsAssetLinkFromTargetEvent verifies alerts inherit the target
// observation's asset and keep it on later hits.
func TestAlertInheritsAssetLinkFromTargetEvent(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	assetID := seedObservedSkill(t, store, orgID, endpoint.ID, "", "demo-skill", "claude-code", "/skills/demo")
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	skill := skillPreToolUseEvent(t, endpoint.ID, "sess-alert", "e1", "tool-1", "demo-skill", "claude-code", 1, t0)
	decision := decisionForTarget(endpoint.ID, "e2", 2, "e1", "sess-alert", t0.Add(time.Second))
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{skill, decision}); err != nil || n != 2 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	page, err := store.ListAlerts(ctx, orgID, runtime.AlertFilter{})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("ListAlerts len=%d err=%v", len(page.Items), err)
	}
	alert := page.Items[0]
	if alert.AssetID != assetID || alert.AssetLinkSource != runtime.AssetLinkSourceBackend {
		t.Fatalf("告警资产关联 = (%q,%q)，期望 (%q,backend)", alert.AssetID, alert.AssetLinkSource, assetID)
	}
	if alert.AssetVersionID == "" {
		t.Fatal("告警应继承唯一版本")
	}
}

func dlpPromptEvent(endpointID, sessionID, eventID string, sequence int64, at time.Time, extra map[string]any) runtime.Event {
	fields := map[string]any{}
	for key, value := range extra {
		fields[key] = value
	}
	fields["prompt"] = "mail alice@example.com"
	fields["_axivow_dlp"] = map[string]any{
		"categories": []any{"email"},
		"detections": []any{map[string]any{"category": "email", "field": "prompt", "count": 1}},
		"scrubbed":   true,
		"applied":    false,
	}
	normalized, _ := json.Marshal(fields)
	return runtime.Event{
		InstallationID: "inst-skill-linkage", EndpointID: endpointID, EventID: eventID, Sequence: sequence,
		AgentProduct: "claude-code", Surface: "cli", NativeEventName: "UserPromptSubmit",
		NormalizedJSON: normalized, ObservedAt: at, NativeSessionID: sessionID,
		OSUserID: "501", AgentInstanceID: "claude-claude-code", SessionIDSource: "native",
	}
}

// TestInferredAssetRisksFromSession verifies the read-time inference path: a
// Skill invocation links a session, then alerts and DLP events in that session
// are attributed to the asset as inferred sources.
func TestInferredAssetRisksFromSession(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	assetID := seedObservedSkill(t, store, orgID, endpoint.ID, "", "demo-skill", "claude-code", "/skills/demo")
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	skill := skillPreToolUseEvent(t, endpoint.ID, "sess-infer", "e1", "tool-1", "demo-skill", "claude-code", 1, t0)
	// Alert without target event: no direct asset link, only the session.
	unlinked := decisionForTarget(endpoint.ID, "e2", 2, "", "sess-infer", t0.Add(time.Minute))
	dlp := dlpPromptEvent(endpoint.ID, "sess-infer", "e3", 3, t0.Add(2*time.Minute), nil)
	if _, err := store.IngestEvents(ctx, orgID, []runtime.Event{skill, unlinked, dlp}); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	risks, err := store.ListInferredAssetRisks(ctx, orgID, []string{assetID})
	if err != nil {
		t.Fatalf("ListInferredAssetRisks: %v", err)
	}
	summaries := risks[assetID]
	bySource := map[inventory.RiskSource]inventory.AssetRiskSourceSummary{}
	for _, summary := range summaries {
		bySource[summary.Source] = summary
	}
	alertSummary, ok := bySource[inventory.RiskSourceRuntimeAlerts]
	if !ok || alertSummary.AlertCount != 1 || !alertSummary.Inferred || alertSummary.LinkBasis != inventory.RiskLinkSessionEndpoint {
		t.Fatalf("推断告警来源 = %+v ok=%v", alertSummary, ok)
	}
	if alertSummary.RiskLevel != inventory.RiskLevelHigh {
		t.Fatalf("告警等级 = %q，期望 high", alertSummary.RiskLevel)
	}
	sensitive, ok := bySource[inventory.RiskSourceSensitive]
	if !ok || sensitive.EventCount != 1 || !sensitive.Inferred || sensitive.RiskLevel != inventory.RiskLevelInfo {
		t.Fatalf("推断敏感来源 = %+v ok=%v", sensitive, ok)
	}
}

// TestInferredAmbiguousSkillReturnsLimitation verifies ambiguous same-name
// assets are not attributed and the reason is reported.
func TestInferredAmbiguousSkillReturnsLimitation(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	first := seedObservedSkill(t, store, orgID, endpoint.ID, "", "shared-skill", "claude-code", "/skills/a")
	second := seedNamedSkillAsset(t, store, orgID, endpoint.ID, "00000000-0000-4000-8000-000000000402", "shared-skill", "claude-code", "/skills/b")
	ev := skillPreToolUseEvent(t, endpoint.ID, "sess-amb", "e1", "tool-1", "shared-skill", "claude-code", 1, time.Now().UTC())
	if _, err := store.IngestEvents(ctx, orgID, []runtime.Event{ev}); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	risks, err := store.ListInferredAssetRisks(ctx, orgID, []string{first, second})
	if err != nil {
		t.Fatalf("ListInferredAssetRisks: %v", err)
	}
	for _, assetID := range []string{first, second} {
		summaries := risks[assetID]
		if len(summaries) == 0 {
			t.Fatalf("资产 %s 应返回限制说明", assetID)
		}
		for _, summary := range summaries {
			if summary.RiskLevel != inventory.RiskLevelUnknown || summary.AlertCount != 0 || summary.EventCount != 0 {
				t.Fatalf("歧义资产不应带证据: %+v", summary)
			}
			if len(summary.Limitations) == 0 {
				t.Fatalf("歧义资产应说明未归属原因: %+v", summary)
			}
		}
	}
}

// TestSensitiveEventAssetProjection verifies the read-only asset/tool
// projection and that other tool_input content is never exposed.
func TestSensitiveEventAssetProjection(t *testing.T) {
	store, ctx, orgID, endpoint := alertTestSetup(t)
	assetID := seedObservedSkill(t, store, orgID, endpoint.ID, "", "demo-skill", "claude-code", "/skills/demo")
	ev := dlpPromptEvent(endpoint.ID, "sess-dlp", "e1", 1, time.Now().UTC(), map[string]any{
		"tool_name":  "Skill",
		"tool_input": map[string]any{"skill": "demo-skill", "arguments": map[string]any{"token": "should-not-leak"}},
	})
	if _, err := store.IngestEvents(ctx, orgID, []runtime.Event{ev}); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	page, err := store.ListSensitiveEvents(ctx, orgID, runtime.SensitiveEventFilter{})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("ListSensitiveEvents len=%d err=%v", len(page.Items), err)
	}
	item := page.Items[0]
	if item.AssetID != assetID || item.ToolName != "Skill" || item.ToolInputSkill != "demo-skill" {
		t.Fatalf("敏感事件投影 = (asset=%q tool=%q skill=%q)", item.AssetID, item.ToolName, item.ToolInputSkill)
	}
	encoded, err := json.Marshal(item)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(encoded), "should-not-leak") || strings.Contains(string(encoded), "arguments") {
		t.Fatalf("敏感事件不应投影其他 tool_input 内容: %s", encoded)
	}
}
