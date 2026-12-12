package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// TestSessionCoverageGapsAttributesSpoolGaps 验证未绑定会话的 spool 缺口按
// endpoint + os_user + 时间窗归属：机器级缺口对所有用户生效，其他用户的
// 缺口和窗口外的缺口不得混入。
func TestSessionCoverageGapsAttributesSpoolGaps(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000031"
	bootstrapOrg(ctx, t, store, orgID, "org-gap", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-gap", OS: "linux", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	t0 := time.Now().UTC().Add(-time.Hour)
	base := runtime.Event{
		InstallationID: "inst-gap", EndpointID: endpoint.ID, AgentProduct: "claude-code",
		Surface: "cli", OSUserID: "501", AgentInstanceID: "claude-gap",
	}
	event := base
	event.EventID, event.Sequence, event.ObservedAt = "s1-e1", 1, t0
	event.NativeSessionID, event.SessionIDSource, event.NativeEventName = "sess-gap", "native", "UserPromptSubmit"
	event.NormalizedJSON = []byte(`{"prompt":"review"}`)
	gap := func(id, osUser string, at time.Time, reason string) runtime.Event {
		raw := []byte(`{"reason":"` + reason + `"}`)
		return runtime.Event{
			InstallationID: "inst-gap", EndpointID: endpoint.ID, AgentProduct: "axivow-agent",
			Surface: "daemon", OSUserID: osUser, EventID: id, Sequence: 100,
			ObservedAt: at, NativeEventName: "AxivowCoverageGap", NormalizedJSON: raw,
		}
	}
	events := []runtime.Event{
		event,
		gap("gap-machine", "", t0.Add(time.Second), "event_segment_dropped"),
		gap("gap-same-user", "501", t0.Add(time.Second), "spool_write_failed"),
		gap("gap-other-user", "502", t0.Add(time.Second), "event_segment_dropped"),
		gap("gap-informational", "501", t0.Add(time.Second), "user_hook_missing"),
		gap("gap-late", "", t0.Add(10*time.Minute), "event_segment_dropped"),
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != len(events) {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	var sessionID string
	if err := store.pool.QueryRow(ctx, `
SELECT id FROM agent_sessions
WHERE organization_id = $1 AND endpoint_id = $2 AND native_session_id = 'sess-gap'
LIMIT 1`, orgID, endpoint.ID).Scan(&sessionID); err != nil {
		t.Fatalf("查询会话: %v", err)
	}
	gaps, err := store.SessionCoverageGaps(ctx, orgID, sessionID, t0.Add(2*time.Second))
	if err != nil {
		t.Fatalf("SessionCoverageGaps: %v", err)
	}
	got := map[string]bool{}
	for _, item := range gaps {
		got[item.EventID] = true
	}
	for _, want := range []string{"gap-machine", "gap-same-user", "gap-informational"} {
		if !got[want] {
			t.Fatalf("缺少缺口 %s: %+v", want, got)
		}
	}
	for _, deny := range []string{"gap-other-user", "gap-late", "s1-e1"} {
		if got[deny] {
			t.Fatalf("不应返回 %s: %+v", deny, got)
		}
	}
}
