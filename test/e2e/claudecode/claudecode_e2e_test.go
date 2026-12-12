// Package claudecode_test 实现 L3 端到端测试：真实 Claude Code + fake 模型 +
// 真实 axivow-agent Hook。
//
// 为什么不需要真实模型：本测试验证的是端点侧链路（Claude Code 是否执行 Hook、
// Hook 进程是否收到官方 stdin JSON、axivow-agent 是否写出决策与 spool 事件、
// 客户端是否按决策继续/停止工具），不验证模型能力。因此把 /v1/messages 替换为
// 本地 fake 服务，用脚本化回合触发一次真实的 Bash 工具调用即可覆盖完整回合。
package claudecode_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/test/e2e/harness"
	"github.com/UzJu/Axivow/test/tools/fakellm"
)

const (
	// fakeModel 必须与 fake 脚本声明的模型一致，避免服务端按模型校验时失配。
	fakeModel     = "claude-sonnet-4-20250514"
	markerContent = "axivow-e2e"
)

// e2eEnv 是一次端到端用例的全部临时路径；全部位于 t.TempDir() 内，
// 不读写开发者真实 home 或真实 ~/.claude。
type e2eEnv struct {
	home        string
	claudeDir   string // CLAUDE_CONFIG_DIR
	workDir     string
	captureDir  string
	agentBin    string
	configPath  string
	settings    string
	spoolPath   string
	policyPath  string
	preCapture  string
	decisionRaw string
	marker      string
}

// newE2EEnv 创建隔离目录和 Axivow YAML。agentBin 由调用方传入，
// 以便同一用例复用一次构建结果。
func newE2EEnv(t *testing.T, agentBin string) *e2eEnv {
	t.Helper()
	base := t.TempDir()
	home := filepath.Join(base, "home")
	claudeDir := filepath.Join(home, ".claude")
	env := &e2eEnv{
		home:        home,
		claudeDir:   claudeDir,
		workDir:     filepath.Join(base, "work"),
		captureDir:  filepath.Join(base, "capture"),
		agentBin:    agentBin,
		configPath:  filepath.Join(base, "agent.yaml"),
		settings:    filepath.Join(claudeDir, "settings.json"),
		policyPath:  filepath.Join(base, "state", "policy.json"),
		spoolPath:   filepath.Join(base, "state", "events.jsonl"),
		preCapture:  filepath.Join(base, "capture", "pre.json"),
		decisionRaw: filepath.Join(base, "capture", "decision.json"),
		marker:      filepath.Join(base, "work", "marker.txt"),
	}
	for _, dir := range []string{env.home, env.claudeDir, env.workDir, env.captureDir, filepath.Join(base, "state")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("创建临时目录 %s 失败: %v", dir, err)
		}
	}
	// 与现有 integration 用例保持同一 YAML 形状：offline 不连 Backend，
	// 状态文件全部落在临时目录。
	config := fmt.Sprintf(`backend:
  offline: true
state:
  identity_dir: %q
  policy_cache_file: %q
  event_spool_file: %q
`, filepath.Join(base, "identity"), env.policyPath, env.spoolPath)
	harness.WriteFile(t, env.configPath, config, 0o600)
	return env
}

// installHook 写入只注册 PreToolUse 的 Claude Code settings。Hook 命令用
// tee 捕获官方 stdin JSON，再把它透传给 axivow-agent；agent 的 stdout
// 决策原样进入 Claude Code。captureDecision 为 true 时再追加一个 tee，
// 让测试也能读到决策（仍保持透传）。
func (e *e2eEnv) installHook(t *testing.T, captureDecision bool) {
	t.Helper()
	quotePath := func(path string) string { return harness.ShellQuote(filepath.ToSlash(path)) }
	command := fmt.Sprintf("tee %s | %s hook --agent claude-code --config %s",
		quotePath(e.preCapture), quotePath(e.agentBin), quotePath(e.configPath))
	if captureDecision {
		command += " | tee " + quotePath(e.decisionRaw)
	}
	settings := map[string]any{
		"hooks": map[string]any{
			"PreToolUse": []map[string]any{{
				"matcher": "*",
				"hooks": []map[string]any{{
					"type":    "command",
					"command": command,
				}},
			}},
		},
	}
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		t.Fatalf("序列化 settings 失败: %v", err)
	}
	harness.WriteFile(t, e.settings, string(data)+"\n", 0o600)
}

// script 构造两回合 fake 脚本：第 1 回合发起一次 Bash 工具调用，第 2 回合
// 在收到 tool_result 后输出终止文本。
func (e *e2eEnv) script(t *testing.T) fakellm.Script {
	t.Helper()
	command := "echo " + markerContent + " > " + harness.ShellQuote(filepath.ToSlash(e.marker))
	input, err := json.Marshal(map[string]string{"command": command})
	if err != nil {
		t.Fatalf("序列化 tool_input 失败: %v", err)
	}
	return fakellm.Script{
		Model: fakeModel,
		Turns: []fakellm.Turn{
			{
				Text: "执行脚本化命令。",
				Tool: &fakellm.ToolCall{ID: "toolu_e2e_marker", Name: "Bash", Input: input},
			},
			{Text: "DONE_AFTER_TOOL"},
		},
	}
}

// claudeJSON 是 `claude -p --output-format json` 的最小结果结构。
type claudeJSON struct {
	Result  string `json:"result"`
	IsError bool   `json:"is_error"`
	Subtype string `json:"subtype"`
}

// runClaude 在隔离环境里运行一次 headless Claude Code，返回解析后的结果。
func (e *e2eEnv) runClaude(t *testing.T, claude harness.ClaudeCommand, baseURL string) claudeJSON {
	t.Helper()
	stdout, stderr, err := e.claudeCommand(t, claude, baseURL, "L3 e2e：执行脚本化命令并结束。")
	if err != nil {
		t.Fatalf("claude 运行失败: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	var out claudeJSON
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatalf("claude 输出不是合法 JSON: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}
	if out.IsError {
		t.Fatalf("claude 报告 is_error=true（subtype=%q）: %s", out.Subtype, out.Result)
	}
	return out
}

func (e *e2eEnv) claudeCommand(t *testing.T, claude harness.ClaudeCommand, baseURL, prompt string, extra ...string) (string, string, error) {
	t.Helper()
	env := harness.IsolatedEnv(t, e.home, e.claudeDir)
	env = harness.SetEnv(env, "ANTHROPIC_BASE_URL", baseURL)
	// /model 等命令会先做一次模型校验请求；没有可解析的认证方式时 CLI 会在
	// 调用本地 fake 端点前就拒绝。值只用于本地 fake 端点。
	env = harness.SetEnv(env, "ANTHROPIC_API_KEY", "axivow-local-test-only")
	if runtime.GOOS == "windows" {
		gitBash := os.Getenv("AXIVOW_TEST_GIT_BASH")
		if !filepath.IsAbs(gitBash) {
			t.Fatal("Windows 版本矩阵需要 Git Bash 的绝对路径")
		}
		env = harness.SetEnv(env, "CLAUDE_CODE_GIT_BASH_PATH", gitBash)
		env = harness.SetEnv(env, "CLAUDE_CODE_USE_POWERSHELL_TOOL", "0")
	}
	args := []string{
		"-p", prompt,
		"--permission-mode", "default",
		"--allowedTools", "Bash",
		"--output-format", "json",
		"--model", fakeModel,
	}
	args = append(append([]string{}, claude.Args...), args...)
	return harness.RunCmd(t, e.workDir, env, "", claude.Path, append(args, extra...)...)
}

// preCaptureJSON 是测试捕获到的 PreToolUse stdin 关键字段。
type preCaptureJSON struct {
	HookEventName string `json:"hook_event_name"`
	SessionID     string `json:"session_id"`
	ToolName      string `json:"tool_name"`
	ToolUseID     string `json:"tool_use_id"`
	ToolInput     struct {
		Command string `json:"command"`
	} `json:"tool_input"`
}

// readPreCapture 解析 tee 捕获的 PreToolUse 原始 stdin。
func (e *e2eEnv) readPreCapture(t *testing.T) preCaptureJSON {
	t.Helper()
	data, err := os.ReadFile(e.preCapture)
	if err != nil {
		t.Fatalf("读取 PreToolUse 捕获失败: %v", err)
	}
	var pre preCaptureJSON
	if err := json.Unmarshal(data, &pre); err != nil {
		t.Fatalf("PreToolUse 捕获不是合法 JSON: %v\n%s", err, data)
	}
	return pre
}

// eventRecord 是 spool JSONL 的最小读取结构；字段名与
// agent/internal/runtime.EventRecord 的线上格式一致，测试不 import 内部类型。
type eventRecord struct {
	EventID         string          `json:"event_id"`
	NativeEventName string          `json:"native_event_name"`
	AgentProduct    string          `json:"agent_product"`
	AdapterVersion  string          `json:"adapter_version"`
	Surface         string          `json:"surface"`
	SessionID       string          `json:"session_id"`
	SessionSource   string          `json:"session_id_source"`
	AgentInstanceID string          `json:"agent_instance_id"`
	Fields          map[string]any  `json:"fields"`
	Raw             json.RawMessage `json:"raw"`
	Coverage        []struct {
		Path   string `json:"field_path"`
		State  string `json:"state"`
		Reason string `json:"reason"`
	} `json:"field_coverage"`
}

// spoolRecords 读取整个 spool JSONL；文件不存在返回 nil。
func (e *e2eEnv) spoolRecords(t *testing.T) []eventRecord {
	t.Helper()
	data, err := os.ReadFile(e.spoolPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("读取 spool 失败: %v", err)
	}
	var records []eventRecord
	for _, line := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var rec eventRecord
		if err := json.Unmarshal(line, &rec); err != nil {
			t.Fatalf("spool 行不是合法 JSON: %v (%s)", err, line)
		}
		records = append(records, rec)
	}
	return records
}

// findRecord 按产品与原生事件名查找 spool 记录；找不到直接失败。
func findRecord(t *testing.T, records []eventRecord, product, name string) eventRecord {
	t.Helper()
	for _, rec := range records {
		if rec.AgentProduct == product && rec.NativeEventName == name {
			return rec
		}
	}
	t.Fatalf("spool 中缺少 product=%q event=%q 的记录: %+v", product, name, records)
	return eventRecord{}
}

// snapshotUserClaudeSettings 读取真实用户 ~/.claude/settings.json 的内容，
// 用于确认用例没有改写真实配置。只检查该文件而不是整个 ~/.claude 目录：
// 当前 Claude Code 会话本身会并发写 transcripts/stats，全目录比较会误报。
func snapshotUserClaudeSettings(t *testing.T) []byte {
	t.Helper()
	realHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("获取真实 home 失败: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(realHome, ".claude", "settings.json"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("读取真实 ~/.claude/settings.json 失败: %v", err)
	}
	return data
}

// assertUserClaudeUntouched 对比测试前后真实用户配置。
func assertUserClaudeUntouched(t *testing.T, before []byte) {
	t.Helper()
	after := snapshotUserClaudeSettings(t)
	if !bytes.Equal(before, after) {
		t.Fatal("测试期间真实 ~/.claude/settings.json 被修改")
	}
}

// assertToolResult 检查客户端回传的是本次工具调用，同时允许版本各自进行
// token 计数等额外请求。
func assertToolResult(t *testing.T, server *fakellm.Server, expected string) {
	t.Helper()
	for _, req := range server.Requests() {
		if req.Path == "/v1/messages" && bytes.Contains(req.Body, []byte(`"tool_result"`)) &&
			bytes.Contains(req.Body, []byte("toolu_e2e_marker")) && bytes.Contains(req.Body, []byte(expected)) {
			return
		}
	}
	t.Fatalf("客户端未向假模型回传包含 %q 的工具调用结果", expected)
}

// TestClaudeCodeObserveRoundTrip 覆盖 L3 主链路：
// 真实 Claude Code 读取临时用户配置里的 PreToolUse Hook → Hook 进程收到官方
// stdin JSON 并透传给 axivow-agent → 工具真实执行 → 第二回合把 tool_result
// 发回 fake 模型并结束；同时断言 spool 中出现 claude-code 的 PreToolUse 事件。
func TestClaudeCodeObserveRoundTrip(t *testing.T) {
	t.Parallel()
	claudePath := harness.RequireClaude(t)
	agentBin := harness.BuildAgent(t)
	userSettingsBefore := snapshotUserClaudeSettings(t)

	env := newE2EEnv(t, agentBin)
	env.installHook(t, false)

	srv, err := fakellm.Start(env.script(t))
	if err != nil {
		t.Fatalf("启动 fake 模型端点失败: %v", err)
	}
	t.Cleanup(srv.Close)

	out := env.runClaude(t, claudePath, srv.URL())
	if out.Result != "DONE_AFTER_TOOL" {
		t.Fatalf("result = %q，期望 DONE_AFTER_TOOL（完整回合未被 fake 脚本结束）", out.Result)
	}

	// 工具真的执行了：marker 文件由第 1 回合的 Bash 工具写出。
	marker, err := os.ReadFile(env.marker)
	if err != nil {
		t.Fatalf("工具未执行，marker 读取失败: %v", err)
	}
	if strings.TrimSpace(string(marker)) != markerContent {
		t.Fatalf("marker 内容 = %q，期望 %q", marker, markerContent)
	}

	// Hook 的 stdin 是 Claude Code 官方载荷：工具名与 tool_input 必须完整。
	pre := env.readPreCapture(t)
	if pre.HookEventName != "PreToolUse" {
		t.Fatalf("hook_event_name = %q，期望 PreToolUse", pre.HookEventName)
	}
	if pre.ToolName != "Bash" {
		t.Fatalf("tool_name = %q，期望 Bash", pre.ToolName)
	}
	if !strings.Contains(pre.ToolInput.Command, markerContent) || !strings.Contains(pre.ToolInput.Command, "marker.txt") {
		t.Fatalf("tool_input.command = %q，未包含预期标记命令", pre.ToolInput.Command)
	}
	if pre.SessionID == "" {
		t.Fatal("官方 Hook 载荷缺少 session_id")
	}

	// spool 中出现 claude-code 的 PreToolUse 观察事件，且字段与捕获一致。
	records := env.spoolRecords(t)
	obs := findRecord(t, records, "claude-code", "PreToolUse")
	if obs.SessionID != pre.SessionID {
		t.Fatalf("spool session_id = %q，期望 %q", obs.SessionID, pre.SessionID)
	}
	if obs.Fields["tool_name"] != "Bash" {
		t.Fatalf("spool tool_name = %v，期望 Bash", obs.Fields["tool_name"])
	}
	input, ok := obs.Fields["tool_input"].(map[string]any)
	if !ok {
		t.Fatalf("spool tool_input 类型错误: %v", obs.Fields["tool_input"])
	}
	if command, _ := input["command"].(string); !strings.Contains(command, markerContent) {
		t.Fatalf("spool tool_input.command = %q，未包含标记命令", command)
	}
	if obs.AdapterVersion == "" || obs.AgentInstanceID == "" {
		t.Fatalf("adapter_version/agent_instance_id 不能为空: %+v", obs)
	}

	assertToolResult(t, srv, "")

	assertUserClaudeUntouched(t, userSettingsBefore)
}

// hookDecision 是 axivow-agent 写回 Claude Code 的 PreToolUse 决策。
type hookDecision struct {
	SystemMessage      string `json:"systemMessage"`
	HookSpecificOutput *struct {
		HookEventName            string `json:"hookEventName"`
		PermissionDecision       string `json:"permissionDecision"`
		PermissionDecisionReason string `json:"permissionDecisionReason"`
	} `json:"hookSpecificOutput"`
}

// TestClaudeCodeBlockPreToolUse 用临时 HOME 中的 Axivow 自保护目录触发
// PreToolUse deny，确认真实客户端阻止写文件并回传拒绝原因。
//
// 产品语义说明：Claude Code 的 PreToolUse 是已验证的同步控制点，因此 spool
// 中 execution_status 为 "enforced"；其他不回执决策是否生效的产品才用
// "emitted_deny"/"emitted_redact"。即便如此，"enforced" 仍只是端点侧标签，
// 不代表 Backend 已下发确认，所以本测试同时以 marker 不存在作为客户端实际
// 未执行工具的独立证据。
func TestClaudeCodeBlockPreToolUse(t *testing.T) {
	t.Parallel()
	claudePath := harness.RequireClaude(t)
	agentBin := harness.BuildAgent(t)
	userSettingsBefore := snapshotUserClaudeSettings(t)

	env := newE2EEnv(t, agentBin)
	// The fixture is a nonexistent config path under the temporary HOME.
	// The guard protects Axivow config names there before the first write.
	env.marker = filepath.Join(env.home, ".axivow", "agent.yaml")
	if err := os.MkdirAll(filepath.Dir(env.marker), 0o700); err != nil {
		t.Fatal(err)
	}
	env.installHook(t, true)

	srv, err := fakellm.Start(env.script(t))
	if err != nil {
		t.Fatalf("启动 fake 模型端点失败: %v", err)
	}
	t.Cleanup(srv.Close)

	env.runClaude(t, claudePath, srv.URL())

	// Hook 决策必须是 deny，并带 Axivow Security 归因。
	raw, err := os.ReadFile(env.decisionRaw)
	if err != nil {
		t.Fatalf("读取 Hook 决策失败: %v", err)
	}
	var decision hookDecision
	if err := json.Unmarshal(raw, &decision); err != nil {
		t.Fatalf("Hook 决策不是合法 JSON: %v\n%s", err, raw)
	}
	if decision.HookSpecificOutput == nil {
		t.Fatalf("Hook 决策缺少 hookSpecificOutput: %s", raw)
	}
	if decision.HookSpecificOutput.PermissionDecision != "deny" {
		t.Fatalf("permissionDecision = %q，期望 deny: %s", decision.HookSpecificOutput.PermissionDecision, raw)
	}
	if decision.HookSpecificOutput.PermissionDecisionReason == "" {
		t.Fatalf("deny 决策缺少 permissionDecisionReason: %s", raw)
	}
	if !strings.Contains(decision.SystemMessage, "Axivow Security") {
		t.Fatalf("systemMessage 缺少 Axivow Security 标识: %s", raw)
	}
	if _, err := os.Stat(env.marker); !os.IsNotExist(err) {
		t.Fatalf("自保护 deny 后仍可访问目标文件（stat err=%v）", err)
	}
	assertToolResult(t, srv, "Axivow Security")

	// spool 记录与真实输出一致：Claude Code 同步控制点记录 enforced。
	// 注意不要照搬其他产品的 emitted_deny 文案。
	records := env.spoolRecords(t)
	obs := findRecord(t, records, "claude-code", "PreToolUse")
	dec := findRecord(t, records, "claude-code", "AxivowPolicyDecision")
	if dec.Fields["execution_status"] != "enforced" {
		t.Fatalf("execution_status = %v，期望 enforced", dec.Fields["execution_status"])
	}
	if dec.Fields["action"] != "denied" {
		t.Fatalf("action = %v，期望 denied", dec.Fields["action"])
	}
	if dec.Fields["control_point"] != "PreToolUse" || dec.Fields["rule_id"] != "self-protection" {
		t.Fatalf("决定记录字段错误: %v", dec.Fields)
	}
	if dec.Fields["target_event_id"] != obs.EventID {
		t.Fatalf("target_event_id = %v，期望 %q", dec.Fields["target_event_id"], obs.EventID)
	}

	assertUserClaudeUntouched(t, userSettingsBefore)
}
