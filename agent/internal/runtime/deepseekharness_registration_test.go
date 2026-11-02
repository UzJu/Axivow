package runtime

import (
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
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
	if redactableEventForProduct("deepseek-harness", "tools/pre-execute") {
		t.Fatal("DeepSeek Harness must not declare argument rewriting")
	}
}

func deepSeekEvent(name string) adapter.RuntimeEvent {
	return adapter.RuntimeEvent{
		Product:         "deepseek-harness",
		NativeEventName: name,
		Fields:          map[string]any{"tool_name": "bash"},
	}
}

func deepSeekPolicy(action Action) Policy {
	return Policy{
		Version:  "rev-test",
		Mode:     ModeBlock,
		Products: []string{"deepseek-harness"},
		Rules: []Rule{{
			ID: "rule-1", Priority: 1, Event: "tools/pre-execute",
			Detector: "secret.api_key", Action: action,
		}},
	}
}

func TestDeepSeekHarnessBlockAtToolGate(t *testing.T) {
	d := Decide(deepSeekPolicy(ActionDeny), deepSeekEvent("tools/pre-execute"), map[string]bool{"secret.api_key": true})
	if d.Action != ActionDeny {
		t.Fatalf("decision = %+v", d)
	}
}

func TestDeepSeekHarnessNonSynchronousEventOnlyReports(t *testing.T) {
	policy := deepSeekPolicy(ActionDeny)
	policy.Rules[0].Event = ""
	d := Decide(policy, deepSeekEvent("tool/call"), map[string]bool{"secret.api_key": true})
	if d.Action != ActionAllow || d.WouldAction != ActionDeny {
		t.Fatalf("decision = %+v", d)
	}
}

func TestDeepSeekHarnessRedactDowngrades(t *testing.T) {
	d := Decide(deepSeekPolicy(ActionRedact), deepSeekEvent("tools/pre-execute"), map[string]bool{"secret.api_key": true})
	if d.Action != ActionAllow || d.WouldAction != ActionRedact {
		t.Fatalf("decision = %+v", d)
	}
}
