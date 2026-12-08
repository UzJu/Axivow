package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func newProbeTestEndpoint(t *testing.T, store *Store, orgID, hostname string) inventory.Endpoint {
	t.Helper()
	endpoint, err := store.CreateEndpoint(context.Background(), orgID, inventory.Endpoint{
		Hostname: hostname, OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	return endpoint
}

func probeTestEvent(endpoint inventory.Endpoint, eventID string, seq int64, observedAt time.Time) runtime.Event {
	return runtime.Event{
		InstallationID:      "inst-probe",
		EndpointID:          endpoint.ID,
		EventID:             eventID,
		Sequence:            seq,
		AgentProduct:        "",
		ProductVersion:      "",
		AdapterVersion:      "",
		Surface:             "os-probe",
		NativeEventName:     "AxivowOSProbe",
		NativeSchemaVersion: "1",
		NormalizedJSON:      []byte(fmt.Sprintf(`{"kind":"process","seq":%d}`, seq)),
		NativePayload:       []byte(fmt.Sprintf(`{"raw":%d}`, seq)),
		FieldCoverage:       []byte(`[{"field_path":"tool_input","state":"not_observed","reason":"hook 未提供"},{"field_path":"tool_name","state":"observed","reason":""}]`),
		ObservedAt:          observedAt,
	}
}

// Probe evidence must be persisted in the dedicated bounded table and must not
// appear in runtime_events, while endpoint/historical reads keep working.
func TestProbeEventsStoredOutsideRuntimeEvents(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000091"
	bootstrapOrg(ctx, t, store, orgID, "org-probe", "admin")
	endpoint := newProbeTestEndpoint(t, store, orgID, "host-probe")

	probe := probeTestEvent(endpoint, "probe-1", 7, time.Now().UTC())
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{probe}); err != nil || n != 1 {
		t.Fatalf("探针首次摄入 n=%d err=%v", n, err)
	}

	var runtimeEvents, probeRows int
	if err := store.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM runtime_events WHERE organization_id = $1`, orgID).Scan(&runtimeEvents); err != nil {
		t.Fatalf("统计 runtime_events: %v", err)
	}
	if err := store.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM endpoint_probe_events WHERE organization_id = $1`, orgID).Scan(&probeRows); err != nil {
		t.Fatalf("统计 endpoint_probe_events: %v", err)
	}
	if runtimeEvents != 0 {
		t.Fatalf("探针不应写入 runtime_events，实际 %d 条", runtimeEvents)
	}
	if probeRows != 1 {
		t.Fatalf("endpoint_probe_events = %d 条，期望 1", probeRows)
	}

	// 重复上报同一 installation_id + event_id 不重复写入。
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{probe}); err != nil || n != 0 {
		t.Fatalf("探针重复摄入 n=%d err=%v", n, err)
	}
	if err := store.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM endpoint_probe_events WHERE organization_id = $1`, orgID).Scan(&probeRows); err != nil {
		t.Fatalf("重复摄入后统计: %v", err)
	}
	if probeRows != 1 {
		t.Fatalf("重复摄入后 endpoint_probe_events = %d 条，期望 1", probeRows)
	}

	probes, err := store.EndpointEvents(ctx, orgID, endpoint.ID, "AxivowOSProbe", 10)
	if err != nil {
		t.Fatalf("EndpointEvents: %v", err)
	}
	if len(probes) != 1 {
		t.Fatalf("EndpointEvents = %d 条，期望 1: %+v", len(probes), probes)
	}
	got := probes[0]
	if got.EventID != "probe-1" || got.Sequence != 7 || got.Surface != "os-probe" ||
		got.NativeSchemaVersion != "1" || got.NativeEventName != "AxivowOSProbe" {
		t.Fatalf("探针字段回读不符: %+v", got)
	}
	if string(got.Normalized) == "" || string(got.NativePayload) == "" {
		t.Fatalf("探针正文未回读: normalized=%s payload=%s", got.Normalized, got.NativePayload)
	}
	assertFieldCoverage(t, "probe", got.FieldCoverage)
	if got.AssetID != "" || got.AssetLinkSource != runtime.AssetLinkSourceNone {
		t.Fatalf("探针不应带资产关联: asset=%q source=%q", got.AssetID, got.AssetLinkSource)
	}

	// 非探针事件仍走 runtime_events，并按原事件名过滤读取。
	tool := probeTestEvent(endpoint, "tool-1", 8, time.Now().UTC())
	tool.NativeEventName = "PreToolUse"
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{tool}); err != nil || n != 1 {
		t.Fatalf("工具事件摄入 n=%d err=%v", n, err)
	}
	tools, err := store.EndpointEvents(ctx, orgID, endpoint.ID, "PreToolUse", 10)
	if err != nil || len(tools) != 1 || tools[0].EventID != "tool-1" {
		t.Fatalf("PreToolUse 读取 = %+v err=%v", tools, err)
	}
}

// Retention must bound each (endpoint, agent_product) bucket to endpointProbeEventsKeep.
func TestProbeEventsRetentionBounded(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000092"
	bootstrapOrg(ctx, t, store, orgID, "org-probe-retention", "admin")
	endpoint := newProbeTestEndpoint(t, store, orgID, "host-probe-retention")

	total := endpointProbeEventsKeep + 1
	base := time.Now().UTC().Add(-time.Duration(total) * time.Minute)
	events := make([]runtime.Event, 0, total)
	for i := 0; i < total; i++ {
		events = append(events, probeTestEvent(endpoint, fmt.Sprintf("probe-%d", i), int64(i+1), base.Add(time.Duration(i)*time.Minute)))
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != total {
		t.Fatalf("批量探针摄入 n=%d err=%v", n, err)
	}

	var rows int
	if err := store.pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM endpoint_probe_events WHERE organization_id = $1 AND endpoint_id = $2`,
		orgID, endpoint.ID).Scan(&rows); err != nil {
		t.Fatalf("统计探针行数: %v", err)
	}
	if rows != endpointProbeEventsKeep {
		t.Fatalf("探针行数 = %d，期望上限 %d", rows, endpointProbeEventsKeep)
	}

	probes, err := store.EndpointEvents(ctx, orgID, endpoint.ID, "AxivowOSProbe", endpointProbeEventsKeep)
	if err != nil {
		t.Fatalf("EndpointEvents: %v", err)
	}
	if len(probes) != endpointProbeEventsKeep {
		t.Fatalf("EndpointEvents = %d 条，期望 %d", len(probes), endpointProbeEventsKeep)
	}
	if probes[0].EventID != fmt.Sprintf("probe-%d", total-1) {
		t.Fatalf("最新探针 = %q，期望 %q", probes[0].EventID, fmt.Sprintf("probe-%d", total-1))
	}
	if probes[len(probes)-1].EventID != "probe-1" {
		t.Fatalf("最旧保留探针 = %q，期望 probe-1", probes[len(probes)-1].EventID)
	}
}

// Probe reads must stay inside the requesting organization.
func TestProbeEventsTenantIsolation(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgA := "00000000-0000-4000-8000-000000000093"
	orgB := "00000000-0000-4000-8000-000000000094"
	bootstrapOrg(ctx, t, store, orgA, "org-probe-a", "admin-a")
	bootstrapOrg(ctx, t, store, orgB, "org-probe-b", "admin-b")
	endpointA := newProbeTestEndpoint(t, store, orgA, "host-probe-a")

	if n, err := store.IngestEvents(ctx, orgA, []runtime.Event{
		probeTestEvent(endpointA, "probe-a1", 1, time.Now().UTC()),
	}); err != nil || n != 1 {
		t.Fatalf("org A 探针摄入 n=%d err=%v", n, err)
	}

	probes, err := store.EndpointEvents(ctx, orgB, endpointA.ID, "AxivowOSProbe", 10)
	if err != nil {
		t.Fatalf("跨租户读取: %v", err)
	}
	if len(probes) != 0 {
		t.Fatalf("跨租户读取应返回空，实际 %+v", probes)
	}
}
