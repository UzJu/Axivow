package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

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
