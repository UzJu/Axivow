package agentclients_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/test/e2e/harness"
	"github.com/UzJu/Axivow/test/tools/fakellm"
)

// configureCline 写入本地 OpenAI 兼容 provider 并返回真实 CLI 参数。
// Cline CLI 始终加载 ~/.cline/hooks（默认目录），因此安装器与测试共用该位置。
func (run *clientRun) configureCline(t *testing.T, endpoint string) []string {
	t.Helper()
	configDir := filepath.Join(run.home, ".cline")
	run.env = harness.SetEnv(run.env, "CLINE_HOOKS_LOG_PATH", filepath.Join(filepath.Dir(run.spool), "cline-hooks.jsonl"))
	if stdout, stderr, err := run.cli(t, "auth", "openai-compatible", "-k", "axivow-local-test", "-m", model,
		"-b", endpoint+"/v1", "--config", configDir); err != nil {
		t.Fatalf("Cline provider 配置失败: %v\n%s\n%s", err, stdout, stderr)
	}
	return []string{
		"--config", configDir, "-P", "openai-compatible", "-m", model,
		"-k", "axivow-local-test", "--auto-approve", "true", "--json", testPrompt,
	}
}

// TestClineCLIHooks 覆盖真实 Cline CLI 3.0.76 的 ~/.cline/hooks 文件式 hook：
// 安装 Axivow 托管脚本后运行一次完整回合，断言 TaskStart、UserPromptSubmit、
// PreToolUse、PostToolUse、TaskComplete 五个事件进入 Axivow 队列。
func TestClineCLIHooks(t *testing.T) {
	if os.Getenv("AXIVOW_TEST_PRODUCT") != "cline" {
		t.Skip("Cline CLI 用例只在 cline 版本矩阵中运行")
	}
	run := startClientRun(t, false)
	if !hasRelease(run.version, 3, 0, 76) {
		t.Skipf("CLI 文件式 hook 验证基线为 3.0.76，实际 %s", run.version)
	}
	command := "echo " + markerText + " > " + harness.ShellQuote(filepath.ToSlash(run.marker))
	runInput, _ := json.Marshal(map[string]any{"command": command})
	exitInput, _ := json.Marshal(map[string]any{"summary": "AXIVOW CLINE DONE", "verified": true})
	server, err := fakellm.Start(fakellm.Script{
		Model: model,
		Turns: []fakellm.Turn{
			{Tool: &fakellm.ToolCall{ID: toolCallID, Name: "run_commands", Input: runInput}},
			{Tool: &fakellm.ToolCall{ID: "call_axivow_exit", Name: "submit_and_exit", Input: exitInput}},
			{Text: "AXIVOW_CLINE_DONE"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	args := run.configure(t, server.URL())
	run.manage(t, "install")
	if _, err := os.Stat(filepath.Join(run.home, ".cline", "hooks", "PreToolUse")); err != nil {
		t.Fatalf("安装器未写入 ~/.cline/hooks/PreToolUse: %v", err)
	}
	stdout, stderr, err := run.cli(t, args...)
	if err != nil {
		t.Fatalf("Cline CLI 回合失败: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	records := run.records(t)
	for _, name := range []string{"TaskStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "TaskComplete"} {
		findEvent(t, records, name, "")
	}
	value, err := os.ReadFile(run.marker)
	if err != nil || !containsMarker(value) {
		t.Fatalf("工具没有写出标记文件: err=%v data=%q", err, value)
	}
	run.auditHooks(t)
}

func containsMarker(data []byte) bool {
	for i := 0; i+len(markerText) <= len(data); i++ {
		if string(data[i:i+len(markerText)]) == markerText {
			return true
		}
	}
	return false
}
