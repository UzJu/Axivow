package claudecode_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/test/e2e/harness"
	"github.com/UzJu/Axivow/test/tools/fakellm"
)

// TestClaudeCodeGapEvents 覆盖生命周期用例之外、仍可在 headless CLI 真实触发的
// Settings Hook 事件。每个场景都断言 Axivow 队列收到对应原生事件。DirectoryAdded
// 走 SDK stream-json 的 register_repo_root control_request；TeammateIdle 依赖
// agent teams，不在本用例声明范围。
func TestClaudeCodeGapEvents(t *testing.T) {
	if !harness.HookAuditEnabled() || runtime.GOOS == "windows" {
		t.Skip("requires production Hook audit on a Unix VM")
	}
	claude := harness.RequireClaude(t)
	agent := harness.BuildAgent(t)
	t.Run("model-switch", func(t *testing.T) {
		env := startClaudeLifecycle(t, claude, agent, "gap-model-switch")
		server := startTurnServer(t, func([]byte, int) (fakellm.Turn, bool) {
			return fakellm.Turn{Text: "DONE_AFTER_MODEL_SWITCH"}, true
		})
		// 必须使用客户端认识的模型别名：直接传完整名称时 /model 会先做模型
		// 校验，fake 端点无法满足该校验，命令失败且不触发切换 Hook。
		stdout, stderr, err := env.claudeCommand(t, claude, server.URL(), "/model sonnet", "--model", "claude-haiku-4-5")
		if err != nil || !strings.Contains(stdout, "Set model to") {
			t.Fatalf("模型切换回合失败: %v\n%s\n%s", err, stdout, stderr)
		}
		records := env.spoolRecords(t)
		pre := findRecord(t, records, "claude-code", "PreModelSwitch")
		post := findRecord(t, records, "claude-code", "PostModelSwitch")
		if pre.Fields["to_model"] != post.Fields["to_model"] {
			t.Fatalf("模型切换前后 to_model 不一致: %+v / %+v", pre.Fields, post.Fields)
		}
	})
	t.Run("cwd-changed", func(t *testing.T) {
		env := startClaudeLifecycle(t, claude, agent, "gap-cwd-changed")
		other := filepath.Join(filepath.Dir(env.workDir), "other-dir")
		if err := os.MkdirAll(other, 0o755); err != nil {
			t.Fatal(err)
		}
		command := "cd " + harness.ShellQuote(other) + " && pwd"
		input, _ := json.Marshal(map[string]string{"command": command})
		server := startTurnServer(t, func(request []byte, seq int) (fakellm.Turn, bool) {
			if seq == 0 {
				return fakellm.Turn{Tool: &fakellm.ToolCall{ID: "toolu_gap_cwd", Name: "Bash", Input: input}}, true
			}
			return fakellm.Turn{Text: "DONE_AFTER_CWD"}, true
		})
		env.runGapClaude(t, claude, server.URL(), "DONE_AFTER_CWD")
		record := findRecord(t, env.spoolRecords(t), "claude-code", "CwdChanged")
		if record.Fields["new_cwd"] == "" || record.Fields["old_cwd"] == "" {
			t.Fatalf("CwdChanged 缺少 old/new cwd: %+v", record.Fields)
		}
	})
	t.Run("file-changed", func(t *testing.T) {
		env := startClaudeLifecycle(t, claude, agent, "gap-file-changed")
		watched := filepath.Join(env.workDir, "CLAUDE.md")
		command := "printf 'axivow-fixture\\n' >> " + harness.ShellQuote(watched) + " && sleep 4"
		input, _ := json.Marshal(map[string]string{"command": command})
		server := startTurnServer(t, func(request []byte, seq int) (fakellm.Turn, bool) {
			if seq == 0 {
				return fakellm.Turn{Tool: &fakellm.ToolCall{ID: "toolu_gap_file", Name: "Bash", Input: input}}, true
			}
			return fakellm.Turn{Text: "DONE_AFTER_FILE"}, true
		})
		env.runGapClaude(t, claude, server.URL(), "DONE_AFTER_FILE")
		record := findRecord(t, env.spoolRecords(t), "claude-code", "FileChanged")
		if !strings.HasSuffix(fmt.Sprint(record.Fields["file_path"]), "CLAUDE.md") {
			t.Fatalf("FileChanged 的 file_path 不是受监视文件: %+v", record.Fields)
		}
	})
	t.Run("config-change", func(t *testing.T) {
		env := startClaudeLifecycle(t, claude, agent, "gap-config-change")
		input, _ := json.Marshal(map[string]string{"command": "sleep 8"})
		server := startTurnServer(t, func(request []byte, seq int) (fakellm.Turn, bool) {
			if seq == 0 {
				return fakellm.Turn{Tool: &fakellm.ToolCall{ID: "toolu_gap_config", Name: "Bash", Input: input}}, true
			}
			return fakellm.Turn{Text: "DONE_AFTER_CONFIG"}, true
		})
		cmd := env.rawClaudeCommand(t, claude, server.URL(), "Wait while the fixture updates settings.")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		waitForSpoolEvent(t, env.spoolPath, "SessionStart")
		rewriteSettings(t, env.settings, map[string]any{"axivowConfigProbe": "1"})
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Wait(); err != nil {
			t.Fatalf("配置变更回合失败: %v\n%s", err, stderr.String())
		}
		findRecord(t, env.spoolRecords(t), "claude-code", "ConfigChange")
	})
	t.Run("task-events", func(t *testing.T) {
		env := startClaudeLifecycle(t, claude, agent, "gap-task-events")
		create, _ := json.Marshal(map[string]string{"subject": "axivow-gap-task", "description": "fixture"})
		update, _ := json.Marshal(map[string]string{"taskId": "1", "status": "completed"})
		server := startTurnServer(t, func(request []byte, seq int) (fakellm.Turn, bool) {
			switch seq {
			case 0:
				return fakellm.Turn{Tool: &fakellm.ToolCall{ID: "toolu_gap_task_create", Name: "TaskCreate", Input: create}}, true
			case 1:
				return fakellm.Turn{Tool: &fakellm.ToolCall{ID: "toolu_gap_task_update", Name: "TaskUpdate", Input: update}}, true
			default:
				return fakellm.Turn{Text: "DONE_AFTER_TASKS"}, true
			}
		})
		stdout, stderr, err := env.claudeCommand(t, claude, server.URL(), "Create and complete a fixture task.",
			"--allowedTools", "TaskCreate,TaskUpdate")
		if err != nil || !strings.Contains(stdout, "DONE_AFTER_TASKS") {
			t.Fatalf("任务事件回合失败: %v\n%s\n%s", err, stdout, stderr)
		}
		records := env.spoolRecords(t)
		created := findRecord(t, records, "claude-code", "TaskCreated")
		findRecord(t, records, "claude-code", "TaskCompleted")
		if created.Fields["task_subject"] != "axivow-gap-task" {
			t.Fatalf("TaskCreated 缺少任务主题: %+v", created.Fields)
		}
	})
	t.Run("stop-failure", func(t *testing.T) {
		env := startClaudeLifecycle(t, claude, agent, "gap-stop-failure")
		server := startTurnServer(t, func([]byte, int) (fakellm.Turn, bool) {
			return fakellm.Turn{StatusCode: 429}, true
		})
		cmd := env.rawClaudeCommand(t, claude, server.URL(), "Trigger an API error.")
		cmd.Env = harness.SetEnv(cmd.Env, "CLAUDE_CODE_MAX_RETRIES", "0")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err == nil {
			t.Fatal("API 429 时 claude 应返回非零退出码")
		}
		record := findRecord(t, env.spoolRecords(t), "claude-code", "StopFailure")
		if record.Fields["error"] != "rate_limit" {
			t.Fatalf("StopFailure 的 error 字段 = %v，期望 rate_limit", record.Fields["error"])
		}
	})
	t.Run("elicitation", func(t *testing.T) {
		env := startClaudeLifecycle(t, claude, agent, "gap-elicitation")
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		mcpConfig := filepath.Join(t.TempDir(), "mcp.json")
		config, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{
			"fake": map[string]any{
				"command": exe,
				"args":    []string{"-test.run=^TestFakeMCPHelperProcess$"},
				"env":     map[string]string{"AXIVOW_FAKE_MCP": "1"},
			},
		}})
		harness.WriteFile(t, mcpConfig, string(config)+"\n", 0o600)
		// MCP server 在客户端启动后异步连接，首个请求的工具快照里还没有
		// mcp__fake__ask。以“请求体中包含该工具声明”作为真正可调用的信号：
		// 之前的回合返回 Bash 预热调用，直到客户端把 MCP 工具列入工具表。
		warmup, _ := json.Marshal(map[string]string{"command": "echo axivow-mcp-warmup"})
		// 回合严格串行：发起 MCP 调用后，后续请求都返回最终文本。
		issuedMCP := false
		server := startTurnServer(t, func(request []byte, seq int) (fakellm.Turn, bool) {
			if issuedMCP {
				return fakellm.Turn{Text: "DONE_AFTER_ELICITATION"}, true
			}
			if bytes.Contains(request, []byte("mcp__fake__ask")) {
				issuedMCP = true
				return fakellm.Turn{Tool: &fakellm.ToolCall{ID: "toolu_gap_mcp", Name: "mcp__fake__ask", Input: json.RawMessage(`{}`)}}, true
			}
			if seq >= 6 {
				return fakellm.Turn{Text: "DONE_WITHOUT_MCP"}, true
			}
			return fakellm.Turn{Tool: &fakellm.ToolCall{
				ID:    fmt.Sprintf("toolu_gap_warmup_%d", seq),
				Name:  "Bash",
				Input: warmup,
			}}, true
		})
		stdout, stderr, err := env.claudeCommand(t, claude, server.URL(), "Ask the fake MCP tool.",
			"--mcp-config", mcpConfig, "--allowedTools", "mcp__fake__ask")
		if err != nil || !strings.Contains(stdout, "DONE_AFTER_ELICITATION") {
			t.Fatalf("elicitation 回合未完成: %v\n%s\n%s", err, stdout, stderr)
		}
		records := env.spoolRecords(t)
		elicitation := findRecord(t, records, "claude-code", "Elicitation")
		if elicitation.Fields["mcp_server_name"] != "fake" {
			t.Fatalf("Elicitation 缺少 MCP server 名: %+v", elicitation.Fields)
		}
		result := findRecord(t, records, "claude-code", "ElicitationResult")
		if result.Fields["action"] != "cancel" {
			t.Fatalf("headless 无应答的 ElicitationResult 应为 cancel，实际 %+v", result.Fields)
		}
		notification := findRecord(t, records, "claude-code", "Notification")
		if notification.Fields["notification_type"] != "elicitation_response" {
			t.Fatalf("Notification 类型 = %v，期望 elicitation_response", notification.Fields["notification_type"])
		}
	})
	t.Run("post-compact", func(t *testing.T) {
		env := startClaudeLifecycle(t, claude, agent, "gap-post-compact")
		for _, prompt := range []string{"Remember alpha.", "Remember beta.", "Remember gamma."} {
			server := startTurnServer(t, func([]byte, int) (fakellm.Turn, bool) {
				return fakellm.Turn{Text: "ACK"}, true
			})
			if _, stderr, err := env.claudeCommand(t, claude, server.URL(), prompt, "--continue"); err != nil {
				t.Fatalf("建立压缩历史失败: %v\n%s", err, stderr)
			}
		}
		server := startTurnServer(t, func(request []byte, _ int) (fakellm.Turn, bool) {
			if bytes.Contains(request, []byte("summary")) || bytes.Contains(request, []byte("condens")) {
				return fakellm.Turn{Text: "SUMMARY: alpha beta gamma"}, true
			}
			return fakellm.Turn{Text: "ACK_COMPACT"}, true
		})
		if _, stderr, err := env.claudeCommand(t, claude, server.URL(), "/compact", "--continue"); err != nil {
			t.Fatalf("压缩回合失败: %v\n%s", err, stderr)
		}
		records := env.spoolRecords(t)
		findRecord(t, records, "claude-code", "PreCompact")
		findRecord(t, records, "claude-code", "PostCompact")
	})
	t.Run("directory-added", func(t *testing.T) {
		env := startClaudeLifecycle(t, claude, agent, "gap-directory-added")
		added := filepath.Join(env.workDir, "added-dir")
		if err := os.MkdirAll(added, 0o755); err != nil {
			t.Fatal(err)
		}
		server := startTurnServer(t, func([]byte, int) (fakellm.Turn, bool) {
			return fakellm.Turn{Text: "DONE_AFTER_DIRECTORY"}, true
		})
		cmd := env.streamJSONClaudeCommand(t, claude, server.URL())
		stdin, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		user := []byte(`{"type":"user","message":{"role":"user","content":[{"type":"text","text":"Wait while the SDK registers a directory."}]}}` + "\n")
		if _, err := stdin.Write(user); err != nil {
			t.Fatal(err)
		}
		waitForSpoolEvent(t, env.spoolPath, "SessionStart")
		// register_repo_root 只在会话存活期间生效，DirectoryAdded 在注册
		// 工作目录并刷新沙箱配置后派发。
		request, _ := json.Marshal(map[string]any{
			"type":       "control_request",
			"request_id": "dir1",
			"request": map[string]any{
				"subtype":          "register_repo_root",
				"directory":        added,
				"reload_claude_md": true,
			},
		})
		time.Sleep(500 * time.Millisecond)
		if _, err := stdin.Write(append(request, '\n')); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Second)
		_ = stdin.Close()
		if err := cmd.Wait(); err != nil {
			t.Fatalf("目录注册回合失败: %v\n%s\n%s", err, stdout.String(), stderr.String())
		}
		record := findRecord(t, env.spoolRecords(t), "claude-code", "DirectoryAdded")
		if !strings.HasSuffix(fmt.Sprint(record.Fields["directory"]), "added-dir") {
			t.Fatalf("DirectoryAdded 的 directory 不正确: %+v", record.Fields)
		}
		if record.Fields["source"] != "register_repo_root" {
			t.Fatalf("DirectoryAdded 的 source = %v，期望 register_repo_root", record.Fields["source"])
		}
	})
}

func startTurnServer(t *testing.T, selectTurn func(request []byte, seq int) (fakellm.Turn, bool)) *fakellm.Server {
	t.Helper()
	server, err := fakellm.Start(fakellm.Script{Model: fakeModel, SelectTurn: selectTurn})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	return server
}

// runGapClaude 运行一次 headless 回合并校验模型最终文本，不复用
// runClaude 的固定结果文本。
func (e *e2eEnv) runGapClaude(t *testing.T, claude harness.ClaudeCommand, baseURL, want string) {
	t.Helper()
	stdout, stderr, err := e.claudeCommand(t, claude, baseURL, "Run the fixture tool, then finish.")
	if err != nil || !strings.Contains(stdout, want) {
		t.Fatalf("claude 回合未完成（期望 %s）: %v\n%s\n%s", want, err, stdout, stderr)
	}
}

// rawClaudeCommand 与 claudeCommand 参数一致，但返回未启动的进程，
// 供需要在会话存活期间从外部修改配置的用例使用。
func (e *e2eEnv) rawClaudeCommand(t *testing.T, claude harness.ClaudeCommand, baseURL, prompt string, extra ...string) *exec.Cmd {
	t.Helper()
	args := []string{
		"-p", prompt,
		"--permission-mode", "default",
		"--allowedTools", "Bash",
		"--output-format", "json",
		"--model", fakeModel,
	}
	args = append(append([]string{}, claude.Args...), args...)
	args = append(args, extra...)
	cmd := exec.Command(claude.Path, args...)
	cmd.Dir = e.workDir
	cmd.Env = harness.SetEnv(harness.IsolatedEnv(t, e.home, e.claudeDir), "ANTHROPIC_BASE_URL", baseURL)
	cmd.Env = harness.SetEnv(cmd.Env, "ANTHROPIC_API_KEY", "axivow-local-test-only")
	return cmd
}

// streamJSONClaudeCommand 启动 SDK stream-json 会话，供需要发送 control_request
// 的用例使用。输入由调用方写入 stdin；会话在 stdin 关闭后退出。
func (e *e2eEnv) streamJSONClaudeCommand(t *testing.T, claude harness.ClaudeCommand, baseURL string) *exec.Cmd {
	t.Helper()
	args := []string{
		"-p",
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--verbose",
		"--model", fakeModel,
	}
	args = append(append([]string{}, claude.Args...), args...)
	cmd := exec.Command(claude.Path, args...)
	cmd.Dir = e.workDir
	cmd.Env = harness.SetEnv(harness.IsolatedEnv(t, e.home, e.claudeDir), "ANTHROPIC_BASE_URL", baseURL)
	cmd.Env = harness.SetEnv(cmd.Env, "ANTHROPIC_API_KEY", "axivow-local-test-only")
	return cmd
}

// waitForSpoolEvent 等待 spool 中出现指定原生事件，最多 8 秒。
func waitForSpoolEvent(t *testing.T, spool, event string) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(spool)
		if err == nil && bytes.Contains(data, []byte(`"native_event_name":"`+event+`"`)) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("等待 spool 事件 %s 超时", event)
}

// rewriteSettings 保留既有 hooks 与未知字段，只追加/覆盖一个顶层键。
func rewriteSettings(t *testing.T, path string, values map[string]any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	for key, value := range values {
		root[key] = value
	}
	updated, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	harness.WriteFile(t, path, string(updated)+"\n", 0o600)
}
