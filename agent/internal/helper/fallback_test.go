package helper

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

func fallbackOptions(t *testing.T, blockedSession string) Options {
	t.Helper()
	dir := t.TempDir()
	policy := filepath.Join(dir, "policy-cache.json")
	if err := os.WriteFile(policy, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if blockedSession != "" {
		file := helperBlockFile{
			Version:   1,
			UpdatedAt: time.Now().UTC(),
			Blocks: []helperBlockRecord{{
				Product:    "claude-code",
				TargetType: "session",
				SessionID:  blockedSession,
				Reason:     "persistent_block: test",
				CreatedAt:  time.Now().UTC(),
				ExpiresAt:  time.Now().UTC().Add(time.Hour),
			}},
		}
		data, err := json.Marshal(file)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, persistentBlockFileName), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return Options{PolicyPath: policy, SpoolPath: filepath.Join(dir, "events.jsonl")}
}

func TestFailClosedFallbackDeniesHighRiskTool(t *testing.T) {
	out := FailClosedFallback(fallbackOptions(t, ""), adapter.ProductID("claude-code"),
		[]byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"echo hi"}}`), "inst-1")
	if len(out) == 0 || !containsAll(string(out), "deny", "helper unavailable") {
		t.Fatalf("high-risk fallback must deny: %s", out)
	}
}

func TestFailClosedFallbackAllowsReadOnlyTool(t *testing.T) {
	out := FailClosedFallback(fallbackOptions(t, ""), adapter.ProductID("claude-code"),
		[]byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Read","tool_input":{"file_path":"/tmp/a"}}`), "inst-1")
	if len(out) != 0 {
		t.Fatalf("read-only fallback should not deny: %s", out)
	}
}

func TestFailClosedFallbackHonorsPersistentBlock(t *testing.T) {
	out := FailClosedFallback(fallbackOptions(t, "blocked-session"), adapter.ProductID("claude-code"),
		[]byte(`{"hook_event_name":"PreToolUse","session_id":"blocked-session","tool_name":"Read","tool_input":{"file_path":"/tmp/a"}}`), "inst-1")
	if len(out) == 0 || !containsAll(string(out), "deny", "persistent_block") {
		t.Fatalf("blocked session must deny even for read-only tools: %s", out)
	}
}

func containsAll(value string, parts ...string) bool {
	for _, part := range parts {
		if !strings.Contains(value, part) {
			return false
		}
	}
	return true
}
