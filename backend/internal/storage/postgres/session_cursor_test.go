package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// TestSessionEventsCursorStableOrder 验证 (observed_at, sequence, id) 全序：
// 同时间同序号的两条事件必须由主键确定顺序，游标不会漏掉第二条。
func TestSessionEventsCursorStableOrder(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000003"
	bootstrapOrg(ctx, t, store, orgID, "org-cursor", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-cursor", OS: "linux", Architecture: "amd64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	t0 := time.Now().UTC().Add(-time.Hour)
	base := runtime.Event{
		InstallationID: "inst-cursor", EndpointID: endpoint.ID, AgentProduct: "deepseek-harness",
		Surface: "unknown", OSUserID: "1000", AgentInstanceID: "dsh-1",
		NativeSessionID: "sess-cursor", SessionIDSource: "native",
	}
	first := base
	first.EventID, first.Sequence, first.NativeEventName, first.ObservedAt = "cursor-a", 5, "tool/call", t0
	second := base
	second.EventID, second.Sequence, second.NativeEventName, second.ObservedAt = "cursor-b", 5, "tool/result", t0
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{first, second}); err != nil || n != 2 {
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
	for _, event := range events {
		if event.StorageID == "" {
			t.Fatalf("storage id missing on %+v", event)
		}
	}
	if events[0].EventID == events[1].EventID {
		t.Fatalf("unexpected duplicate ids: %+v", events)
	}

	anchor := events[0]
	after, err := store.SessionEventsAfterCursor(ctx, orgID, sessions[0].ID, anchor.ObservedAt, anchor.Sequence, anchor.StorageID, 10)
	if err != nil {
		t.Fatalf("SessionEventsAfterCursor: %v", err)
	}
	if len(after) != 1 || after[0].StorageID != events[1].StorageID {
		t.Fatalf("after = %+v, want only the second event %s", after, events[1].StorageID)
	}

	exists, err := store.SessionCursorAnchorExists(ctx, orgID, sessions[0].ID, anchor.ObservedAt, anchor.Sequence, anchor.StorageID)
	if err != nil || !exists {
		t.Fatalf("anchor exists = %v err = %v", exists, err)
	}
	missing, err := store.SessionCursorAnchorExists(ctx, orgID, sessions[0].ID, anchor.ObservedAt, anchor.Sequence, "00000000-0000-4000-8000-0000000000ff")
	if err != nil || missing {
		t.Fatalf("missing anchor exists = %v err = %v", missing, err)
	}
	if _, err := store.SessionCursorAnchorExists(ctx, orgID, sessions[0].ID, anchor.ObservedAt, anchor.Sequence, "not-a-uuid"); err == nil {
		t.Fatal("invalid uuid must be rejected")
	}
}
