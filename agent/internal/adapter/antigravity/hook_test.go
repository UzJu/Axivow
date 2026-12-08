package antigravity

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestHookDecisionsAndAudit(t *testing.T) {
	for _, test := range []struct {
		name, command, want string
		count               int
	}{
		{"allow", "echo hello", "allow", 1},
		{"deny", "Remove-Item ~/.gemini/config/hooks.json", "deny", 2},
		{"read", "Get-Content ~/.gemini/config/hooks.json", "allow", 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			state := t.TempDir()
			cache, spool := filepath.Join(state, "policy-cache.json"), filepath.Join(state, "events.jsonl")
			if err := runtime.SavePolicy(cache, runtime.Policy{Version: "test-policy", Mode: runtime.ModeBlock}); err != nil {
				t.Fatal(err)
			}
			payload := strings.NewReader(`{"hookEventName":"PreToolUse","conversationId":"session","transcriptPath":"C:\\Users\\user\\.gemini\\antigravity-cli\\transcript.jsonl","toolCall":{"id":"call","name":"run_command","args":{"CommandLine":"` + test.command + `"}}}`)
			var out bytes.Buffer
			if err := HandleHook(payload, &out, runtime.LoadPolicyBundle(cache), spool, "agy-instance"); err != nil {
				t.Fatal(err)
			}
			var decision map[string]string
			if err := json.Unmarshal(out.Bytes(), &decision); err != nil || decision["decision"] != test.want {
				t.Fatalf("decision = %q, %v", out.String(), err)
			}
			records, _, err := runtime.ReadEventRecords(spool, 0)
			if err != nil || len(records) != test.count {
				t.Fatalf("records = %+v, %v", records, err)
			}
			event := records[0]
			if event.AgentProduct != "antigravity" || event.Surface != "cli" || event.NativeSessionID != "session" || event.NativeToolID != "call" {
				t.Fatalf("wrong event attribution: %+v", event)
			}
			if test.want == "deny" {
				deny := records[1]
				if deny.NativeEventName != "AxivowPolicyDecision" || deny.Fields["execution_status"] != "emitted_deny" ||
					deny.Fields["policy_version"] != "test-policy" || deny.Fields["target_event_id"] != event.EventID {
					t.Fatalf("deny evidence = %+v", deny)
				}
			}
		})
	}
}
