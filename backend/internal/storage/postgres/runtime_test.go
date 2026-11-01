package postgres

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// assertFieldCoverage decodes the stored coverage JSON (jsonb reorders object
// keys) and checks the values round-tripped unchanged.
func assertFieldCoverage(t *testing.T, label string, raw json.RawMessage) {
	t.Helper()
	var entries []struct {
		FieldPath string `json:"field_path"`
		State     string `json:"state"`
		Reason    string `json:"reason"`
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatalf("%s: 解析 field_coverage: %v (raw=%s)", label, err, raw)
	}
	if len(entries) != 2 {
		t.Fatalf("%s: field_coverage 条数 = %d，期望 2 (raw=%s)", label, len(entries), raw)
	}
	if entries[0].FieldPath != "tool_input" || entries[0].State != "not_observed" || entries[0].Reason != "hook 未提供" {
		t.Fatalf("%s: entries[0] = %+v", label, entries[0])
	}
	if entries[1].FieldPath != "tool_name" || entries[1].State != "observed" || entries[1].Reason != "" {
		t.Fatalf("%s: entries[1] = %+v", label, entries[1])
	}
}

func TestSessionRunsCreatedSupersededAndClosed(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000002"
	bootstrapOrg(ctx, t, store, orgID, "org-runs", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-runs", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := runtime.Event{
		InstallationID: "inst-runs", EndpointID: endpoint.ID, AgentProduct: "claude-code",
		Surface: "cli", OSUserID: "501", AgentInstanceID: "claude-abc",
		NativeSessionID: "sess-runs", SessionIDSource: "native",
	}
	t0 := time.Now().UTC()
	start := base
	start.EventID, start.Sequence, start.NativeEventName, start.SessionRunID, start.ObservedAt = "e1", 1, "SessionStart", "run-1", t0
	compact := base
	compact.EventID, compact.Sequence, compact.NativeEventName, compact.SessionRunID, compact.ObservedAt = "e2", 2, "PreCompact", "run-2", t0.Add(time.Minute)
	end := base
	end.EventID, end.Sequence, end.NativeEventName, end.SessionRunID, end.ObservedAt = "e3", 3, "SessionEnd", "run-2", t0.Add(2*time.Minute)
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{start, compact, end}); err != nil || n != 3 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	sessions, _, err := store.ListSessions(ctx, orgID, "", 10, runtime.SessionFilter{})
	if err != nil || len(sessions) != 1 {
		t.Fatalf("ListSessions sessions=%d err=%v", len(sessions), err)
	}
	runs, err := store.SessionRuns(ctx, orgID, sessions[0].ID)
	if err != nil {
		t.Fatalf("SessionRuns: %v", err)
	}
	if len(runs) != 2 {
		t.Fatalf("runs = %+v，期望 2 条", runs)
	}
	if runs[0].RunID != "run-1" || runs[0].Status != "superseded" || runs[0].EndedAt == nil {
		t.Fatalf("run-1 = %+v，期望 superseded 且有结束时间", runs[0])
	}
	if runs[1].RunID != "run-2" || runs[1].Status != "ended" || runs[1].EndedAt == nil {
		t.Fatalf("run-2 = %+v，期望 ended 且有结束时间", runs[1])
	}
}

func TestRuntimeEventDeduplication(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}

	ev := runtime.Event{
		InstallationID:  "inst-1",
		EndpointID:      endpoint.ID,
		EventID:         "evt-1",
		Sequence:        1,
		AgentProduct:    "claude-code",
		Surface:         "cli",
		NativeEventName: "PreToolUse",
		NativeAgentID:   "agent-1",
		NativeToolID:    "tool-1",
		ObservedAt:      time.Now().UTC(),
	}

	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{ev}); err != nil || n != 1 {
		t.Fatalf("首次摄入应写入 1 条，得到 n=%d err=%v", n, err)
	}
	// 重复事件（同 installation_id + event_id）不重复写入。
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{ev}); err != nil || n != 0 {
		t.Fatalf("重复摄入应写入 0 条，得到 n=%d err=%v", n, err)
	}
	// 不同事件正常写入，并显式清空原生 ID：覆盖“空值写 NULL + COALESCE
	// 回读为空串”的路径；不能沿用 ev 的 agent-1/tool-1。
	ev2 := ev
	ev2.EventID = "evt-2"
	ev2.Sequence = 2
	ev2.NativeAgentID = ""
	ev2.NativeToolID = ""
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{ev2}); err != nil || n != 1 {
		t.Fatalf("新事件应写入 1 条，得到 n=%d err=%v", n, err)
	}

	probe := ev
	probe.EventID, probe.Sequence, probe.NativeEventName = "probe-1", 3, "AxivowOSProbe"
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{probe}); err != nil || n != 1 {
		t.Fatalf("写入进程探针事件: n=%d err=%v", n, err)
	}
	probes, err := store.EndpointEvents(ctx, orgID, endpoint.ID, "AxivowOSProbe", 10)
	if err != nil {
		t.Fatalf("EndpointEvents: %v", err)
	}
	if len(probes) != 1 || probes[0].NativeEventName != "AxivowOSProbe" {
		t.Fatalf("EndpointEvents = %+v", probes)
	}

	// 原生 ID 必须写入并在回读时保留；缺失值回读为空串而不是报错。
	tools, err := store.EndpointEvents(ctx, orgID, endpoint.ID, "PreToolUse", 10)
	if err != nil {
		t.Fatalf("EndpointEvents(PreToolUse): %v", err)
	}
	if len(tools) != 2 {
		t.Fatalf("PreToolUse 事件数 = %d，期望 2: %+v", len(tools), tools)
	}
	var withIDs, withoutIDs *runtime.StoredEvent
	for i := range tools {
		switch tools[i].EventID {
		case "evt-1":
			withIDs = &tools[i]
		case "evt-2":
			withoutIDs = &tools[i]
		}
	}
	if withIDs == nil || withIDs.NativeAgentID != "agent-1" || withIDs.NativeToolID != "tool-1" {
		t.Fatalf("原生 ID 回读 = %+v", withIDs)
	}
	if withoutIDs == nil || withoutIDs.NativeAgentID != "" || withoutIDs.NativeToolID != "" {
		t.Fatalf("缺失原生 ID 应回读为空串: %+v", withoutIDs)
	}
}

func TestRuntimeEventProductContextRoundTrip(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000003"
	bootstrapOrg(ctx, t, store, orgID, "org-product-context", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-product", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	ev := runtime.Event{
		InstallationID:      "inst-product",
		EndpointID:          endpoint.ID,
		EventID:             "ctx-1",
		Sequence:            1,
		AgentProduct:        "codex",
		ProductVersion:      "0.9.0",
		AdapterVersion:      "0.1.0",
		Surface:             "cli",
		NativeEventName:     "PreToolUse",
		NativeSchemaVersion: "hooks/v1",
		NativeSessionID:     "sess-product",
		SessionIDSource:     "native",
		SessionRunID:        "run-1",
		NativeToolID:        "toolu_1",
		NativeAgentID:       "agent-1",
		FieldCoverage: []byte(`[{"field_path":"tool_input","state":"not_observed","reason":"hook 未提供"},` +
			`{"field_path":"tool_name","state":"observed","reason":""}]`),
		ObservedAt: time.Now().UTC(),
	}
	ev2 := ev
	ev2.EventID, ev2.Sequence, ev2.NativeEventName = "ctx-2", 2, "PostToolUse"
	// 未上报覆盖时列保持 NULL，旧行/低版本 adapter 不应被强制补值。
	ev2.FieldCoverage = nil
	ev2.ObservedAt = ev.ObservedAt.Add(time.Second)
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{ev, ev2}); err != nil || n != 2 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	sessions, _, err := store.ListSessions(ctx, orgID, "", 10, runtime.SessionFilter{})
	if err != nil || len(sessions) != 1 {
		t.Fatalf("ListSessions sessions=%d err=%v", len(sessions), err)
	}
	events, err := store.SessionEvents(ctx, orgID, sessions[0].ID)
	if err != nil || len(events) != 2 {
		t.Fatalf("SessionEvents events=%d err=%v", len(events), err)
	}
	got := events[0]
	if got.ProductVersion != "0.9.0" || got.AdapterVersion != "0.1.0" ||
		got.NativeToolID != "toolu_1" || got.NativeAgentID != "agent-1" ||
		got.SessionRunID != "run-1" || got.NativeSchemaVersion != "hooks/v1" {
		t.Fatalf("product context 未完整回读: %+v", got)
	}
	assertFieldCoverage(t, "SessionEvents", got.FieldCoverage)
	if events[1].FieldCoverage != nil {
		t.Fatalf("未上报覆盖时应为空，得到 %s", events[1].FieldCoverage)
	}
	single, err := store.SessionEvent(ctx, orgID, sessions[0].ID, "ctx-1")
	if err != nil || single.NativeToolID != "toolu_1" {
		t.Fatalf("SessionEvent = %+v err=%v", single, err)
	}
	assertFieldCoverage(t, "SessionEvent", single.FieldCoverage)
	after, err := store.SessionEventsAfter(ctx, orgID, sessions[0].ID, time.Time{}, 0, 10)
	if err != nil || len(after) != 2 {
		t.Fatalf("SessionEventsAfter events=%d err=%v", len(after), err)
	}
	assertFieldCoverage(t, "SessionEventsAfter", after[0].FieldCoverage)
	none, err := store.SessionEventsAfter(ctx, orgID, sessions[0].ID, ev2.ObservedAt, ev2.Sequence, 10)
	if err != nil || len(none) != 0 {
		t.Fatalf("游标之后不应再有事件: n=%d err=%v", len(none), err)
	}
}

func TestSessionTreeGroupsAndCapsSessions(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000004"
	bootstrapOrg(ctx, t, store, orgID, "org-session-tree", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-tree", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	t0 := time.Now().UTC()
	events := []runtime.Event{
		{InstallationID: "inst-tree", EndpointID: endpoint.ID, EventID: "tree-1", Sequence: 1,
			AgentProduct: "claude-code", Surface: "cli", NativeEventName: "SessionStart",
			NativeSessionID: "sess-a1", SessionIDSource: "native", OSUserID: "501",
			AgentInstanceID: "claude-a", ObservedAt: t0},
		{InstallationID: "inst-tree", EndpointID: endpoint.ID, EventID: "tree-2", Sequence: 2,
			AgentProduct: "claude-code", Surface: "cli", NativeEventName: "SessionStart",
			NativeSessionID: "sess-a2", SessionIDSource: "native", OSUserID: "501",
			AgentInstanceID: "claude-a", ObservedAt: t0.Add(time.Minute)},
		{InstallationID: "inst-tree", EndpointID: endpoint.ID, EventID: "tree-3", Sequence: 3,
			AgentProduct: "claude-code", Surface: "cli", NativeEventName: "SessionStart",
			NativeSessionID: "sess-a3", SessionIDSource: "native", OSUserID: "501",
			AgentInstanceID: "claude-a", ObservedAt: t0.Add(2 * time.Minute)},
		{InstallationID: "inst-tree", EndpointID: endpoint.ID, EventID: "tree-4", Sequence: 4,
			AgentProduct: "codex", Surface: "cli", NativeEventName: "SessionStart",
			NativeSessionID: "sess-b1", SessionIDSource: "native", OSUserID: "501",
			AgentInstanceID: "codex-b", ObservedAt: t0.Add(3 * time.Minute)},
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != 4 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}

	tree, err := store.SessionTree(ctx, orgID, 2)
	if err != nil {
		t.Fatalf("SessionTree: %v", err)
	}
	if tree.TotalSessions != 4 || tree.ActiveSessions != 4 {
		t.Fatalf("tree totals = %+v", tree)
	}
	if len(tree.Endpoints) != 1 || tree.Endpoints[0].Hostname != "host-tree" {
		t.Fatalf("endpoints = %+v", tree.Endpoints)
	}
	ep := tree.Endpoints[0]
	if ep.SessionCount != 4 || len(ep.Users) != 1 {
		t.Fatalf("endpoint = %+v", ep)
	}
	if len(ep.Users[0].Agents) != 2 {
		t.Fatalf("agents = %+v", ep.Users[0].Agents)
	}
	var claude, codex *runtime.SessionTreeAgent
	for i := range ep.Users[0].Agents {
		agent := &ep.Users[0].Agents[i]
		switch agent.AgentProduct {
		case "claude-code":
			claude = agent
		case "codex":
			codex = agent
		}
	}
	if claude == nil || claude.SessionCount != 3 || len(claude.Sessions) != 2 {
		t.Fatalf("claude agent 未按 perInstanceLimit 截断: %+v", claude)
	}
	if codex == nil || codex.SessionCount != 1 || len(codex.Sessions) != 1 {
		t.Fatalf("codex agent = %+v", codex)
	}
}
