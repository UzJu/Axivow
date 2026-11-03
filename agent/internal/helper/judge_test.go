package helper

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/judgebridge"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestJudgeSyncWritesBrandedDeny(t *testing.T) {
	srv, err := judgebridge.Start(judgebridge.Options{
		Handler: func(context.Context, judgebridge.Request) (judgebridge.Response, error) {
			return judgebridge.Response{
				Verdict: "malicious", Confidence: 0.99, RiskScore: 95,
				Rationale: "read credentials then upload",
			}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	home := t.TempDir()
	statePath := judgebridge.StatePath(home)
	if err := judgebridge.SaveState(statePath, judgebridge.State{URL: srv.URL(), Capability: srv.Capability()}); err != nil {
		t.Fatal(err)
	}
	policy := runtime.PolicyBundle{
		Version: "p-1",
		Runtime: runtime.Policy{
			Mode: runtime.ModeBlock,
			Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{
				Enabled: true, Events: []string{"PreToolUse"}, TimeoutMS: 1000, MinConfidence: 0.8,
			}},
		},
	}
	payload := []byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"echo hi"}}`)
	out := judgeSync(context.Background(), Options{Home: home, SpoolPath: filepath.Join(t.TempDir(), "events.jsonl")}, "claude-code", payload, policy, "instance-1")
	if len(out) == 0 || !strings.Contains(string(out), "Axivow Security blocked") {
		t.Fatalf("expected branded deny, got %q", string(out))
	}
}

func TestJudgeSyncIgnoresDisabledPolicy(t *testing.T) {
	policy := runtime.PolicyBundle{Runtime: runtime.Policy{Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{Enabled: false}}}}
	out := judgeSync(context.Background(), Options{Home: t.TempDir()}, "claude-code", []byte(`{"hook_event_name":"PreToolUse"}`), policy, "i")
	if len(out) != 0 {
		t.Fatalf("disabled sync must not deny: %q", string(out))
	}
}

func TestJudgeSyncBlocksNextActionBySessionRisk(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".axivow")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "judgment-risk.json"), []byte(`{"scores":{"s-risk":90}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	policy := runtime.PolicyBundle{
		Version: "p-1",
		Runtime: runtime.Policy{
			Mode: runtime.ModeBlock,
			Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{
				Enabled: true, Events: []string{"PreToolUse"}, TimeoutMS: 1000,
				RiskBlockThreshold: 70,
			}},
		},
	}
	out := judgeSync(context.Background(), Options{Home: home}, "claude-code",
		[]byte(`{"hook_event_name":"PreToolUse","session_id":"s-risk","tool_name":"Bash"}`), policy, "i")
	if !strings.Contains(string(out), "Axivow Security blocked") || !strings.Contains(string(out), "session risk") {
		t.Fatalf("expected session-risk deny, got %q", string(out))
	}
}

func TestJudgeSyncSkipsNonSynchronousEvent(t *testing.T) {
	policy := runtime.PolicyBundle{
		Runtime: runtime.Policy{
			Mode: runtime.ModeObserve,
			Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{
				Enabled: true, Events: []string{"PostToolUse"}, TimeoutMS: 1000,
			}},
		},
	}
	out := judgeSync(context.Background(), Options{Home: t.TempDir()}, "claude-code",
		[]byte(`{"hook_event_name":"PostToolUse"}`), policy, "i")
	if out != nil {
		t.Fatalf("PostToolUse 不是同步控制点，不应调用同步研判: %s", out)
	}
}
