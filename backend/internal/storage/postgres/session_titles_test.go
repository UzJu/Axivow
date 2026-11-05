package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func TestSessionTitlesProjectEarliestPrompt(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000a1"
	bootstrapOrg(ctx, t, store, orgID, "org-titles", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-titles", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := runtime.Event{
		InstallationID: "inst-titles", EndpointID: endpoint.ID, AgentProduct: "claude-code",
		Surface: "cli", OSUserID: "501", AgentInstanceID: "claude-titles",
		SessionIDSource: "native",
	}
	t0 := time.Date(2026, 11, 3, 22, 0, 0, 0, time.UTC)

	first := base
	first.EventID, first.Sequence, first.NativeEventName, first.NativeSessionID = "e1", 1, "UserPromptSubmit", "sess-a"
	first.ObservedAt = t0
	first.NormalizedJSON = []byte(`{"prompt":"  first\n prompt  ","prompt_id":"p1"}`)

	second := base
	second.EventID, second.Sequence, second.NativeEventName, second.NativeSessionID = "e2", 2, "UserPromptSubmit", "sess-a"
	second.ObservedAt = t0.Add(time.Minute)
	second.NormalizedJSON = []byte(`{"prompt":"second prompt","prompt_id":"p2"}`)

	mods := base
	mods.EventID, mods.Sequence, mods.NativeEventName, mods.NativeSessionID = "e3", 3, "ModsPromptSubmit", "sess-b"
	mods.ObservedAt = t0.Add(2 * time.Minute)
	mods.NormalizedJSON = []byte(`{"prompt_chars":5}`)

	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{first, second, mods}); err != nil || n != 3 {
		t.Fatalf("IngestEvents n=%d err=%v", n, err)
	}
	sessions, _, err := store.ListSessions(ctx, orgID, "", 10, runtime.SessionFilter{})
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	ids := make([]string, 0, len(sessions))
	for _, session := range sessions {
		ids = append(ids, session.ID)
	}
	titles, err := store.SessionTitles(ctx, orgID, ids)
	if err != nil {
		t.Fatalf("SessionTitles: %v", err)
	}
	if len(titles) != 1 {
		t.Fatalf("titles = %+v, want exactly the session with a prompt", titles)
	}
	for _, session := range sessions {
		if session.NativeSessionID != "sess-a" {
			continue
		}
		title, ok := titles[session.ID]
		if !ok {
			t.Fatalf("session sess-a has no title: %+v", titles)
		}
		if title.Text != "first prompt" {
			t.Fatalf("title = %q, want %q", title.Text, "first prompt")
		}
		if !title.PromptAt.Equal(t0) {
			t.Fatalf("first_prompt_at = %v, want %v", title.PromptAt, t0)
		}
	}
}
