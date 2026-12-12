package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// The synchronous judge must not load a long session in full; the bounded
// window keeps the newest events in ascending timeline order.
func TestSessionEventsByNativeIsBounded(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000030"
	bootstrapOrg(ctx, t, store, orgID, "org-window", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-window", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	base := runtime.Event{
		InstallationID: "inst-window", EndpointID: endpoint.ID, AgentProduct: "claude-code",
		Surface: "cli", OSUserID: "501", AgentInstanceID: "claude-window",
		NativeSessionID: "sess-window", SessionIDSource: "native", NativeEventName: "PreToolUse",
	}
	events := make([]runtime.Event, 0, 605)
	for i := 0; i < 605; i++ {
		event := base
		event.EventID = fmt.Sprintf("w%03d", i)
		event.Sequence = int64(i + 1)
		event.ObservedAt = t0.Add(time.Duration(i) * time.Second)
		events = append(events, event)
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != len(events) {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	got, err := store.SessionEventsByNative(ctx, orgID, endpoint.ID, "501", "claude-window", "claude-code", "sess-window")
	if err != nil {
		t.Fatalf("SessionEventsByNative: %v", err)
	}
	if len(got) != syncJudgeEventWindow {
		t.Fatalf("window size = %d, want %d", len(got), syncJudgeEventWindow)
	}
	if got[0].EventID != "w005" || got[len(got)-1].EventID != "w604" {
		t.Fatalf("window must hold the newest events: first=%s last=%s", got[0].EventID, got[len(got)-1].EventID)
	}
	for i := 1; i < len(got); i++ {
		if got[i].ObservedAt.Before(got[i-1].ObservedAt) {
			t.Fatalf("window is not in ascending order at %d", i)
		}
	}
}

// Events sharing observed_at and sequence must still order deterministically by
// id so a window boundary never drops or duplicates rows.
func TestSessionEventsRecentBreaksTiesByID(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000031"
	bootstrapOrg(ctx, t, store, orgID, "org-ties", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-ties", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	at := time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)
	base := runtime.Event{
		InstallationID: "inst-ties", EndpointID: endpoint.ID, AgentProduct: "claude-code",
		Surface: "cli", OSUserID: "501", AgentInstanceID: "claude-ties",
		NativeSessionID: "sess-ties", SessionIDSource: "native", NativeEventName: "PreToolUse",
		ObservedAt: at, Sequence: 7,
	}
	events := []runtime.Event{base, base, base}
	events[0].EventID = "tie-a"
	events[1].EventID = "tie-b"
	events[2].EventID = "tie-c"
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != 3 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	sessions, _, err := store.ListSessions(ctx, orgID, "", 10, runtime.SessionFilter{})
	if err != nil || len(sessions) != 1 {
		t.Fatalf("ListSessions err=%v len=%d", err, len(sessions))
	}
	got, err := store.SessionEventsRecent(ctx, orgID, sessions[0].ID, 10)
	if err != nil {
		t.Fatalf("SessionEventsRecent: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("events = %d, want 3", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].StorageID >= got[i].StorageID {
			t.Fatalf("tie-break order not ascending by id: %s >= %s", got[i-1].StorageID, got[i].StorageID)
		}
	}
}
