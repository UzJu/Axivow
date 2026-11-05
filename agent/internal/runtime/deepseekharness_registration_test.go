package runtime

import (
	"testing"
)

// TestDeepSeekHarnessCatalog mirrors the adapter contract: durable session
// events and the two synchronous interception points are registered, and no
// other product gains them.
func TestDeepSeekHarnessCatalog(t *testing.T) {
	events := RegisteredEventsFor("deepseek-harness")
	for _, want := range []string{
		"session/created", "session/disposed",
		"agent/created", "agent/disposed", "agent/status",
		"turn/start", "turn/end",
		"tool/call", "tool/result",
		"agent/pre-step", "tools/pre-execute", "AxivowToolOutcome",
	} {
		found := false
		for _, event := range events {
			if event == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("event %q missing from catalog: %v", want, events)
		}
	}
	if synchronousEventForProduct("deepseek-harness", "tools/pre-execute") != true {
		t.Fatal("tools/pre-execute must be a synchronous control point")
	}
	for _, unregistered := range []string{"tools/post-execute", "tools/result"} {
		for _, event := range events {
			if event == unregistered {
				// These are consumed by the bundle for outcome correlation only;
				// the durable tool/result event already records the outcome once.
				t.Fatalf("%q must not be registered as a policy event", unregistered)
			}
		}
	}
	if synchronousEventForProduct("claude-code", "tools/pre-execute") {
		t.Fatal("DeepSeek Harness event must not leak to another product")
	}
}
