// Package integration_test 用真实 axivow-agent 二进制验证 Cursor Hook adapter 的
// 跨进程黑盒链路：install/uninstall 写读 hooks.json 与集成状态，hook 子命令处理
// 原生 stdin 并写事件 spool。测试不 import agent/internal，所有断言都基于磁盘
// 上真实产生/保留的文件内容。
package integration_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

const (
	// cursorSecret 是注入到合成载荷里的测试凭证。用 TOKEN= 赋值形态包住，
	// 让内置 credential.password 规则可命中；断言 spool 中不出现原文。
	cursorSecret = "sk-test-abcdef123456"

	// cursorFixtureToolUseID / cursorFixtureConversationID 来自
	// agent/internal/adapter/cursor/testdata/hooks/pre_tool_use.json。
	cursorFixtureToolUseID       = "toolu_01J9Y7B4C5D6E7F8G9H0J1K2L3"
	cursorFixtureConversationID  = "3f6b1c8e-4a10-4c2d-9e35-7a8b9c0d1e2f"
	cursorFakeAgentVersionOutput = "3.22.12"
)

// cursorManagedEvents 是安装器声明的 21 个 Cursor 官方事件（契约数据，不是
// 生产代码 import）。测试逐项验证每个事件都恰好得到一个 Axivow 自有条目。
var cursorManagedEvents = []string{
	"sessionStart", "sessionEnd", "preToolUse", "postToolUse",
	"postToolUseFailure", "subagentStart", "subagentStop",
	"beforeShellExecution", "afterShellExecution",
	"beforeMCPExecution", "afterMCPExecution", "beforeReadFile",
	"afterFileEdit", "beforeSubmitPrompt", "preCompact", "stop",
	"afterAgentResponse", "afterAgentThought", "beforeTabFileRead",
	"afterTabFileEdit", "workspaceOpen",
}

var (
	cursorBuildOnce sync.Once
	cursorAgentBin  string
	cursorBuildErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if cursorAgentBin != "" {
		_ = os.RemoveAll(filepath.Dir(cursorAgentBin))
	}
	os.Exit(code)
}

// cursorRepoRoot 返回仓库根目录。go test 的工作目录是被测包目录。
func cursorRepoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("解析仓库根目录失败: %v", err)
	}
	return root
}

// cursorAgentBinary 构建一次真实二进制并复用；每个测试各自使用独立的临时
// HOME、配置与 spool。
func cursorAgentBinary(t *testing.T) string {
	t.Helper()
	cursorBuildOnce.Do(func() {
		dir, err := os.MkdirTemp("", "axivow-agent-e2e-*")
		if err != nil {
			cursorBuildErr = err
			return
		}
		bin := filepath.Join(dir, "axivow-agent")
		cmd := exec.Command("go", "build", "-o", bin, "./agent/cmd/axivow-agent")
		cmd.Dir = cursorRepoRoot(t)
		if out, err := cmd.CombinedOutput(); err != nil {
			cursorBuildErr = fmt.Errorf("构建 axivow-agent 失败: %w\n%s", err, out)
			return
		}
		cursorAgentBin = bin
	})
	if cursorBuildErr != nil {
		t.Fatalf("%v", cursorBuildErr)
	}
	return cursorAgentBin
}

// cursorEnv 是一个隔离的端点环境：临时 HOME、PATH（含假 cursor-agent）、
// YAML 配置与事件 spool 全部位于同一个临时目录。
type cursorEnv struct {
	dir       string
	home      string
	binDir    string
	stateDir  string
	config    string
	spool     string
	stateFile string
	hooksPath string
	env       []string
}

// newCursorEnv 准备 Unix-only 的黑盒环境。Windows 的 PowerShell 引号与 BOM
// 路径未验证，测试显式跳过而不是假装通过。
func newCursorEnv(t *testing.T) *cursorEnv {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Cursor Hook 黑盒测试依赖 POSIX 假 cursor-agent 脚本；Windows 未验证")
	}
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	binDir := filepath.Join(dir, "bin")
	stateDir := filepath.Join(dir, "state")
	for _, d := range []string{home, binDir, stateDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("创建目录 %s 失败: %v", d, err)
		}
	}
	// 假 cursor-agent 让版本探测不依赖真实安装。DetectVersion 通过 PATH 查找。
	write := filepath.Join(binDir, "cursor-agent")
	if err := os.WriteFile(write, []byte("#!/bin/sh\nprintf '%s\\n' "+cursorFakeAgentVersionOutput+"\n"), 0o755); err != nil {
		t.Fatalf("写入假 cursor-agent 失败: %v", err)
	}

	e := &cursorEnv{
		dir:       dir,
		home:      home,
		binDir:    binDir,
		stateDir:  stateDir,
		config:    filepath.Join(dir, "agent.yaml"),
		spool:     filepath.Join(stateDir, "events.jsonl"),
		stateFile: filepath.Join(stateDir, "cursor-integration.json"),
		hooksPath: filepath.Join(home, ".cursor", "hooks.json"),
	}
	configYAML := fmt.Sprintf(`backend:
  offline: true
state:
  identity_dir: %q
  policy_cache_file: %q
  event_spool_file: %q
discovery:
  workspace_roots: []
integrations:
  cursor:
    enabled: true
    scope: user
    project_roots: []
    hook_timeout_seconds: 10
    fail_closed: false
    redact_allow_updated_input: true
`,
		filepath.Join(stateDir, "identity"),
		filepath.Join(stateDir, "policy-cache.json"),
		e.spool,
	)
	if err := os.WriteFile(e.config, []byte(configYAML), 0o600); err != nil {
		t.Fatalf("写入配置失败: %v", err)
	}

	// 覆盖而不是追加 HOME/PATH：重复变量在子进程里可能保留旧值。
	e.env = cursorEnvWith(map[string]string{
		"HOME": home,
		"PATH": binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
	})
	return e
}

// cursorEnvWith 用 overrides 替换现有环境变量，避免重复条目。
func cursorEnvWith(overrides map[string]string) []string {
	out := make([]string, 0, len(os.Environ())+len(overrides))
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if _, replaced := overrides[key]; replaced {
			continue
		}
		out = append(out, kv)
	}
	for key, value := range overrides {
		out = append(out, key+"="+value)
	}
	return out
}

type cursorRun struct {
	stdout string
	stderr string
	code   int
}

func (e *cursorEnv) run(t *testing.T, stdin []byte, args ...string) cursorRun {
	t.Helper()
	cmd := exec.Command(cursorAgentBinary(t), args...)
	cmd.Dir = e.dir
	cmd.Env = e.env
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("执行 %v 失败: %v", args, err)
		}
		code = exitErr.ExitCode()
	}
	return cursorRun{stdout: stdout.String(), stderr: stderr.String(), code: code}
}

func (e *cursorEnv) install(t *testing.T) cursorRun {
	t.Helper()
	return e.run(t, nil, "install", "--agent", "cursor", "--config", e.config)
}

func (e *cursorEnv) uninstall(t *testing.T) cursorRun {
	t.Helper()
	return e.run(t, nil, "uninstall", "--agent", "cursor", "--config", e.config)
}

func (e *cursorEnv) hook(t *testing.T, stdin []byte, agent, event string) cursorRun {
	t.Helper()
	return e.run(t, stdin, "hook", "--agent", agent, "--event", event,
		"--managed-by", "axivow", "--config", e.config)
}

// cursorHookEntry 是 hooks.json 中的一条条目。用户条目可能只有 command。
type cursorHookEntry struct {
	Command    string `json:"command"`
	Timeout    int    `json:"timeout"`
	FailClosed bool   `json:"failClosed"`
}

func cursorReadHooks(t *testing.T, path string) (map[string]json.RawMessage, map[string][]json.RawMessage) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", path, err)
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatalf("%s 不是合法 JSON: %v", path, err)
	}
	hooks := map[string][]json.RawMessage{}
	if raw, ok := root["hooks"]; ok && string(raw) != "null" {
		if err := json.Unmarshal(raw, &hooks); err != nil {
			t.Fatalf("%s 的 hooks 字段无效: %v", path, err)
		}
	}
	return root, hooks
}

func cursorDecodeEntry(t *testing.T, raw json.RawMessage) cursorHookEntry {
	t.Helper()
	var entry cursorHookEntry
	if err := json.Unmarshal(raw, &entry); err != nil {
		t.Fatalf("解析 hooks 条目 %s 失败: %v", raw, err)
	}
	return entry
}

func cursorIsManaged(command string) bool {
	return strings.Contains(command, "--managed-by axivow") && strings.Contains(command, " hook ")
}

// TestCursorHookInstallUninstallRoundTrip 验证用户级安装是保留式合并：用户条目
// 与未知顶层字段保留，Axivow 只管理 21 个自有条目；卸载只移除自有条目并清理
// 集成状态。
func TestCursorHookInstallUninstallRoundTrip(t *testing.T) {
	e := newCursorEnv(t)

	seed := map[string]any{
		"version": 1,
		"custom_top": map[string]any{
			"keep": true,
		},
		"hooks": map[string]any{
			"preToolUse": []any{
				map[string]any{"command": "echo user-hook"},
				map[string]any{"command": "echo another-user-hook"},
			},
			"beforeSubmitPrompt": []any{
				map[string]any{"command": "echo user-prompt", "timeout": 3},
			},
		},
	}
	seedData, err := json.MarshalIndent(seed, "", "  ")
	if err != nil {
		t.Fatalf("编码预置 hooks.json 失败: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(e.hooksPath), 0o755); err != nil {
		t.Fatalf("创建 .cursor 目录失败: %v", err)
	}
	if err := os.WriteFile(e.hooksPath, append(seedData, '\n'), 0o600); err != nil {
		t.Fatalf("预置 hooks.json 失败: %v", err)
	}

	r := e.install(t)
	if r.code != 0 {
		t.Fatalf("install 退出码 = %d，期望 0\nstdout=%s\nstderr=%s", r.code, r.stdout, r.stderr)
	}
	if !strings.Contains(r.stdout, e.hooksPath) {
		t.Fatalf("install 输出未包含实际写入路径 %s：%s", e.hooksPath, r.stdout)
	}

	root, hooks := cursorReadHooks(t, e.hooksPath)
	var version int
	if err := json.Unmarshal(root["version"], &version); err != nil || version != 1 {
		t.Fatalf("hooks.json version = %s，期望 1", string(root["version"]))
	}
	if _, ok := root["custom_top"]; !ok {
		t.Fatal("安装后未知顶层字段 custom_top 被丢弃")
	}
	if got := string(root["custom_top"]); !strings.Contains(got, `"keep":true`) && !strings.Contains(got, `"keep": true`) {
		t.Fatalf("custom_top 内容被改写: %s", got)
	}

	managed := 0
	for _, event := range cursorManagedEvents {
		entries := hooks[event]
		eventManaged := 0
		for _, raw := range entries {
			entry := cursorDecodeEntry(t, raw)
			if cursorIsManaged(entry.Command) {
				eventManaged++
				managed++
				if entry.Timeout != 10 {
					t.Errorf("事件 %s 的自有条目 timeout = %d，期望配置值 10", event, entry.Timeout)
				}
				if entry.FailClosed {
					t.Errorf("事件 %s 的自有条目 failClosed = true，期望配置值 false", event)
				}
				if !strings.Contains(entry.Command, "--agent cursor") || !strings.Contains(entry.Command, "--event "+event) {
					t.Errorf("事件 %s 的自有条目不匹配事件名: %s", event, entry.Command)
				}
				// ShellQuote 可能给路径加单引号，因此分别校验参数与路径原文。
				if !strings.Contains(entry.Command, "--config ") || !strings.Contains(entry.Command, e.config) {
					t.Errorf("事件 %s 的自有条目未引用配置路径: %s", event, entry.Command)
				}
			}
		}
		if eventManaged != 1 {
			t.Errorf("事件 %s 的自有条目数 = %d，期望 1", event, eventManaged)
		}
	}
	if managed != len(cursorManagedEvents) {
		t.Fatalf("自有条目总数 = %d，期望 %d", managed, len(cursorManagedEvents))
	}

	// 用户条目必须在安装后原样保留。
	var userCommands []string
	for _, raw := range hooks["preToolUse"] {
		entry := cursorDecodeEntry(t, raw)
		if !cursorIsManaged(entry.Command) {
			userCommands = append(userCommands, entry.Command)
		}
	}
	if len(userCommands) != 2 || userCommands[0] != "echo user-hook" || userCommands[1] != "echo another-user-hook" {
		t.Fatalf("preToolUse 用户条目未保留: %v", userCommands)
	}
	if entries := hooks["beforeSubmitPrompt"]; len(entries) != 2 {
		t.Fatalf("beforeSubmitPrompt 条目数 = %d，期望用户条目 + 自有条目共 2", len(entries))
	}

	// 集成状态记录产品版本、用户级路径与项目列表。
	stateData, err := os.ReadFile(e.stateFile)
	if err != nil {
		t.Fatalf("读取集成状态 %s 失败: %v", e.stateFile, err)
	}
	var state struct {
		Product        string            `json:"product"`
		ProductVersion string            `json:"product_version"`
		Scope          string            `json:"scope"`
		Enabled        bool              `json:"enabled"`
		UserPath       string            `json:"user_path"`
		Projects       []json.RawMessage `json:"projects"`
	}
	if err := json.Unmarshal(stateData, &state); err != nil {
		t.Fatalf("解析集成状态失败: %v", err)
	}
	if state.Product != "cursor" {
		t.Errorf("状态 product = %q，期望 cursor", state.Product)
	}
	if state.ProductVersion != cursorFakeAgentVersionOutput {
		t.Errorf("状态 product_version = %q，期望 %q（来自假 cursor-agent）", state.ProductVersion, cursorFakeAgentVersionOutput)
	}
	if state.Scope != "user" {
		t.Errorf("状态 scope = %q，期望 user", state.Scope)
	}
	if !state.Enabled {
		t.Error("状态 enabled = false，期望 true")
	}
	if state.UserPath != e.hooksPath {
		t.Errorf("状态 user_path = %q，期望 %q", state.UserPath, e.hooksPath)
	}
	if state.Projects == nil || len(state.Projects) != 0 {
		t.Errorf("状态 projects = %v，期望空数组（scope=user）", state.Projects)
	}

	// 卸载：自有条目消失，用户条目与顶层字段保留，状态文件被清理。
	r = e.uninstall(t)
	if r.code != 0 {
		t.Fatalf("uninstall 退出码 = %d，期望 0\nstdout=%s\nstderr=%s", r.code, r.stdout, r.stderr)
	}
	root, hooks = cursorReadHooks(t, e.hooksPath)
	for event, entries := range hooks {
		for _, raw := range entries {
			if entry := cursorDecodeEntry(t, raw); cursorIsManaged(entry.Command) {
				t.Fatalf("卸载后事件 %s 仍残留自有条目: %s", event, entry.Command)
			}
		}
	}
	if _, ok := root["custom_top"]; !ok {
		t.Fatal("卸载后未知顶层字段 custom_top 被丢弃")
	}
	preTool := hooks["preToolUse"]
	if len(preTool) != 2 {
		t.Fatalf("卸载后 preToolUse 条目数 = %d，期望用户 2 条", len(preTool))
	}
	if entries := hooks["beforeSubmitPrompt"]; len(entries) != 1 {
		t.Fatalf("卸载后 beforeSubmitPrompt 条目数 = %d，期望用户 1 条", len(entries))
	}
	if _, err := os.Stat(e.stateFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("卸载后集成状态仍存在或读取失败: %v", err)
	}
}

// cursorPayload 读取真实夹具，把 tool_input.command 改写为包含测试凭证的
// 合成载荷，写入临时文件后返回其内容。
func cursorPayload(t *testing.T, e *cursorEnv) []byte {
	t.Helper()
	fixture := filepath.Join(cursorRepoRoot(t), "agent", "internal", "adapter", "cursor", "testdata", "hooks", "pre_tool_use.json")
	data, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatalf("读取 Cursor 夹具 %s 失败: %v", fixture, err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("解析 Cursor 夹具失败: %v", err)
	}
	input, ok := doc["tool_input"].(map[string]any)
	if !ok {
		t.Fatalf("夹具 tool_input 不是对象: %T", doc["tool_input"])
	}
	input["command"] = `grep -rn "sk-" src/ && echo TOKEN=` + cursorSecret
	payload, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatalf("编码合成载荷失败: %v", err)
	}
	path := filepath.Join(e.dir, "pre_tool_use_payload.json")
	if err := os.WriteFile(path, append(payload, '\n'), 0o600); err != nil {
		t.Fatalf("写入合成载荷失败: %v", err)
	}
	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("回读合成载荷失败: %v", err)
	}
	return written
}

// cursorSpoolRecord 只声明断言需要的 JSONL 字段，避免依赖 internal 类型。
type cursorSpoolRecord struct {
	EventID         string         `json:"event_id"`
	NativeEventName string         `json:"native_event_name"`
	AgentProduct    string         `json:"agent_product"`
	NativeSessionID string         `json:"session_id"`
	NativeToolID    string         `json:"native_tool_id"`
	Fields          map[string]any `json:"fields"`
	Coverage        []struct {
		Path   string `json:"field_path"`
		State  string `json:"state"`
		Reason string `json:"reason"`
	} `json:"field_coverage"`
}

func cursorReadSpool(t *testing.T, path string) ([]cursorSpoolRecord, []byte) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		t.Fatalf("读取 spool %s 失败: %v", path, err)
	}
	var records []cursorSpoolRecord
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var record cursorSpoolRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("spool 行不是合法 JSON: %v\n%s", err, line)
		}
		records = append(records, record)
	}
	return records, data
}

// TestCursorHookEventPipeline 验证 Cursor 原生 stdin 经真实二进制落到 spool：
// 产品、事件名、原生工具 ID 与会话 ID 保留，测试凭证被 DLP 脱敏。
func TestCursorHookEventPipeline(t *testing.T) {
	e := newCursorEnv(t)
	if r := e.install(t); r.code != 0 {
		t.Fatalf("install 退出码 = %d，期望 0\nstderr=%s", r.code, r.stderr)
	}

	payload := cursorPayload(t, e)
	r := e.hook(t, payload, "cursor", "preToolUse")
	if r.code != 0 {
		t.Fatalf("hook 退出码 = %d，期望 0\nstdout=%s\nstderr=%s", r.code, r.stdout, r.stderr)
	}

	records, raw := cursorReadSpool(t, e.spool)
	var event *cursorSpoolRecord
	for i := range records {
		if records[i].NativeEventName == "preToolUse" && records[i].AgentProduct == "cursor" {
			if event != nil {
				t.Fatalf("preToolUse 事件被重复记录 %d 次", len(records))
			}
			event = &records[i]
		}
	}
	if event == nil {
		t.Fatalf("spool 中没有 agent_product=cursor 的 preToolUse 事件；实际记录: %+v", records)
	}
	if event.NativeToolID != cursorFixtureToolUseID {
		t.Errorf("native_tool_id = %q，期望 %q", event.NativeToolID, cursorFixtureToolUseID)
	}
	if event.NativeSessionID != cursorFixtureConversationID {
		t.Errorf("session_id = %q，期望 conversation_id %q", event.NativeSessionID, cursorFixtureConversationID)
	}
	if got, _ := event.Fields["tool_name"].(string); got != "Shell" {
		t.Errorf("fields.tool_name = %v，期望 Shell", event.Fields["tool_name"])
	}
	if bytes.Contains(raw, []byte(cursorSecret)) {
		t.Fatalf("spool 中出现未脱敏的测试凭证 %q", cursorSecret)
	}
	if bytes.Contains(raw, []byte(`"event_id":""`)) {
		t.Fatal("spool 事件缺少 event_id")
	}
}

// TestCursorHookRejectsThirdPartyImport 验证 Cursor 形状的 stdin 走 Claude Code
// handler 时被静默忽略：退出 0、无决策输出、不产生 Claude 运行时事件。
func TestCursorHookRejectsThirdPartyImport(t *testing.T) {
	e := newCursorEnv(t)
	payload := cursorPayload(t, e)

	before, _ := cursorReadSpool(t, e.spool)
	r := e.hook(t, payload, "claude-code", "PreToolUse")
	if r.code != 0 {
		t.Fatalf("hook 退出码 = %d，期望 0\nstderr=%s", r.code, r.stderr)
	}
	if strings.TrimSpace(r.stdout) != "" {
		t.Fatalf("第三方导入保护不应输出决策，实际 %q", r.stdout)
	}

	after, raw := cursorReadSpool(t, e.spool)
	for _, record := range after[len(before):] {
		if record.NativeEventName == "PreToolUse" && record.AgentProduct == "claude-code" {
			t.Fatalf("Cursor 形状载荷被 Claude Code handler 当成事件记录: %+v", record)
		}
		// 仅允许 helper 不可用或覆盖缺口这类诊断记录。
		if record.NativeEventName != "AxivowHelperUnavailable" && len(record.Coverage) == 0 {
			t.Fatalf("出现非诊断记录 %q（agent_product=%q）", record.NativeEventName, record.AgentProduct)
		}
	}
	if bytes.Contains(raw, []byte(cursorSecret)) {
		t.Fatalf("spool 中出现未脱敏的测试凭证 %q", cursorSecret)
	}
}

// TestCursorHookGateSkipsWhenDisabledOrNotInstalled 验证版本门槛与缺失状态的
// 同步门禁：退出 0、零输出、只写覆盖缺口，绝不产生 deny。
func TestCursorHookGateSkipsWhenDisabledOrNotInstalled(t *testing.T) {
	e := newCursorEnv(t)
	if r := e.install(t); r.code != 0 {
		t.Fatalf("install 退出码 = %d，期望 0\nstderr=%s", r.code, r.stderr)
	}
	payload := cursorPayload(t, e)

	subtests := []struct {
		name   string
		mutate func(t *testing.T)
		reason string
	}{
		{
			name: "version-below-minimum",
			mutate: func(t *testing.T) {
				t.Helper()
				var state map[string]any
				data, err := os.ReadFile(e.stateFile)
				if err != nil {
					t.Fatalf("读取集成状态失败: %v", err)
				}
				if err := json.Unmarshal(data, &state); err != nil {
					t.Fatalf("解析集成状态失败: %v", err)
				}
				state["product_version"] = "2.9.0"
				updated, err := json.MarshalIndent(state, "", "  ")
				if err != nil {
					t.Fatalf("编码集成状态失败: %v", err)
				}
				if err := os.WriteFile(e.stateFile, append(updated, '\n'), 0o600); err != nil {
					t.Fatalf("改写集成状态失败: %v", err)
				}
			},
			reason: "2.9.0",
		},
		{
			name: "state-missing",
			mutate: func(t *testing.T) {
				t.Helper()
				if err := os.Remove(e.stateFile); err != nil {
					t.Fatalf("删除集成状态失败: %v", err)
				}
			},
			reason: "未安装",
		},
	}

	for _, subtest := range subtests {
		t.Run(subtest.name, func(t *testing.T) {
			subtest.mutate(t)
			before, _ := cursorReadSpool(t, e.spool)
			r := e.hook(t, payload, "cursor", "preToolUse")
			if r.code != 0 {
				t.Fatalf("hook 退出码 = %d，期望 0\nstderr=%s", r.code, r.stderr)
			}
			if strings.TrimSpace(r.stdout) != "" {
				t.Fatalf("门禁跳过时不应输出决策（尤其不能 deny），实际 %q", r.stdout)
			}
			after, raw := cursorReadSpool(t, e.spool)
			fresh := after[len(before):]
			if len(fresh) != 1 {
				t.Fatalf("门禁跳过应只写 1 条覆盖缺口，实际 %d 条: %+v", len(fresh), fresh)
			}
			record := fresh[0]
			if record.AgentProduct != "cursor" {
				t.Errorf("覆盖缺口 agent_product = %q，期望 cursor", record.AgentProduct)
			}
			if len(record.Coverage) == 0 || record.Coverage[0].Path != "native_payload" || record.Coverage[0].State != "not_collected" {
				t.Fatalf("覆盖缺口缺少 native_payload/not_collected 声明: %+v", record.Coverage)
			}
			reason, _ := record.Fields["reason"].(string)
			if !strings.Contains(reason, subtest.reason) {
				t.Errorf("覆盖缺口 reason = %q，期望包含 %q", reason, subtest.reason)
			}
			if _, hasAction := record.Fields["action"]; hasAction {
				t.Fatalf("门禁跳过不应产生策略决定记录: %+v", record.Fields)
			}
			if bytes.Contains(raw, []byte(cursorSecret)) {
				t.Fatalf("spool 中出现未脱敏的测试凭证 %q", cursorSecret)
			}
		})
	}
}
