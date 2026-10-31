// Codex hook 端到端测试：构建真实 axivow-agent 二进制，在隔离的临时 HOME 与
// CODEX_HOME 下依次验证安装、Observe DLP、Block deny、Block redact 与卸载。
//
// 测试不做任何 mock：install/uninstall 走真实 CLI 与 hooks.json 文件，hook 走
// 真实 stdin/stdout 协议与本地策略缓存、spool 文件。所有路径都在 t.TempDir()
// 下，绝不读写真实 ~/.codex 或用户配置。
//
// 跳过条件（宿主机能力不足时不让用例变成环境误报）：
//   - PATH 中没有 codex；
//   - `codex --version` 低于 hooks stable 的 0.124.0（更低版本安装会按设计拒绝）；
//   - 宿主机存在 Codex 托管策略文件（可能禁用用户级 hook，安装会按设计拒绝）；
//   - `-short` 模式。
package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	codexManagedMarker = "--managed-by axivow"
	// testSecret 匹配内置 secret.api_key 规则（sk-ant-[A-Za-z0-9_-]{8,}）。
	testSecret = "sk-ant-api03-e2eTESTsecret0123456789"

	// subprocessTimeout 限制每个子进程（构建、install/uninstall、hook、codex
	// --version）的最长运行时间，避免远端环境卡死时整个测试没有上限。
	subprocessTimeout = 60 * time.Second

	// minCodexMajor/minCodexMinor/minCodexPatch 是 hooks 正式 stable 的最低版本
	// （0.124.0）。
	minCodexMajor = 0
	minCodexMinor = 124
	minCodexPatch = 0
)

// codexVersionPattern 从 `codex --version` 输出中提取语义版本号。
var codexVersionPattern = regexp.MustCompile(`\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?`)

// codexManagedEvents 是安装器应逐项注册的 12 个官方事件。
var codexManagedEvents = []string{
	"SessionStart",
	"SessionEnd",
	"SubagentStart",
	"SubagentStop",
	"PreToolUse",
	"PermissionRequest",
	"PostToolUse",
	"PreCompact",
	"PostCompact",
	"UserPromptSubmit",
	"Stop",
	"Interrupt",
}

// codexShortTimeoutEvents 使用 hook_timeout_short_seconds（默认 3）。
var codexShortTimeoutEvents = map[string]bool{
	"SessionEnd": true,
	"Interrupt":  true,
}

// axivowHookHandler 是 hooks.json 中的一个 command handler。
type axivowHookHandler struct {
	Type           string `json:"type"`
	Command        string `json:"command"`
	CommandWindows string `json:"commandWindows"`
	Timeout        int    `json:"timeout"`
}

// axivowHookGroup 是一个 matcher 组；matcher 省略表示匹配全部。
type axivowHookGroup struct {
	Matcher string              `json:"matcher"`
	Hooks   []axivowHookHandler `json:"hooks"`
}

// axivowHooksDocument 是 hooks.json 的测试侧视图。
type axivowHooksDocument struct {
	Hooks map[string][]axivowHookGroup `json:"hooks"`
}

// codexSpoolRecord 是 spool JSONL 的测试侧视图，只声明断言需要的字段。
type codexSpoolRecord struct {
	EventID         string          `json:"event_id"`
	NativeEventName string          `json:"native_event_name"`
	AgentProduct    string          `json:"agent_product"`
	Fields          map[string]any  `json:"fields"`
	Raw             json.RawMessage `json:"raw"`
}

func TestCodexHookE2E(t *testing.T) {
	if testing.Short() {
		t.Skip("短模式跳过需要构建真实二进制的端到端测试")
	}
	codexPath, err := exec.LookPath("codex")
	if err != nil {
		t.Skip("PATH 中没有 codex，跳过 Codex hook 端到端测试")
	}
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	codexHome := filepath.Join(tmp, "codex")
	stateDir := filepath.Join(tmp, "state")
	for _, dir := range []string{home, codexHome, stateDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("创建临时目录 %s: %v", dir, err)
		}
	}
	env := codexChildEnv(home, codexHome)

	// 宿主机托管策略可能按设计禁用用户级 hook；这类环境的失败不是适配器缺陷。
	if policy := codexManagedPolicyPath(); policy != "" {
		t.Skipf("宿主存在 Codex 托管策略 %s，安装可能被按设计拒绝，跳过端到端测试", policy)
	}
	requireMinCodexVersion(t, codexPath, env)

	repoRoot := axivowRepoRoot(t)
	binaryName := "axivow-agent"
	if runtime.GOOS == "windows" {
		binaryName += ".exe"
	}
	bin := filepath.Join(tmp, binaryName)
	buildAxivowAgent(t, repoRoot, bin)

	hooksPath := filepath.Join(codexHome, "hooks.json")
	configPath := filepath.Join(tmp, "agent.yaml")
	policyPath := filepath.Join(stateDir, "policy-cache.json")
	spoolPath := filepath.Join(stateDir, "events.jsonl")

	// Codex 自身配置：hooks 特性开启（[features] hooks = true）。
	writeTestFile(t, filepath.Join(codexHome, "config.toml"), "[features]\nhooks = true\n", 0o600)

	// 用户自有 matcher 组：安装后必须原样保留，并让 Axivow 的组不是索引 0。
	userHooks := `{
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {"type": "command", "command": "echo user-hook", "timeout": 5}
        ]
      }
    ]
  }
}
`
	writeTestFile(t, hooksPath, userHooks, 0o600)

	writeTestFile(t, configPath, `backend:
  offline: true
state:
  identity_dir: "`+filepath.Join(stateDir, "identity")+`"
  policy_cache_file: "`+policyPath+`"
  event_spool_file: "`+spoolPath+`"
integrations:
  codex:
    enabled: true
`, 0o600)

	// ---------------------------------------------------------------------
	// 1. 安装：12 个事件均有 Axivow handler，超时正确，用户 hook 保留。
	// ---------------------------------------------------------------------
	runAgentProcess(t, bin, env, "", "install", "--config", configPath, "--agent", "codex")

	doc := readHooksDocument(t, hooksPath)
	for _, event := range codexManagedEvents {
		groups, ok := doc.Hooks[event]
		if !ok {
			t.Fatalf("安装后 hooks.json 缺少事件 %q", event)
		}
		managed := managedHandlersIn(groups)
		if len(managed) != 1 {
			t.Fatalf("事件 %q 应有且仅有 1 个 Axivow handler，实际 %d", event, len(managed))
		}
		handler := managed[0]
		if handler.Type != "command" {
			t.Errorf("事件 %q 的 handler type = %q，期望 command", event, handler.Type)
		}
		// Unix 与 Windows 命令都必须携带所有权标记、产品、--config 与转义后的
		// 配置路径；只判 commandWindows 非空无法发现平台间漂移。
		for _, want := range []string{codexManagedMarker, "--agent codex", "--config", shellQuote(configPath)} {
			if !strings.Contains(handler.Command, want) {
				t.Errorf("事件 %q 的 command 缺少 %q: %s", event, want, handler.Command)
			}
		}
		for _, want := range []string{codexManagedMarker, "--agent codex", "--config", windowsQuote(configPath)} {
			if !strings.Contains(handler.CommandWindows, want) {
				t.Errorf("事件 %q 的 commandWindows 缺少 %q: %s", event, want, handler.CommandWindows)
			}
		}
		wantTimeout := 10
		if codexShortTimeoutEvents[event] {
			wantTimeout = 3
		}
		if handler.Timeout != wantTimeout {
			t.Errorf("事件 %q 的 timeout = %d，期望 %d", event, handler.Timeout, wantTimeout)
		}
	}

	preGroups := doc.Hooks["PreToolUse"]
	if len(preGroups) < 2 {
		t.Fatalf("PreToolUse 应同时包含用户组与 Axivow 组，实际 %d 组", len(preGroups))
	}
	if len(preGroups[0].Hooks) != 1 || preGroups[0].Hooks[0].Command != "echo user-hook" {
		t.Fatalf("用户自有 PreToolUse hook 未被保留: %+v", preGroups[0].Hooks)
	}
	if preGroups[0].Matcher != "Bash" {
		t.Errorf("用户 matcher 未被保留: %q", preGroups[0].Matcher)
	}
	axivowGroupIndex := -1
	for i, group := range preGroups {
		if len(managedHandlersIn([]axivowHookGroup{group})) == 1 {
			axivowGroupIndex = i
			break
		}
	}
	if axivowGroupIndex <= 0 {
		t.Fatalf("Axivow 的 PreToolUse 组索引应为非 0（信任 state key 依赖真实位置），实际 %d", axivowGroupIndex)
	}

	// ---------------------------------------------------------------------
	// 2. Observe：DLP 脱敏后写 spool，stdout 为空，密钥不落盘。
	// ---------------------------------------------------------------------
	writePolicy(t, policyPath, map[string]any{
		"version": "e2e",
		"mode":    "observe",
		"rules":   []any{},
	})
	stdout := runAgentProcess(t, bin, env, preToolUsePayload(t, repoRoot, testSecret, ""),
		"hook", "--config", configPath, "--agent", "codex", "--event", "PreToolUse")
	if strings.TrimSpace(stdout) != "" {
		t.Fatalf("Observe 模式 stdout 应为空，实际: %s", stdout)
	}
	spoolContent := readTestFile(t, spoolPath)
	if strings.Contains(spoolContent, testSecret) {
		t.Fatal("Observe 模式的 spool 中出现测试密钥原文")
	}
	observed := findSpoolRecord(t, readSpoolRecords(t, spoolPath), "PreToolUse")
	if observed.AgentProduct != "codex" {
		t.Fatalf("spool 事件的 agent_product = %q，期望 codex", observed.AgentProduct)
	}
	if observed.Fields["_axivow_dlp"] == nil {
		t.Fatal("spool 事件缺少 _axivow_dlp 脱敏元数据")
	}
	if strings.Contains(string(observed.Raw), testSecret) {
		t.Fatal("spool 事件的 raw 中出现测试密钥原文")
	}

	// ---------------------------------------------------------------------
	// 3. Block + deny：stdout 输出 permissionDecision=deny，spool 记录已发出。
	// ---------------------------------------------------------------------
	writePolicy(t, policyPath, map[string]any{
		"version":  "e2e",
		"mode":     "block",
		"products": []string{"codex"},
		"rules": []any{
			map[string]any{
				"id":       "deny-pre",
				"priority": 1,
				"event":    "PreToolUse",
				"action":   "deny",
			},
		},
	})
	denyStdout := runAgentProcess(t, bin, env, preToolUsePayload(t, repoRoot, testSecret, ""),
		"hook", "--config", configPath, "--agent", "codex", "--event", "PreToolUse")
	var denyOut struct {
		HookSpecificOutput struct {
			HookEventName      string `json:"hookEventName"`
			PermissionDecision string `json:"permissionDecision"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(denyStdout), &denyOut); err != nil {
		t.Fatalf("deny 输出不是合法 JSON: %v\n%s", err, denyStdout)
	}
	if denyOut.HookSpecificOutput.PermissionDecision != "deny" {
		t.Fatalf("deny 模式 permissionDecision = %q，期望 deny", denyOut.HookSpecificOutput.PermissionDecision)
	}
	decision := findSpoolRecord(t, readSpoolRecords(t, spoolPath), "AxivowPolicyDecision")
	if got, _ := decision.Fields["action"].(string); got != "denied" {
		t.Fatalf("决策事件 action = %q，期望 denied", got)
	}
	if got, _ := decision.Fields["execution_status"].(string); got != "emitted_deny" {
		t.Fatalf("决策事件 execution_status = %q，期望 emitted_deny", got)
	}
	if got, _ := decision.Fields["rule_id"].(string); got != "deny-pre" {
		t.Errorf("决策事件 rule_id = %q，期望 deny-pre", got)
	}

	// ---------------------------------------------------------------------
	// 4. Block + redact：bypassPermissions 下输出 allow 与已改写的 updatedInput。
	// ---------------------------------------------------------------------
	writePolicy(t, policyPath, map[string]any{
		"version": "e2e",
		"mode":    "block",
		"rules": []any{
			map[string]any{
				"id":          "redact-secret",
				"priority":    1,
				"event":       "PreToolUse",
				"action":      "redact",
				"field":       "tool_input",
				"detector":    "secret.api_key",
				"replacement": "[REDACTED]",
			},
		},
	})
	redactStdout := runAgentProcess(t, bin, env, preToolUsePayload(t, repoRoot, testSecret, "bypassPermissions"),
		"hook", "--config", configPath, "--agent", "codex", "--event", "PreToolUse")
	if strings.Contains(redactStdout, testSecret) {
		t.Fatalf("redact 输出中出现测试密钥原文: %s", redactStdout)
	}
	var redactOut struct {
		HookSpecificOutput struct {
			PermissionDecision string         `json:"permissionDecision"`
			UpdatedInput       map[string]any `json:"updatedInput"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(redactStdout), &redactOut); err != nil {
		t.Fatalf("redact 输出不是合法 JSON: %v\n%s", err, redactStdout)
	}
	if redactOut.HookSpecificOutput.PermissionDecision != "allow" {
		t.Fatalf("redact 模式 permissionDecision = %q，期望 allow", redactOut.HookSpecificOutput.PermissionDecision)
	}
	command, _ := redactOut.HookSpecificOutput.UpdatedInput["command"].(string)
	if !strings.Contains(command, "[REDACTED]") {
		t.Fatalf("updatedInput.command 未包含替换文本 [REDACTED]: %q", command)
	}
	if strings.Contains(command, testSecret) {
		t.Fatalf("updatedInput.command 仍含测试密钥原文: %q", command)
	}
	if got, _ := redactOut.HookSpecificOutput.UpdatedInput["timeout_ms"].(float64); got != 120000 {
		t.Errorf("updatedInput 应保留原 tool_input 的其他字段，timeout_ms = %v", redactOut.HookSpecificOutput.UpdatedInput["timeout_ms"])
	}

	// ---------------------------------------------------------------------
	// 5. 卸载：用户 hook 保留、Axivow handler 全删、无备份与状态残留。
	// ---------------------------------------------------------------------
	runAgentProcess(t, bin, env, "", "uninstall", "--config", configPath, "--agent", "codex")

	afterUninstall := readHooksDocument(t, hooksPath)
	for event, groups := range afterUninstall.Hooks {
		if handlers := managedHandlersIn(groups); len(handlers) != 0 {
			t.Fatalf("卸载后事件 %q 仍有 %d 个 Axivow handler", event, len(handlers))
		}
	}
	userGroup, ok := afterUninstall.Hooks["PreToolUse"]
	if !ok || len(userGroup) != 1 {
		t.Fatalf("卸载后用户 PreToolUse 组应保留且仅 1 组，实际 %+v", userGroup)
	}
	if userGroup[0].Matcher != "Bash" {
		t.Errorf("卸载后用户 matcher 未被保留: %q", userGroup[0].Matcher)
	}
	if len(userGroup[0].Hooks) != 1 {
		t.Fatalf("卸载后用户 PreToolUse 组应只有 1 个 handler，实际 %+v", userGroup[0].Hooks)
	}
	userHandler := userGroup[0].Hooks[0]
	if userHandler.Command != "echo user-hook" {
		t.Fatalf("卸载后用户 hook 未被保留: %q", userHandler.Command)
	}
	if userHandler.Timeout != 5 {
		t.Errorf("卸载后用户 hook 的 timeout = %d，期望保留原值 5", userHandler.Timeout)
	}
	backups, err := filepath.Glob(hooksPath + ".axivow.*.bak")
	if err != nil {
		t.Fatalf("枚举备份文件: %v", err)
	}
	if len(backups) != 0 {
		t.Fatalf("卸载后残留 Axivow 备份文件: %v", backups)
	}
	if _, err := os.Stat(filepath.Join(codexHome, ".axivow-hook-state.json")); !os.IsNotExist(err) {
		t.Fatalf("卸载后 .axivow-hook-state.json 应被删除，stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "codex-integration.json")); !os.IsNotExist(err) {
		t.Fatalf("卸载后 codex-integration.json 应被删除，stat err = %v", err)
	}
}

// axivowRepoRoot 从测试源文件位置向上查找 go.mod，定位仓库根目录。
func axivowRepoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试源文件")
	}
	dir := filepath.Dir(file)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("从 %s 向上未找到 go.mod", filepath.Dir(file))
		}
		dir = parent
	}
}

// buildAxivowAgent 构建被测二进制；测试不做 mock，必须使用真实 CLI。
func buildAxivowAgent(t *testing.T, repoRoot, out string) {
	t.Helper()
	stdout, stderr, err := runChildProcess(t, repoRoot, nil, "", "go",
		"build", "-buildvcs=false", "-o", out, "./agent/cmd/axivow-agent")
	if err != nil {
		t.Fatalf("构建 axivow-agent 失败: %v\nstdout:\n%s\nstderr:\n%s", err, stdout, stderr)
	}
}

// codexManagedPolicyPath 返回宿主机上存在的 Codex 托管策略文件；不存在返回空串。
// 托管策略可能禁用用户级 hook，此时安装会按设计拒绝，测试应跳过而不是失败。
func codexManagedPolicyPath() string {
	paths := []string{
		"/etc/codex/requirements.toml",
		"/etc/codex/managed_config.toml",
	}
	// Windows 的托管策略位于 %ProgramData%；非 Windows 上该路径不会存在。
	programData := strings.TrimSpace(os.Getenv("ProgramData"))
	if programData == "" {
		programData = `C:\ProgramData`
	}
	paths = append(paths, filepath.Join(programData, "OpenAI", "Codex", "requirements.toml"))
	for _, path := range paths {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

// requireMinCodexVersion 解析 `codex --version`，低于 hooks stable 的 0.124.0
// 或无法识别版本时跳过：更低版本的安装会被适配器按设计拒绝。
func requireMinCodexVersion(t *testing.T, codexPath string, env []string) {
	t.Helper()
	stdout, stderr, err := runChildProcess(t, "", env, "", codexPath, "--version")
	if err != nil {
		t.Skipf("无法执行 %s --version（%v）：%s", codexPath, err, strings.TrimSpace(stderr))
	}
	version := codexVersionPattern.FindString(stdout)
	if version == "" {
		t.Skipf("无法从 codex --version 输出识别版本号：%q", strings.TrimSpace(stdout))
	}
	parts := strings.SplitN(strings.SplitN(strings.SplitN(version, "+", 2)[0], "-", 2)[0], ".", 3)
	major, errMajor := strconv.Atoi(parts[0])
	minor, errMinor := strconv.Atoi(parts[1])
	patch := 0
	var errPatch error
	if len(parts) > 2 {
		patch, errPatch = strconv.Atoi(parts[2])
	}
	if errMajor != nil || errMinor != nil || errPatch != nil {
		t.Skipf("无法解析 codex 版本 %q", version)
	}
	if major < minCodexMajor ||
		(major == minCodexMajor && minor < minCodexMinor) ||
		(major == minCodexMajor && minor == minCodexMinor && patch < minCodexPatch) {
		t.Skipf("Codex %s 低于 hooks stable 最低版本 %d.%d.%d，安装会被按设计拒绝", version, minCodexMajor, minCodexMinor, minCodexPatch)
	}
}

// shellQuote 与 hookcmd.ShellQuote 保持一致：单引号包裹并转义内部单引号。
// 测试位于 agent/ 之外，不能导入 agent/internal，因此在此复刻同一契约。
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// windowsQuote 与 hookcmd.WindowsQuote 保持一致：双引号包裹，内部双引号加倍。
func windowsQuote(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// codexChildEnv 返回子进程环境：覆盖 HOME/CODEX_HOME（同名变量先剔除，
// 避免 exec 环境中的旧值优先），其余变量（含 PATH）原样继承。
func codexChildEnv(home, codexHome string) []string {
	env := make([]string, 0, len(os.Environ())+3)
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		switch key {
		case "HOME", "USERPROFILE", "CODEX_HOME":
			continue
		}
		env = append(env, kv)
	}
	return append(env, "HOME="+home, "USERPROFILE="+home, "CODEX_HOME="+codexHome)
}

// runChildProcess 执行一个带 60s 上限的子进程并收集 stdout/stderr。
// env 为 nil 时继承当前进程环境（用于构建）。
func runChildProcess(t *testing.T, dir string, env []string, stdin, name string, args ...string) (string, string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), subprocessTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	cmd.Dir = dir
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		err = context.DeadlineExceeded
	}
	return stdout.String(), stderr.String(), err
}

// runAgentProcess 执行被测二进制并返回 stdout；非 0 退出即失败。
func runAgentProcess(t *testing.T, bin string, env []string, stdin string, args ...string) string {
	t.Helper()
	stdout, stderr, err := runChildProcess(t, "", env, stdin, bin, args...)
	if err != nil {
		t.Fatalf("执行 %s %s 失败: %v\nstdout:\n%s\nstderr:\n%s",
			filepath.Base(bin), strings.Join(args, " "), err, stdout, stderr)
	}
	return stdout
}

// preToolUsePayload 由官方夹具派生 stdin：替换 tool_input.command 为含测试密钥的
// 命令，并按需覆盖 permission_mode。
func preToolUsePayload(t *testing.T, repoRoot, secret, permissionMode string) string {
	t.Helper()
	path := filepath.Join(repoRoot, "agent", "internal", "adapter", "codex", "testdata", "hooks", "pre_tool_use.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取夹具 %s: %v", path, err)
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatalf("解析夹具 %s: %v", path, err)
	}
	toolInput, ok := payload["tool_input"].(map[string]any)
	if !ok {
		t.Fatalf("夹具 %s 缺少 tool_input 对象", path)
	}
	toolInput["command"] = "echo " + secret
	payload["tool_input"] = toolInput
	if permissionMode != "" {
		payload["permission_mode"] = permissionMode
	}
	out, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("序列化 stdin 载荷: %v", err)
	}
	return string(out)
}

// writePolicy 写入本地策略缓存（daemon 的职责在这里由测试直接完成）。
func writePolicy(t *testing.T, path string, policy map[string]any) {
	t.Helper()
	data, err := json.Marshal(policy)
	if err != nil {
		t.Fatalf("序列化策略: %v", err)
	}
	writeTestFile(t, path, string(data), 0o644)
}

func writeTestFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("创建目录 %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatalf("写入 %s: %v", path, err)
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s: %v", path, err)
	}
	return string(data)
}

func readHooksDocument(t *testing.T, path string) axivowHooksDocument {
	t.Helper()
	var doc axivowHooksDocument
	if err := json.Unmarshal([]byte(readTestFile(t, path)), &doc); err != nil {
		t.Fatalf("解析 %s: %v", path, err)
	}
	return doc
}

// managedHandlersIn 返回组内命令含 Axivow 所有权标记的 handler。
func managedHandlersIn(groups []axivowHookGroup) []axivowHookHandler {
	var out []axivowHookHandler
	for _, group := range groups {
		for _, handler := range group.Hooks {
			if strings.Contains(handler.Command, codexManagedMarker) ||
				strings.Contains(handler.CommandWindows, codexManagedMarker) {
				out = append(out, handler)
			}
		}
	}
	return out
}

func readSpoolRecords(t *testing.T, path string) []codexSpoolRecord {
	t.Helper()
	content := readTestFile(t, path)
	var out []codexSpoolRecord
	for _, line := range strings.Split(content, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var rec codexSpoolRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("spool 行不是合法 JSON: %v\n%s", err, line)
		}
		out = append(out, rec)
	}
	return out
}

// findSpoolRecord 返回最后一个指定原生事件名的记录。
func findSpoolRecord(t *testing.T, records []codexSpoolRecord, event string) codexSpoolRecord {
	t.Helper()
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].NativeEventName == event {
			return records[i]
		}
	}
	t.Fatalf("spool 中没有事件 %q 的记录（共 %d 条）", event, len(records))
	return codexSpoolRecord{}
}
