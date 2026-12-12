package judgment

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// When the fixed packet exceeds the budget and the action excerpt is cleared,
// the coverage declaration must stop claiming tool_input was included.
func TestBudgetTrimClearsToolInputVisibility(t *testing.T) {
	command := "printf " + strings.Repeat("A", 1500)
	events := []runtime.StoredEvent{
		testEvent("e1", "PreToolUse", map[string]any{
			"tool_name":  "Bash",
			"tool_input": map[string]any{"command": command},
		}),
	}
	bundle, err := BuildContext(runtime.Alert{Scope: runtime.AlertScope{RuntimeSessionID: "s1"}}, events, "e1", ContextOptions{
		DataPolicy: DataPolicyRedactedExcerpt, MaxEvents: 10, MaxInputTokens: 900,
	})
	if err != nil {
		t.Fatalf("fixed part should fit after clearing the excerpt: %v", err)
	}
	var doc struct {
		Action struct {
			Input map[string]any `json:"input"`
		} `json:"action"`
	}
	if err := json.Unmarshal(bundle.JSON, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Action.Input) != 0 {
		t.Fatalf("action input should be cleared: %+v", doc.Action.Input)
	}
	var coverage struct {
		ContentVisibility map[string]string `json:"content_visibility"`
		TruncationReasons []string          `json:"truncation_reasons"`
	}
	if err := json.Unmarshal(bundle.Coverage, &coverage); err != nil {
		t.Fatal(err)
	}
	if got := coverage.ContentVisibility["tool_input"]; got != "absent" {
		t.Fatalf("tool_input visibility = %q, want absent", got)
	}
	if !containsString(coverage.TruncationReasons, "token_budget_action_input") {
		t.Fatalf("trim must be declared: %+v", coverage.TruncationReasons)
	}
	if strings.Contains(string(bundle.JSON), strings.Repeat("A", 200)) {
		t.Fatal("cleared action excerpt leaked into the packet")
	}
}
