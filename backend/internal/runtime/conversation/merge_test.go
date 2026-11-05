package conversation

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

type fakeWindowStore struct {
	runtime.Store
	siblings      []runtime.Session
	events        map[string][]runtime.StoredEvent
	siblingCalls  int
	siblingOrg    string
	readSessionID []string
}

func (f *fakeWindowStore) SessionSiblings(_ context.Context, orgID, _ string) ([]runtime.Session, error) {
	f.siblingCalls++
	f.siblingOrg = orgID
	return f.siblings, nil
}

func (f *fakeWindowStore) SessionEventsAfter(
	_ context.Context, _, sessionID string, _ time.Time, _ int64, _ int,
) ([]runtime.StoredEvent, error) {
	f.readSessionID = append(f.readSessionID, sessionID)
	return f.events[sessionID], nil
}

func TestLoadWindowMergesSiblingsAndDedupes(t *testing.T) {
	primary := runtime.Session{
		ID: "s1", OrganizationID: "org-1", EndpointID: "e1", AgentProduct: "claude-code",
		NativeSessionID: "native-1", SessionIDSource: "native",
	}
	sibling := runtime.Session{
		ID: "s2", OrganizationID: "org-1", EndpointID: "e1", AgentProduct: "claude-code",
		NativeSessionID: "native-1", SessionIDSource: "native",
	}
	duplicate := conversationEvent("dup", 1, "UserPromptSubmit", map[string]any{"prompt": "hi", "prompt_id": "p1"}, nil)
	store := &fakeWindowStore{
		siblings: []runtime.Session{primary, sibling},
		events: map[string][]runtime.StoredEvent{
			"s1": {duplicate, conversationEvent("e3", 3, "Stop", map[string]any{"last_assistant_message": "a"}, nil)},
			"s2": {
				// Same native session seen by the other bridge: same event id and
				// position must be deduped, the middle event must be merged in.
				duplicate,
				conversationEvent("e2", 2, "MessageDisplay", map[string]any{}, map[string]any{"delta": "mid"}),
			},
		},
	}
	window, err := LoadWindow(context.Background(), store, "org-1", primary, time.Time{}, 0, MaxWindowEvents)
	if err != nil {
		t.Fatalf("LoadWindow: %v", err)
	}
	if len(window.Events) != 3 {
		t.Fatalf("merged events = %d, want 3: %+v", len(window.Events), window.Events)
	}
	if window.Events[0].EventID != "dup" || window.Events[1].EventID != "e2" || window.Events[2].EventID != "e3" {
		t.Fatalf("merged order = %v", []string{window.Events[0].EventID, window.Events[1].EventID, window.Events[2].EventID})
	}
	if len(window.SessionIDs) != 2 || window.SessionIDs[0] != "s1" || window.SessionIDs[1] != "s2" {
		t.Fatalf("session ids = %+v", window.SessionIDs)
	}
	if window.MergedFragments != 1 {
		t.Fatalf("merged fragments = %d", window.MergedFragments)
	}
	if store.siblingOrg != "org-1" {
		t.Fatalf("sibling lookup org = %q", store.siblingOrg)
	}
}

func TestLoadWindowDoesNotMergeSyntheticSessions(t *testing.T) {
	primary := runtime.Session{
		ID: "syn", OrganizationID: "org-1", EndpointID: "e1", AgentProduct: "claude-code",
		NativeSessionID: "native-1", SessionIDSource: "synthetic",
	}
	store := &fakeWindowStore{
		siblings: []runtime.Session{{ID: "other"}},
		events:   map[string][]runtime.StoredEvent{"syn": {conversationEvent("e1", 1, "UserPromptSubmit", map[string]any{"prompt": "p"}, nil)}},
	}
	window, err := LoadWindow(context.Background(), store, "org-1", primary, time.Time{}, 0, MaxWindowEvents)
	if err != nil {
		t.Fatalf("LoadWindow: %v", err)
	}
	if store.siblingCalls != 0 {
		t.Fatalf("synthetic session must not resolve siblings, calls = %d", store.siblingCalls)
	}
	if len(window.SessionIDs) != 1 || window.SessionIDs[0] != "syn" || window.MergedFragments != 0 {
		t.Fatalf("synthetic window = %+v", window)
	}
}

func TestLoadWindowWithoutNativeIDStaysSingle(t *testing.T) {
	primary := runtime.Session{ID: "s1", OrganizationID: "org-1", AgentProduct: "claude-code"}
	store := &fakeWindowStore{siblings: []runtime.Session{{ID: "s2"}}}
	window, err := LoadWindow(context.Background(), store, "org-1", primary, time.Time{}, 0, MaxWindowEvents)
	if err != nil {
		t.Fatalf("LoadWindow: %v", err)
	}
	if store.siblingCalls != 0 || len(window.SessionIDs) != 1 {
		t.Fatalf("session without native id must not merge: %+v", window)
	}
}

func TestLoadWindowReportsFullWindow(t *testing.T) {
	primary := runtime.Session{ID: "s1", OrganizationID: "org-1", AgentProduct: "claude-code", NativeSessionID: "n"}
	store := &fakeWindowStore{
		siblings: []runtime.Session{primary},
		events: map[string][]runtime.StoredEvent{"s1": {
			conversationEvent("a", 1, "UserPromptSubmit", map[string]any{"prompt": "1"}, nil),
			conversationEvent("b", 2, "UserPromptSubmit", map[string]any{"prompt": "2"}, nil),
			conversationEvent("c", 3, "UserPromptSubmit", map[string]any{"prompt": "3"}, nil),
		}},
	}
	window, err := LoadWindow(context.Background(), store, "org-1", primary, time.Time{}, 0, 2)
	if err != nil {
		t.Fatalf("LoadWindow: %v", err)
	}
	if !window.WindowFull {
		t.Fatal("window must report full when the event cap is hit")
	}
	if len(window.Events) != 2 {
		t.Fatalf("merged events = %d, want the limit", len(window.Events))
	}
}
