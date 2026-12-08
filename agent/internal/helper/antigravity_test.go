package helper

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestAntigravityHelperUsesCachedSessionRisk(t *testing.T) {
	dir := t.TempDir()
	policy := filepath.Join(dir, "policy-cache.json")
	spool := filepath.Join(dir, "events.jsonl")
	if err := os.WriteFile(policy, []byte(`{"version":"p-agy","runtime":{"mode":"block","judgment":{"sync":{"events":["PreToolUse"],"risk_block_threshold":40}}},"sensitive":{"mode":"observe"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	writeHelperSessionRiskCache(t, dir, 0, map[string]int{"deny-session": 90, "allow-session": 1})
	srv, err := Start(Options{Addr: "127.0.0.1:0", Capability: "cap-1", PolicyPath: policy, SpoolPath: spool,
		Home: t.TempDir(), Adapter: &integration.Antigravity{}})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	for _, decision := range []string{"allow", "deny"} {
		payload := []byte(`{"hookEventName":"PreToolUse","conversationId":"` + decision +
			`-session","transcriptPath":"/user/.gemini/antigravity-cli/transcript.jsonl","toolCall":{"id":"call","name":"run_command","args":{"CommandLine":"echo hello"}}}`)
		status, body := postHookPath(t, srv, "/v1/hook/antigravity", payload)
		if status != 200 || !strings.Contains(string(body), `"decision":"`+decision+`"`) {
			t.Fatalf("wanted %s, status=%d, response=%s", decision, status, body)
		}
	}
	records, _, err := runtime.ReadEventRecords(spool, 0)
	if err != nil {
		t.Fatal(err)
	}
	var observationID string
	for _, rec := range records {
		if rec.NativeSessionID != "deny-session" {
			continue
		}
		if rec.NativeEventName == "PreToolUse" {
			observationID = rec.EventID
		}
		if rec.NativeEventName == "AxivowPolicyDecision" && observationID != "" &&
			rec.Fields["target_event_id"] == observationID && rec.Fields["reason"] == sessionRiskDecisionReason &&
			rec.Fields["execution_status"] == "emitted_deny" && rec.Fields["policy_version"] == "p-agy" {
			return
		}
	}
	t.Fatalf("missing correlated risk denial: %+v", records)
}
