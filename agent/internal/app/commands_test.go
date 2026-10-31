package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/platform"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestProcessMatchesWorkBuddy(t *testing.T) {
	cases := []string{"WorkBuddy", "WorkBuddy.exe", "WorkBuddy AI Helper", "WorkBuddyAI Helper"}
	for _, name := range cases {
		if !processMatchesProduct("workbuddy", name) {
			t.Fatalf("%q should match workbuddy", name)
		}
	}
	if processMatchesProduct("workbuddy", "claude") {
		t.Fatal("claude must not match workbuddy")
	}
}

func TestProcessMatchesProduct(t *testing.T) {
	cases := []struct {
		product string
		base    string
		want    bool
	}{
		{"claude-code", "claude", true},
		{"claude-code", "Claude.exe", true},
		{"claude-code", "WorkBuddy", false},
		{"codex", "codex", true},
		{"codex", "Codex.exe", true},
		{"codex", "claude", false},
		{"workbuddy", "WorkBuddy AI Helper", true},
		{"workbuddy", "CLAUDE", false},
		{"workbuddy", "", false},
		{"hermes", "hermes", false},
		{"", "claude", false},
	}
	for _, c := range cases {
		if got := processMatchesProduct(c.product, c.base); got != c.want {
			t.Fatalf("processMatchesProduct(%q, %q) = %v, want %v", c.product, c.base, got, c.want)
		}
	}
}

func TestProcessBase(t *testing.T) {
	cases := []struct {
		name string
		proc platform.Process
		want string
	}{
		{
			name: "executable",
			proc: platform.Process{Executable: "/Applications/WorkBuddy.app/Contents/MacOS/WorkBuddy"},
			want: "WorkBuddy",
		},
		{
			name: "name fallback",
			proc: platform.Process{Name: "WorkBuddy AI Helper"},
			want: "WorkBuddy AI Helper",
		},
		{name: "empty", proc: platform.Process{}, want: ""},
	}
	for _, c := range cases {
		if got := processBase(c.proc); got != c.want {
			t.Fatalf("%s: processBase = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestSessionProductReadsNewestEvent(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	appendRecord := func(sessionID, product string) {
		t.Helper()
		rec := agentruntime.EventRecord{
			NativeSessionID: sessionID,
			AgentProduct:    product,
			ObservedAt:      time.Now().UTC(),
		}
		if err := agentruntime.AppendEventRecord(spool, rec); err != nil {
			t.Fatalf("AppendEventRecord: %v", err)
		}
	}
	appendRecord("sess-1", "claude-code")
	appendRecord("other", "codex")
	appendRecord("sess-1", "workbuddy")

	if got := sessionProduct(dir, "sess-1"); got != "workbuddy" {
		t.Fatalf("sessionProduct(sess-1) = %q, want workbuddy", got)
	}
	if got := sessionProduct(dir, "other"); got != "codex" {
		t.Fatalf("sessionProduct(other) = %q, want codex", got)
	}
	if got := sessionProduct(dir, "missing"); got != "" {
		t.Fatalf("sessionProduct(missing) = %q, want empty", got)
	}
	if got := sessionProduct(dir, ""); got != "" {
		t.Fatalf("sessionProduct(empty session) = %q, want empty", got)
	}
}

func TestSessionProductWithoutSpool(t *testing.T) {
	dir := t.TempDir()
	if got := sessionProduct(dir, "sess-1"); got != "" {
		t.Fatalf("sessionProduct without spool = %q, want empty", got)
	}
	if got := sessionProduct("", "sess-1"); got != "" {
		t.Fatalf("sessionProduct without user dir = %q, want empty", got)
	}
}

func TestRegisteredProductIDsIncludeWorkBuddy(t *testing.T) {
	a := New(nil, "test", config.Config{}, "")
	found := map[string]bool{}
	for _, id := range a.registeredProductIDs() {
		found[id] = true
	}
	for _, want := range []string{"claude-code", "codex", "workbuddy"} {
		if !found[want] {
			t.Fatalf("registeredProductIDs 缺少 %q: %v", want, found)
		}
	}
}
