package app

import (
	"testing"
	"time"

	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

func runOf(a *App, rec agentruntime.EventRecord) string {
	return a.toProtoEvent(rec).SessionRunId
}

// TestExplicitRunWinsOverFallback 断言来源显式给出的 run 不被通用回退
// 覆盖，即使事件名本身会触发旧产品的新 run 规则。
func TestExplicitRunWinsOverFallback(t *testing.T) {
	a := &App{installationID: "inst-1", runByID: map[string]string{}}
	rec := agentruntime.EventRecord{
		EventID: "e1", NativeEventName: "SessionStart",
		AgentProduct: "deepseek-harness", NativeSessionID: "sess-1",
		SessionRunID: "run-explicit", ObservedAt: time.Now().UTC(),
	}
	if got := runOf(a, rec); got != "run-explicit" {
		t.Fatalf("explicit run = %q, want run-explicit", got)
	}
	// 同一 Session 的后续事件不得被重新分配 run。
	next := rec
	next.EventID = "e2"
	next.NativeEventName = "tool/call"
	if got := runOf(a, next); got != "run-explicit" {
		t.Fatalf("explicit run changed on the next event: %q", got)
	}
}

// TestRunFallbackSeparatedByProductUserAndInstance 断言旧产品回退键包含
// 产品、OS 用户与实例：相同 Session ID 不得跨产品/实例共享 run。
func TestRunFallbackSeparatedByProductUserAndInstance(t *testing.T) {
	a := &App{installationID: "inst-1", runByID: map[string]string{}}
	base := agentruntime.EventRecord{
		EventID: "e1", NativeEventName: "SessionStart",
		AgentProduct: "claude-code", NativeSessionID: "sess-shared",
		OSUserID: "501", AgentInstanceID: "claude-a", ObservedAt: time.Now().UTC(),
	}
	first := runOf(a, base)
	otherInstance := base
	otherInstance.EventID = "e2"
	otherInstance.AgentInstanceID = "claude-b"
	second := runOf(a, otherInstance)
	if first == "" || second == "" || first == second {
		t.Fatalf("runs must be separated by instance: %q / %q", first, second)
	}
	otherUser := base
	otherUser.EventID = "e3"
	otherUser.OSUserID = "502"
	third := runOf(a, otherUser)
	if third == first || third == second {
		t.Fatalf("runs must be separated by OS user: %q / %q / %q", first, second, third)
	}
}

// TestLegacyClaudeRunBoundariesUnchanged 断言旧产品的 run 边界规则保持：
// SessionStart 开新 run，普通事件复用，SessionEnd 不自行开新 run。
func TestLegacyClaudeRunBoundariesUnchanged(t *testing.T) {
	a := &App{installationID: "inst-1", runByID: map[string]string{}}
	base := agentruntime.EventRecord{
		EventID: "e1", AgentProduct: "claude-code", NativeSessionID: "sess-claude",
		OSUserID: "501", AgentInstanceID: "claude-a", ObservedAt: time.Now().UTC(),
	}
	start := base
	start.NativeEventName = "SessionStart"
	run := runOf(a, start)
	if run == "" {
		t.Fatal("SessionStart must open a run for legacy products")
	}
	plain := base
	plain.EventID = "e2"
	plain.NativeEventName = "PreToolUse"
	if got := runOf(a, plain); got != run {
		t.Fatalf("legacy run changed on a normal event: %q -> %q", run, got)
	}
	end := base
	end.EventID = "e3"
	end.NativeEventName = "SessionEnd"
	if got := runOf(a, end); got != run {
		t.Fatalf("SessionEnd must not open a run: %q -> %q", run, got)
	}
}

func TestClaudeLaunchProofCannotBorrowAnotherProcessRun(t *testing.T) {
	a := &App{installationID: "inst-1", runByID: map[string]string{}}
	start := agentruntime.EventRecord{
		NativeEventName: "SessionStart", AgentProduct: "claude-code", NativeSessionID: "same-session",
		OSUserID: "user", AgentInstanceID: "same-profile",
	}
	start.LaunchImage = &agentruntime.LaunchImage{InstanceID: "first"}
	first := runOf(a, start)
	start.LaunchImage = &agentruntime.LaunchImage{InstanceID: "second"}
	second := runOf(a, start)
	tool := start
	tool.NativeEventName = "PostToolUse"
	tool.LaunchImage = &agentruntime.LaunchImage{InstanceID: "first"}
	if first == "" || second == "" || first == second || runOf(a, tool) != first {
		t.Fatalf("launch runs %q and %q were not independent", first, second)
	}
	tool.LaunchImage = &agentruntime.LaunchImage{InstanceID: "missing-startup"}
	if got := runOf(a, tool); got != "" {
		t.Fatalf("launch borrowed another process's run: %q", got)
	}
}
