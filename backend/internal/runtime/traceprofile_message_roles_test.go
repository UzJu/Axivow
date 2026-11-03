package runtime

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTraceProfileMessageRoles(t *testing.T) {
	cases := []struct {
		product string
		event   string
		role    string
	}{
		{"claude-code", "UserPromptSubmit", MessageRoleUser},
		{"claude-code", "MessageDisplay", MessageRoleAssistantDelta},
		{"claude-code", "Stop", MessageRoleAssistantFinal},
		{"codex", "UserPromptSubmit", MessageRoleUser},
		{"codex", "Stop", MessageRoleAssistantFinal},
	}
	for _, tc := range cases {
		_, event, ok := LookupEvent(ProfilesFor(tc.product), tc.event)
		if !ok {
			t.Fatalf("%s/%s: event not registered", tc.product, tc.event)
		}
		if event.MessageRole != tc.role {
			t.Fatalf("%s/%s: message_role = %q, want %q", tc.product, tc.event, event.MessageRole, tc.role)
		}
	}
}

func TestModsPromptSubmitRegisteredForStoredEvents(t *testing.T) {
	profiles := ProfilesFor("claude-code")
	profile, event, ok := LookupEvent(profiles, "ModsPromptSubmit")
	if !ok {
		t.Fatal("ModsPromptSubmit must be registered so stored Mods sessions stay in the graph")
	}
	if profile.Family != "mods" || event.Role != RolePoint {
		t.Fatalf("unexpected ModsPromptSubmit declaration: profile=%+v event=%+v", profile, event)
	}
	if event.MessageRole != MessageRoleUser {
		t.Fatalf("ModsPromptSubmit message_role = %q, want %q", event.MessageRole, MessageRoleUser)
	}
	if !HasEvent(profile, "prompt.submit") {
		t.Fatal("legacy prompt.submit declaration must remain")
	}
}

func TestProjectEventsNonSensitiveStripsTextDelta(t *testing.T) {
	in := []StoredEvent{{
		EventID:    "e1",
		Normalized: json.RawMessage(`{"text_delta":"assistant text","prompt_id":"p1"}`),
	}}
	out := ProjectEvents(in, false)
	var fields map[string]any
	if err := json.Unmarshal(out[0].Normalized, &fields); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, ok := fields["text_delta"]; ok {
		t.Fatalf("text_delta must be stripped without runtime:read_sensitive: %+v", fields)
	}
	if fields["prompt_id"] != "p1" {
		t.Fatalf("non-sensitive metadata must be kept: %+v", fields)
	}
}

func TestSummarizePromptCollapsesAndBounds(t *testing.T) {
	if got := SummarizePrompt("  hello\n\t world  "); got != "hello world" {
		t.Fatalf("whitespace collapse = %q", got)
	}
	long := strings.Repeat("安", 120)
	got := SummarizePrompt(long)
	runes := []rune(got)
	if len(runes) != sessionTitleMaxRunes {
		t.Fatalf("title runes = %d, want %d", len(runes), sessionTitleMaxRunes)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("truncated title must end with ellipsis: %q", got)
	}
	if got := SummarizePrompt("   "); got != "" {
		t.Fatalf("blank prompt = %q, want empty", got)
	}
}
