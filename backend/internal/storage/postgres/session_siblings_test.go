package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func ingestSiblingEvent(t *testing.T, store *Store, orgID string, event runtime.Event) {
	t.Helper()
	if n, err := store.IngestEvents(context.Background(), orgID, []runtime.Event{event}); err != nil || n != 1 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
}

func findSessionByInstance(t *testing.T, sessions []runtime.Session, instanceID string) runtime.Session {
	t.Helper()
	for _, session := range sessions {
		if session.AgentInstanceID == instanceID {
			return session
		}
	}
	t.Fatalf("未找到 agent_instance_id=%s 的会话: %+v", instanceID, sessions)
	return runtime.Session{}
}

func TestSessionSiblingsGroupsNativeSessionFragments(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000a1"
	bootstrapOrg(ctx, t, store, orgID, "org-siblings", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-siblings", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := runtime.Event{
		InstallationID: "inst-siblings", EndpointID: endpoint.ID, AgentProduct: "claude-code",
		Surface: "cli", NativeSessionID: "native-siblings", SessionIDSource: "native",
	}
	t0 := time.Now().UTC()
	hook := base
	hook.OSUserID, hook.AgentInstanceID = "501", "claude-hook"
	hook.EventID, hook.Sequence, hook.NativeEventName, hook.ObservedAt = "hook-1", 1, "UserPromptSubmit", t0
	mods := base
	mods.OSUserID, mods.AgentInstanceID = "0", "claude-mods"
	mods.EventID, mods.Sequence, mods.NativeEventName, mods.ObservedAt = "mods-1", 1, "ModsPromptSubmit", t0.Add(time.Second)
	other := base
	other.OSUserID, other.AgentInstanceID = "501", "claude-other"
	other.EventID, other.Sequence, other.NativeEventName, other.ObservedAt = "other-1", 1, "SessionStart", t0.Add(2*time.Second)
	synthetic := base
	synthetic.OSUserID, synthetic.AgentInstanceID, synthetic.SessionIDSource = "501", "claude-synthetic", "synthetic"
	synthetic.EventID, synthetic.Sequence, synthetic.NativeEventName, synthetic.ObservedAt = "syn-1", 1, "SessionStart", t0.Add(3*time.Second)
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{hook, mods, other, synthetic}); err != nil || n != 4 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}

	sessions, _, err := store.ListSessions(ctx, orgID, "", 20, runtime.SessionFilter{})
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	hookSession := findSessionByInstance(t, sessions, "claude-hook")

	siblings, err := store.SessionSiblings(ctx, orgID, hookSession.ID)
	if err != nil {
		t.Fatalf("SessionSiblings: %v", err)
	}
	if len(siblings) != 3 {
		t.Fatalf("siblings = %d, want 3 (hook/mods/other, no synthetic): %+v", len(siblings), siblings)
	}
	seen := map[string]bool{}
	for _, session := range siblings {
		if session.SessionIDSource == "synthetic" {
			t.Fatalf("synthetic session must never be merged: %+v", session)
		}
		seen[session.AgentInstanceID] = true
	}
	for _, instance := range []string{"claude-hook", "claude-mods", "claude-other"} {
		if !seen[instance] {
			t.Fatalf("missing fragment %s: %+v", instance, siblings)
		}
	}

	syntheticSession := findSessionByInstance(t, sessions, "claude-synthetic")
	self, err := store.SessionSiblings(ctx, orgID, syntheticSession.ID)
	if err != nil {
		t.Fatalf("SessionSiblings(synthetic): %v", err)
	}
	if len(self) != 1 || self[0].ID != syntheticSession.ID {
		t.Fatalf("synthetic session must resolve to itself: %+v", self)
	}
}

func TestSessionSiblingsStaysInsideOrganization(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgA := "00000000-0000-4000-8000-0000000000b1"
	orgB := "00000000-0000-4000-8000-0000000000b2"
	bootstrapOrg(ctx, t, store, orgA, "org-a", "admin-a")
	bootstrapOrg(ctx, t, store, orgB, "org-b", "admin-b")
	endpointA, err := store.CreateEndpoint(ctx, orgA, inventory.Endpoint{
		Hostname: "host-a", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint A: %v", err)
	}
	endpointB, err := store.CreateEndpoint(ctx, orgB, inventory.Endpoint{
		Hostname: "host-b", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint B: %v", err)
	}
	event := func(endpointID, instance, eventID string) runtime.Event {
		return runtime.Event{
			InstallationID: "inst-" + instance, EndpointID: endpointID, AgentProduct: "claude-code",
			Surface: "cli", NativeSessionID: "native-shared", SessionIDSource: "native",
			OSUserID: "501", AgentInstanceID: instance, EventID: eventID, Sequence: 1,
			NativeEventName: "UserPromptSubmit", ObservedAt: time.Now().UTC(),
		}
	}
	ingestSiblingEvent(t, store, orgA, event(endpointA.ID, "a-hook", "a1"))
	ingestSiblingEvent(t, store, orgA, event(endpointA.ID, "a-mods", "a2"))
	ingestSiblingEvent(t, store, orgB, event(endpointB.ID, "b-hook", "b1"))

	sessionsA, _, err := store.ListSessions(ctx, orgA, "", 10, runtime.SessionFilter{})
	if err != nil {
		t.Fatalf("ListSessions A: %v", err)
	}
	hookA := findSessionByInstance(t, sessionsA, "a-hook")
	siblings, err := store.SessionSiblings(ctx, orgA, hookA.ID)
	if err != nil {
		t.Fatalf("SessionSiblings A: %v", err)
	}
	if len(siblings) != 2 {
		t.Fatalf("org A siblings = %d, want 2: %+v", len(siblings), siblings)
	}
	for _, session := range siblings {
		if session.OrganizationID != orgA {
			t.Fatalf("cross-organization session leaked: %+v", session)
		}
	}

	sessionsB, _, err := store.ListSessions(ctx, orgB, "", 10, runtime.SessionFilter{})
	if err != nil {
		t.Fatalf("ListSessions B: %v", err)
	}
	hookB := findSessionByInstance(t, sessionsB, "b-hook")
	siblingsB, err := store.SessionSiblings(ctx, orgB, hookB.ID)
	if err != nil {
		t.Fatalf("SessionSiblings B: %v", err)
	}
	if len(siblingsB) != 1 || siblingsB[0].ID != hookB.ID {
		t.Fatalf("org B must only see its own fragment: %+v", siblingsB)
	}
}
