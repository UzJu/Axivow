package integration

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// TestRegisteredHookEnvelopes checks that each configured native event can
// reach the spool through its adapter. The fixture proves envelope routing;
// real client scenarios and native dispatch are tested separately.
func TestRegisteredHookEnvelopes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	fixtureDir := filepath.Join("..", "..", "..", "test", "vm", "envelopes")
	var cases []struct {
		Product string `json:"product"`
		File    string `json:"file"`
	}
	readHookFixture(t, filepath.Join(fixtureDir, "matrix.json"), &cases)
	fixtures := make(map[string]string, len(cases))
	for _, fixture := range cases {
		fixtures[fixture.Product] = filepath.Join(fixtureDir, fixture.File)
	}
	registry := DefaultAdapters()
	for _, id := range registry.List() {
		t.Run(string(id), func(t *testing.T) {
			product, _ := registry.Get(id)
			if id == "deepseek-harness" {
				// The bundle requires opt-in. Use a per-test adapter without
				// changing the process-wide registry used by other tests.
				harness := NewDeepSeekHarness()
				harness.Configure(DeepSeekHarnessSettings{Enabled: true, Home: home, Profile: "web"})
				product = harness
			}
			handler, ok := product.(HookHandler)
			if !ok {
				t.Fatalf("missing Hook handler for %s", id)
			}
			var template map[string]json.RawMessage
			readHookFixture(t, fixtures[string(id)], &template)
			events := runtime.RegisteredEventsFor(string(id))
			if len(events) == 0 {
				t.Fatalf("missing event catalog for %s", id)
			}
			for _, event := range events {
				t.Run(event, func(t *testing.T) {
					assertHookEnvelope(t, string(id), event, handler, template)
				})
			}
		})
	}
}

func assertHookEnvelope(t *testing.T, product, event string, a HookHandler, template map[string]json.RawMessage) {
	t.Helper()
	envelope := make(map[string]json.RawMessage, len(template))
	for key, value := range template {
		envelope[key] = value
	}
	nameField := "hook_event_name"
	switch product {
	case "openclaw", "deepseek-harness":
		nameField = "event_name"
	case "kilocode":
		nameField = "event"
	case "cline":
		nameField = "hookName"
	case "antigravity":
		nameField = "hookEventName"
	}
	envelope[nameField], _ = json.Marshal(event)
	input, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	var response bytes.Buffer
	if err := a.HandleHook(bytes.NewReader(input), &response, runtime.DefaultObservePolicy(), spool, "axivow-envelope-fixture"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(spool)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		var record struct {
			Product   string `json:"agent_product"`
			Event     string `json:"native_event_name"`
			SessionID string `json:"session_id"`
		}
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatal(err)
		}
		if record.Product == product && record.Event == event && record.SessionID != "" {
			return
		}
	}
	t.Fatalf("event did not reach the spool with a session ID: %s", data)
}

func readHookFixture(t *testing.T, path string, target any) {
	t.Helper()
	if path == "" {
		t.Fatal("missing product envelope fixture")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, target); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
}
