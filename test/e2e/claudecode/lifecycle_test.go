package claudecode_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/test/e2e/harness"
	"github.com/UzJu/Axivow/test/tools/fakellm"
)

func TestClaudeCodeLifecycleHooks(t *testing.T) {
	if !harness.HookAuditEnabled() {
		t.Skip("requires production Hook audit")
	}
	claude := harness.RequireClaude(t)
	agent := harness.BuildAgent(t)
	t.Run("init", func(t *testing.T) {
		env := startClaudeLifecycle(t, claude, agent, "init")
		harness.WriteFile(t, filepath.Join(env.workDir, "CLAUDE.md"), "Use the fixture response.\n", 0o600)
		server := startClaudeFixture(t, fakellm.Turn{Text: "DONE_AFTER_INIT"})
		stdout, stderr, err := env.claudeCommand(t, claude, server.URL(), "Finish the fixture.", "--init")
		if err != nil || !strings.Contains(stdout, "DONE_AFTER_INIT") {
			t.Fatalf("Claude initialization did not finish: %v\n%s\n%s", err, stdout, stderr)
		}
		records := env.spoolRecords(t)
		for _, event := range []string{"Setup", "InstructionsLoaded", "SessionStart", "UserPromptSubmit", "Stop", "SessionEnd"} {
			findRecord(t, records, "claude-code", event)
		}
	})
	t.Run("subagent", func(t *testing.T) {
		env := startClaudeLifecycle(t, claude, agent, "subagent")
		// 客户端可能插入辅助模型请求；按请求内容选回合，避免序号漂移后
		// 父会话反复收到 Agent 工具调用而无限派生子代理。
		server, err := fakellm.Start(fakellm.Script{
			Model: fakeModel,
			SelectTurn: func(request []byte, seq int) (fakellm.Turn, bool) {
				if bytes.Contains(request, []byte("tool_use_id")) || bytes.Contains(request, []byte("tool_result")) {
					return fakellm.Turn{Text: "DONE_AFTER_CHILD"}, true
				}
				if bytes.Contains(request, []byte("Run the fixture subagent.")) {
					return fakellm.Turn{Tool: &fakellm.ToolCall{
						ID: "toolu_axivow_subagent", Name: "Agent",
						Input: json.RawMessage(`{"description":"Hook audit","prompt":"Return the fixture response.","subagent_type":"general-purpose"}`),
					}}, true
				}
				return fakellm.Turn{Text: "DONE_IN_CHILD"}, true
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(server.Close)
		stdout, stderr, err := env.claudeCommand(t, claude, server.URL(), "Run the fixture subagent.", "--allowedTools", "Agent")
		if err != nil || !strings.Contains(stdout, "DONE_AFTER_CHILD") {
			t.Fatalf("Claude subagent round trip failed: %v\n%s\n%s", err, stdout, stderr)
		}
		records := env.spoolRecords(t)
		start := findRecord(t, records, "claude-code", "SubagentStart")
		stop := findRecord(t, records, "claude-code", "SubagentStop")
		if start.SessionID == "" || start.SessionID != stop.SessionID {
			t.Fatalf("subagent lifecycle lost parent session: %q, %q", start.SessionID, stop.SessionID)
		}
	})
	t.Run("permission-request", func(t *testing.T) {
		env := startClaudeLifecycle(t, claude, agent, "permission-request")
		// 基线命令只允许 Bash；Write 未获授权，headless 下会触发权限请求。
		server, err := fakellm.Start(fakellm.Script{
			Model: fakeModel,
			SelectTurn: func(request []byte, seq int) (fakellm.Turn, bool) {
				if bytes.Contains(request, []byte("tool_use_id")) || bytes.Contains(request, []byte("tool_result")) {
					return fakellm.Turn{Text: "DONE_AFTER_PERMISSION"}, true
				}
				if seq == 0 {
					input, _ := json.Marshal(map[string]string{
						"file_path": filepath.Join(env.workDir, "permission-marker.txt"),
						"content":   "axivow-permission-fixture",
					})
					return fakellm.Turn{Tool: &fakellm.ToolCall{ID: "toolu_axivow_permission", Name: "Write", Input: input}}, true
				}
				return fakellm.Turn{Text: "DONE_AFTER_PERMISSION"}, true
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(server.Close)
		stdout, stderr, err := env.claudeCommand(t, claude, server.URL(), "Write the fixture file.")
		if err != nil || !strings.Contains(stdout, "DONE_AFTER_PERMISSION") {
			t.Fatalf("Claude permission round trip failed: %v\n%s\n%s", err, stdout, stderr)
		}
		findRecord(t, env.spoolRecords(t), "claude-code", "PermissionRequest")
	})
	t.Run("compact", func(t *testing.T) {
		env := startClaudeLifecycle(t, claude, agent, "compact")
		server := startClaudeFixture(t, fakellm.Turn{Text: "DONE_AFTER_COMPACT"})
		stdout, stderr, err := env.claudeCommand(t, claude, server.URL(), "/compact", "--allowedTools", "Bash")
		if err != nil {
			t.Fatalf("Claude compact round trip failed: %v\n%s\n%s", err, stdout, stderr)
		}
		records := env.spoolRecords(t)
		// headless 的 /compact 在 2.1.316 只派发 PreCompact 后结束会话，
		// 不会继续到 PostCompact；PostCompact 需要交互式压缩完成或下一次回合。
		findRecord(t, records, "claude-code", "PreCompact")
	})
}

func startClaudeLifecycle(t *testing.T, claude harness.ClaudeCommand, agent, scenario string) *e2eEnv {
	t.Helper()
	env := newE2EEnv(t, agent)
	audit := harness.HookAudit{Product: "claude-code", Version: os.Getenv("AXIVOW_TEST_CLAUDE_VERSION"), Scenario: scenario}
	audit.LogOnCleanup(t, env.spoolPath, "")
	env.installManagedHooks(t, claude)
	audit.CaptureSettings(t, env.settings)
	return env
}

func startClaudeFixture(t *testing.T, turns ...fakellm.Turn) *fakellm.Server {
	t.Helper()
	server, err := fakellm.Start(fakellm.Script{Model: fakeModel, Turns: turns})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	return server
}
