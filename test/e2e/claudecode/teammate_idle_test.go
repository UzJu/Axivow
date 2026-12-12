// TeammateIdle 只能在交互式会话中派发：官方文档明确 `-p`/Agent SDK 不会创建
// teammate，命名的 subagent 会按普通 subagent 运行。本用例因此在 tmux 中启动
// 真实 Claude Code TUI，用 fakellm 脚本驱动一次 teammate 回合，断言
// TeammateIdle Hook 真实执行并写入 spool。
package claudecode_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/test/e2e/harness"
	"github.com/UzJu/Axivow/test/tools/fakellm"
)

const (
	// teammateAPIKey 只用于本地 fake 端点；Claude 会要求确认新 API Key，
	// 测试通过 .claude.json 的 customApiKeyResponses 预批准。
	teammateAPIKey = "axivow-local-test-only"
	teammatePrompt = "Spawn exactly one agent-team teammate named researcher. " +
		"Give it only this task: reply DONE_TEAMMATE and end your turn. Do not do anything else."
)

// TestClaudeCodeTeammateIdle 覆盖 agent teams 的 TeammateIdle 派发：
// 真实 TUI 创建 teammate → teammate 结束回合 → Hook 进程收到官方 stdin JSON
// 并透传给 axivow-agent → spool 出现 TeammateIdle 事件。
func TestClaudeCodeTeammateIdle(t *testing.T) {
	claudePath := harness.RequireClaude(t)
	tmuxPath, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux 不可用，无法驱动交互式 agent teams 用例")
	}
	// 2.1.33 引入 TeammateIdle；交互式 agent teams 需要 2.1.32+。
	agentBin := harness.BuildAgent(t)
	env := newE2EEnv(t, agentBin)
	installTeammateHook(t, env)
	writeTeammateClaudeConfig(t, env)

	srv, err := fakellm.Start(teammateScript())
	if err != nil {
		t.Fatalf("启动 fake 模型端点失败: %v", err)
	}
	t.Cleanup(srv.Close)

	socket := fmt.Sprintf("axivow-team-%d", os.Getpid())
	kill := func() { _ = exec.Command(tmuxPath, "-L", socket, "kill-server").Run() }
	t.Cleanup(kill)

	tmuxEnv := harness.SetEnv(harness.IsolatedEnv(t, env.home, env.claudeDir), "ANTHROPIC_BASE_URL", srv.URL())
	tmuxEnv = harness.SetEnv(tmuxEnv, "ANTHROPIC_API_KEY", teammateAPIKey)
	tmuxEnv = harness.SetEnv(tmuxEnv, "CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS", "1")

	capture := func() string {
		cmd := exec.Command(tmuxPath, "-L", socket, "capture-pane", "-p", "-t", "team")
		cmd.Env = tmuxEnv
		out, _ := cmd.CombinedOutput()
		return string(out)
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(tmuxPath, append([]string{"-L", socket}, args...)...)
		cmd.Env = tmuxEnv
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v 失败: %v\n%s", args, err, out)
		}
		return string(out)
	}

	command := claudeCommandLine(claudePath, fakeModel)
	command = fmt.Sprintf("cd %s && %s", harness.ShellQuote(filepath.ToSlash(env.workDir)), command)
	run("new-session", "-d", "-s", "team", "-x", "160", "-y", "48", command)

	waitTUIReady(t, capture, run)
	run("send-keys", "-t", "team", teammatePrompt)
	run("send-keys", "-t", "team", "Enter")

	payload := waitForFile(t, env.captureDir, "teammate-idle.jsonl", 120*time.Second)
	var idle struct {
		HookEventName string `json:"hook_event_name"`
		SessionID     string `json:"session_id"`
		AgentID       string `json:"agent_id"`
		AgentType     string `json:"agent_type"`
		TeammateName  string `json:"teammate_name"`
		TeamName      string `json:"team_name"`
	}
	if err := json.Unmarshal(payload, &idle); err != nil {
		t.Fatalf("TeammateIdle 捕获不是合法 JSON: %v\n%s", err, payload)
	}
	if idle.HookEventName != "TeammateIdle" {
		t.Fatalf("hook_event_name = %q，期望 TeammateIdle", idle.HookEventName)
	}
	if idle.TeammateName != "researcher" {
		t.Fatalf("teammate_name = %q，期望 researcher", idle.TeammateName)
	}
	if idle.TeamName == "" {
		t.Fatal("TeammateIdle 载荷缺少 team_name")
	}
	if idle.SessionID == "" || idle.AgentID == "" {
		t.Fatalf("TeammateIdle 载荷缺少 session_id/agent_id: %+v", idle)
	}

	records := env.spoolRecords(t)
	record := findRecord(t, records, "claude-code", "TeammateIdle")
	if record.SessionID != idle.SessionID {
		t.Fatalf("spool session_id = %q，期望 %q", record.SessionID, idle.SessionID)
	}
	if got := record.Fields["teammate_name"]; got != "researcher" {
		t.Fatalf("spool teammate_name = %#v，期望 researcher", got)
	}
	if got := record.Fields["team_name"]; got != idle.TeamName {
		t.Fatalf("spool team_name = %#v，期望 %q", got, idle.TeamName)
	}
}

// installTeammateHook 注册 TeammateIdle Hook，并用 tee 捕获官方 stdin JSON；
// settings.env 同时开启 agent teams（与客户端文档的启用方式一致）。
func installTeammateHook(t *testing.T, env *e2eEnv) {
	t.Helper()
	capture := filepath.Join(env.captureDir, "teammate-idle.jsonl")
	command := fmt.Sprintf("tee -a %s | %s hook --agent claude-code --config %s",
		harness.ShellQuote(filepath.ToSlash(capture)),
		harness.ShellQuote(filepath.ToSlash(env.agentBin)),
		harness.ShellQuote(filepath.ToSlash(env.configPath)))
	settings := map[string]any{
		"env": map[string]any{"CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS": "1"},
		"hooks": map[string]any{
			"TeammateIdle": []map[string]any{{
				"hooks": []map[string]any{{"type": "command", "command": command}},
			}},
		},
	}
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		t.Fatalf("序列化 settings 失败: %v", err)
	}
	harness.WriteFile(t, env.settings, string(data)+"\n", 0o600)
}

// writeTeammateClaudeConfig 预置首次启动状态：跳过 onboarding/信任对话框，
// 并批准本地 fake API Key。Claude Code 2.1.337 从 CLAUDE_CONFIG_DIR 下的
// .claude.json 读取这些状态（VM 实测），HOME 侧旧路径一并写入以兼容旧版本。
func writeTeammateClaudeConfig(t *testing.T, env *e2eEnv) {
	t.Helper()
	approved := teammateAPIKey
	if len(approved) > 20 {
		approved = approved[len(approved)-20:]
	}
	config := map[string]any{
		"numStartups":            8,
		"hasCompletedOnboarding": true,
		"theme":                  "dark",
		"customApiKeyResponses": map[string]any{
			"approved": []string{approved},
			"rejected": []string{},
		},
		"projects": map[string]any{
			filepath.ToSlash(env.workDir): map[string]any{
				"hasTrustDialogAccepted":        true,
				"hasCompletedProjectOnboarding": true,
				"allowedTools":                  []string{"Agent"},
			},
		},
	}
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatalf("序列化 Claude 配置失败: %v", err)
	}
	harness.WriteFile(t, filepath.Join(env.claudeDir, ".claude.json"), string(data), 0o600)
	harness.WriteFile(t, filepath.Join(env.home, ".claude.json"), string(data), 0o600)
}

// teammateScript 按请求内容选择回合：辅助请求返回 OK，不消耗脚本回合。
// 真实回合顺序是 lead 发起 Agent 工具、teammate 回复、lead 收到 tool_result。
func teammateScript() fakellm.Script {
	input, _ := json.Marshal(map[string]string{
		"description":   "team member",
		"prompt":        "Reply DONE_TEAMMATE and end your turn.",
		"subagent_type": "general-purpose",
		"name":          "researcher",
	})
	return fakellm.Script{
		Model: fakeModel,
		SelectTurn: func(request []byte, seq int) (fakellm.Turn, bool) {
			body := string(request)
			switch {
			case strings.Contains(body, `"tool_result"`):
				return fakellm.Turn{Text: "DONE_LEAD"}, true
			case strings.Contains(body, "Spawn exactly one agent-team teammate"):
				return fakellm.Turn{
					Text: "Spawning one teammate.",
					Tool: &fakellm.ToolCall{ID: "toolu_team_spawn", Name: "Agent", Input: input},
				}, true
			case strings.Contains(body, "DONE_TEAMMATE"):
				return fakellm.Turn{Text: "DONE_TEAMMATE"}, true
			default:
				return fakellm.Turn{Text: "OK"}, true
			}
		},
	}
}

// claudeCommandLine 把 RequireClaude 返回的命令还原成可交给 sh -c 的命令行。
func claudeCommandLine(claude harness.ClaudeCommand, model string) string {
	args := append(append([]string{}, claude.Args...), "--model", model)
	parts := []string{harness.ShellQuote(filepath.ToSlash(claude.Path))}
	for _, arg := range args {
		parts = append(parts, harness.ShellQuote(arg))
	}
	return strings.Join(parts, " ")
}

// waitTUIReady 等待 TUI 进入输入框，并处理首次启动的信任/API Key 对话框。
func waitTUIReady(t *testing.T, capture func() string, run func(...string) string) {
	t.Helper()
	deadline := time.Now().Add(45 * time.Second)
	for {
		pane := capture()
		switch {
		case strings.Contains(pane, "? for shortcuts"):
			return
		case strings.Contains(pane, "Do you want to use this API key"):
			run("send-keys", "-t", "team", "Up")
			run("send-keys", "-t", "team", "Enter")
		case strings.Contains(pane, "Yes, I trust this folder"):
			run("send-keys", "-t", "team", "Down")
			run("send-keys", "-t", "team", "Enter")
		}
		if time.Now().After(deadline) {
			t.Fatalf("Claude TUI 未在期限内就绪，pane:\n%s", pane)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// waitForFile 轮询目录下由 Hook 写入的捕获文件并返回其内容。
func waitForFile(t *testing.T, dir, name string, timeout time.Duration) []byte {
	t.Helper()
	path := filepath.Join(dir, name)
	deadline := time.Now().Add(timeout)
	for {
		if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
			return data
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待 %s 超时（至少一次 TeammateIdle 未派发）", name)
		}
		time.Sleep(time.Second)
	}
}
