package agentclients_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/UzJu/Axivow/test/tools/fakellm"
)

// codexAgentIDPattern 匹配 function_call_output 中已转义的 spawn_agent 结果。
var codexAgentIDPattern = regexp.MustCompile(`\\"agent_id\\":\\"([0-9a-fA-F-]+)\\"`)

// TestCodexLifecycleHooks 逐一触发 Codex 0.174.0 的额外生命周期事件。
// 用例只在专用 VM 中通过 agent-version-matrix.py 运行；每种子场景使用独立
// HOME、hooks.json 与事件队列，并核对 Axivow 队列中的原生事件名。
func TestCodexLifecycleHooks(t *testing.T) {
	if os.Getenv("AXIVOW_TEST_PRODUCT") != "codex" {
		t.Skip("Codex 生命周期用例只在 codex 版本矩阵中运行")
	}
	t.Run("subagent", func(t *testing.T) {
		run := startCodexLifecycle(t)
		// spawn_agent 之后的第一次工具结果是父会话回合，此时必须显式
		// wait_agent，否则父回合结束时子代理可能仍在运行，SubagentStop
		// 不会在进程退出前派发。
		var followUps atomic.Int32
		server := startCodexFixture(t, fakellm.Script{
			Model: "gpt-5",
			SelectTurn: func(request []byte, seq int) (fakellm.Turn, bool) {
				switch {
				case bytes.Contains(request, []byte(`"function_call_output"`)):
					if followUps.Add(1) == 1 {
						match := codexAgentIDPattern.FindSubmatch(request)
						if len(match) != 2 {
							return fakellm.Turn{Text: "AXIVOW_CODEX_PARENT_DONE"}, true
						}
						input, _ := json.Marshal(map[string]any{
							"targets": []string{string(match[1])}, "timeout_ms": 10000,
						})
						return fakellm.Turn{Tool: &fakellm.ToolCall{
							ID: "call_axivow_wait", Name: "wait_agent", Namespace: "multi_agent_v1", Input: input,
						}}, true
					}
					return fakellm.Turn{Text: "AXIVOW_CODEX_PARENT_DONE"}, true
				case bytes.Contains(request, []byte("AXIVOW_CODEX_CHILD_TASK")):
					return fakellm.Turn{Text: "AXIVOW_CODEX_CHILD_DONE"}, true
				case bytes.Contains(request, []byte(testPrompt)):
					input, _ := json.Marshal(map[string]any{
						"message": "AXIVOW_CODEX_CHILD_TASK", "fork_context": false,
					})
					return fakellm.Turn{Tool: &fakellm.ToolCall{
						ID: "call_axivow_spawn", Name: "spawn_agent", Namespace: "multi_agent_v1", Input: input,
					}}, true
				default:
					return fakellm.Turn{Text: "AXIVOW_CODEX_PARENT_DONE"}, true
				}
			},
		})
		args := run.configure(t, server.URL())
		run.manage(t, "install")
		stdout, stderr, err := run.cli(t, args...)
		if err != nil || !strings.Contains(stdout, "AXIVOW_CODEX_PARENT_DONE") {
			dumpCodexRequests(t, server, []byte("spawn"))
			t.Fatalf("Codex 子代理回合未完成: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
		}
		records := run.records(t)
		start := findEvent(t, records, "SubagentStart", "")
		stop := findEvent(t, records, "SubagentStop", "")
		if start.SessionID == "" || start.SessionID != stop.SessionID {
			t.Fatalf("子代理生命周期缺少父会话关联: %q, %q", start.SessionID, stop.SessionID)
		}
	})

	t.Run("compact", func(t *testing.T) {
		run := startCodexLifecycle(t)
		// 首回合写入大段上下文；第二回合以极小的自动压缩阈值 resume，
		// 迫使客户端在运行新回合前压缩历史并派发 PreCompact/PostCompact。
		large := strings.Repeat("axivow compact fixture context ", 8000)
		server := startCodexFixture(t, fakellm.Script{
			Model: "gpt-5",
			SelectTurn: func(request []byte, seq int) (fakellm.Turn, bool) {
				if seq == 0 {
					return fakellm.Turn{Text: "AXIVOW_CODEX_TURN_ONE " + large}, true
				}
				return fakellm.Turn{Text: "AXIVOW_CODEX_COMPACT_DONE"}, true
			},
		})
		args := run.configure(t, server.URL())
		run.manage(t, "install")
		if stdout, stderr, err := run.cli(t, args...); err != nil || !strings.Contains(stdout, "AXIVOW_CODEX_TURN_ONE") {
			t.Fatalf("Codex 压缩首回合失败: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
		}
		resume := []string{"--ask-for-approval", "never", "exec", "resume", "--last",
			"-c", "model_auto_compact_token_limit=1000", "--skip-git-repo-check",
			"--dangerously-bypass-hook-trust", "--json", "Continue the fixture."}
		stdout, stderr, _ := run.cli(t, resume...)
		records := run.records(t)
		findEvent(t, records, "PreCompact", "")
		findEvent(t, records, "PostCompact", "")
		t.Logf("Codex compact stdout:\n%s\nstderr:\n%s", stdout, stderr)
	})

	t.Run("interrupt", func(t *testing.T) {
		run := startCodexLifecycle(t)
		server := startCodexFixture(t, fakellm.Script{
			Model: "gpt-5",
			SelectTurn: func(request []byte, seq int) (fakellm.Turn, bool) {
				return fakellm.Turn{Text: "AXIVOW_CODEX_INTERRUPT_DONE", Delay: 5 * time.Second}, true
			},
		})
		args := run.configure(t, server.URL())
		run.manage(t, "install")
		cmd := exec.Command(run.command, append(append([]string{}, run.prefix...), args...)...)
		cmd.Dir = run.home
		cmd.Env = run.env
		cmd.Stdin = strings.NewReader("")
		var output bytes.Buffer
		cmd.Stdout = &output
		cmd.Stderr = &output
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
		}()
		if !waitForCodexRequest(t, server, 20*time.Second) {
			t.Fatalf("Codex 未在超时内发出模型请求:\n%s", output.String())
		}
		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			t.Fatalf("发送中断信号: %v", err)
		}
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case <-done:
		case <-time.After(20 * time.Second):
			_ = cmd.Process.Kill()
			t.Fatalf("中断后 Codex 未退出:\n%s", output.String())
		}
		findEvent(t, run.records(t), "Interrupt", "")
	})

	t.Run("permission-request", func(t *testing.T) {
		run := startCodexLifecycle(t)
		_, tool, input := run.tool(t)
		server := startCodexFixture(t, fakellm.Script{
			Model: "gpt-5",
			// require_escalated 让客户端产生真实审批请求（exec 下随后自动拒绝）。
			SelectTool: func(request []byte, tool fakellm.ToolCall) fakellm.ToolCall {
				tool = codexTool(request, tool)
				var input map[string]any
				if json.Unmarshal(tool.Input, &input) == nil {
					input["sandbox_permissions"] = "require_escalated"
					input["justification"] = "Axivow PermissionRequest hook fixture."
					tool.Input, _ = json.Marshal(input)
				}
				return tool
			},
			Turns: []fakellm.Turn{
				{Tool: &fakellm.ToolCall{ID: toolCallID, Name: tool, Input: input}},
				{Text: "AXIVOW_CODEX_PERMISSION_DONE"},
			},
		})
		args := run.configure(t, server.URL())
		// read-only 沙箱 + on-request：模型的写命令必须请求审批，从而触发
		// PermissionRequest；codex exec 会立即拒绝，用例只断言 Hook 已派发。
		for i, arg := range args {
			switch arg {
			case "never":
				args[i] = "on-request"
			case "danger-full-access":
				args[i] = "read-only"
			}
		}
		run.manage(t, "install")
		stdout, stderr, _ := run.cli(t, args...)
		t.Logf("Codex permission stdout:\n%s\nstderr:\n%s", stdout, stderr)
		findEvent(t, run.records(t), "PermissionRequest", "")
	})
}

func startCodexLifecycle(t *testing.T) *clientRun {
	t.Helper()
	run := startClientRun(t, false)
	if !hasRelease(run.version, 0, 174, 0) {
		t.Skipf("生命周期用例要求 Codex 0.174.0 或更新版本，实际 %s", run.version)
	}
	return run
}

func startCodexFixture(t *testing.T, script fakellm.Script) *fakellm.Server {
	t.Helper()
	server, err := fakellm.Start(script)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	return server
}

func waitForCodexRequest(t *testing.T, server *fakellm.Server, timeout time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if len(server.Requests()) > 0 {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

// dumpCodexRequests 在断言失败时输出包含关键字的请求片段与工具清单，
// 便于区分“工具名不被客户端接受”和“事件未派发”。
func dumpCodexRequests(t *testing.T, server *fakellm.Server, marker []byte) {
	t.Helper()
	for index, request := range server.Requests() {
		if at := bytes.Index(request.Body, marker); at >= 0 {
			start := at - 400
			if start < 0 {
				start = 0
			}
			end := at + 600
			if end > len(request.Body) {
				end = len(request.Body)
			}
			t.Logf("Codex request %d around %q: %s", index, marker, request.Body[start:end])
		}
	}
}
