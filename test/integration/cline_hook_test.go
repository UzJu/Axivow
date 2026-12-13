// Package integration 的 Cline hook 端到端测试。
//
// 本文件只通过已构建的 axivow-agent 二进制黑盒驱动真实链路：
// 安装脚本 → hook 子命令 → cline.HandleHook（解析 → normalize → DLP → Decide →
// spool）→ stdout 决策，以及 helper 路径与本地回退的一致性。
//
// 之所以不直接 import agent/internal/...：Go 的 internal 规则不允许 test/ 下的
// 包引用 agent/internal，黑盒二进制路径同时覆盖 CLI 装配，比包内调用更接近
// Cline 实际调用的进程边界。
//
// 真实 VS Code + Cline 扩展的实机验收不在自动化范围内，记录见
// docs/architecture/cline-adapter-hooks.md 的 §9 与“验收记录”。
package integration

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	clineMarker     = "# axivow-managed-hook: cline/v1"
	clineSchema     = "axivow.cline.integration/v1"
	clineTestSecret = "sk-Aa0Bb1Cc2Dd3Ee4Ff5Gg6Hh7"
	secretMark      = "[已脱敏:secret.api_key]"
	fixtureTask     = "1761900000000_k3f9qx"
	fixtureUname    = "4.1.26"
)

var clineEvents = []string{
	"TaskStart", "UserPromptSubmit", "PreToolUse",
	"PostToolUse", "TaskComplete", "TaskCancel",
}

var (
	repoRoot       string
	agentBinary    string
	clineBuildOnce sync.Once
	clineBuildErr  error
)

// buildClineAgentBinary 构建一次 Agent 二进制供所有用例复用，并返回临时
// 目录路径；构建失败由 TestMain 直接让整包失败，不把“没构建出来”误报成通过。
func buildClineAgentBinary() (string, error) {
	_, file, _, ok := goruntime.Caller(0)
	if !ok {
		return "", errors.New("无法定位测试源文件")
	}
	repoRoot = filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	binDir, err := os.MkdirTemp("", "axivow-cline-e2e-*")
	if err != nil {
		return "", fmt.Errorf("创建二进制目录失败: %w", err)
	}
	agentBinary = filepath.Join(binDir, "axivow-agent")
	if goruntime.GOOS == "windows" {
		agentBinary += ".exe"
	}
	build := exec.Command("go", "build", "-o", agentBinary, "./agent/cmd/axivow-agent")
	build.Dir = repoRoot
	build.Env = os.Environ()
	if out, err := build.CombinedOutput(); err != nil {
		os.RemoveAll(binDir)
		return "", fmt.Errorf("构建 axivow-agent 失败: %w\n%s", err, out)
	}
	return binDir, nil
}

// clineAgent 懒构建并返回 Agent 二进制路径；构建失败直接让用例失败。
// 临时目录在测试进程存活期间复用，不在用例间清理。
func clineAgent(t *testing.T) string {
	t.Helper()
	clineBuildOnce.Do(func() {
		_, clineBuildErr = buildClineAgentBinary()
	})
	if clineBuildErr != nil {
		t.Fatalf("%v", clineBuildErr)
	}
	return agentBinary
}

// eventRecord 是 spool JSONL 的最小读取结构；字段名必须与
// agent/internal/runtime.EventRecord 的线上格式一致，测试不依赖内部类型。
type eventRecord struct {
	EventID         string          `json:"event_id"`
	NativeEventName string          `json:"native_event_name"`
	AgentProduct    string          `json:"agent_product"`
	ProductVersion  string          `json:"product_version"`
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

// hookEnv 是一次端到端用例的临时 home、配置、策略与 spool 路径集合，
// 全部位于 t.TempDir() 内，绝不读写开发者真实 home。
type hookEnv struct {
	home         string
	configPath   string
	policyPath   string
	spoolPath    string
	stateDir     string
	hooksDir     string
	manifestPath string
}

func newHookEnv(t *testing.T, policy string) *hookEnv {
	t.Helper()
	home := t.TempDir()
	// 安装器要求先发现真实的 Cline 安装表面；用一个最小 VS Code 扩展目录作为
	// 证据（真实 4.1.28 扩展在 Linux 上的 Hook 目录与 Documents 解析另见
	// docs/architecture/cline-adapter-hooks.md §7）。
	extDir := filepath.Join(home, ".vscode", "extensions", "saoudrizwan.claude-dev-4.1.28")
	if err := os.MkdirAll(extDir, 0o755); err != nil {
		t.Fatalf("创建扩展证据目录失败: %v", err)
	}
	hooksDir := filepath.Join(home, "Documents", "Cline", "Hooks")
	if goruntime.GOOS == "linux" {
		// Linux 未配置 XDG_DOCUMENTS_DIR 时 xdg-user-dir 返回 $HOME。
		hooksDir = filepath.Join(home, "Cline", "Hooks")
	}
	env := &hookEnv{
		home:         home,
		configPath:   filepath.Join(home, "agent.yaml"),
		stateDir:     filepath.Join(home, "state"),
		policyPath:   filepath.Join(home, "state", "policy.json"),
		spoolPath:    filepath.Join(home, "state", "events.jsonl"),
		hooksDir:     hooksDir,
		manifestPath: filepath.Join(home, "state", "cline-integration.json"),
	}
	if err := os.MkdirAll(env.stateDir, 0o755); err != nil {
		t.Fatalf("创建状态目录失败: %v", err)
	}
	env.writeConfig(t, false)
	env.writePolicy(t, policy)
	return env
}

func (e *hookEnv) writeConfig(t *testing.T, manageHooksEnabled bool) {
	t.Helper()
	content := fmt.Sprintf(`backend:
  offline: true
state:
  identity_dir: %q
  policy_cache_file: %q
  event_spool_file: %q
integrations:
  cline:
    enabled: true
    install_scope: global
    manage_hooks_enabled: %t
`, filepath.Join(e.home, "identity"), e.policyPath, e.spoolPath, manageHooksEnabled)
	if err := os.WriteFile(e.configPath, []byte(content), 0o600); err != nil {
		t.Fatalf("写配置失败: %v", err)
	}
}

func (e *hookEnv) writePolicy(t *testing.T, policy string) {
	t.Helper()
	if err := os.WriteFile(e.policyPath, []byte(policy), 0o644); err != nil {
		t.Fatalf("写策略失败: %v", err)
	}
}

const denyPreToolUsePolicy = `{
  "version": "test-policy-1",
  "mode": "block",
  "rules": [
    {"id": "rule-deny-pretool", "event": "PreToolUse", "action": "deny"}
  ]
}`

// commandEnv 返回去掉真实 HOME 后的子进程环境，确保 hook/helper/install 只能
// 看到临时 home。
func commandEnv(home string) []string {
	out := make([]string, 0, len(os.Environ())+1)
	for _, item := range os.Environ() {
		if strings.HasPrefix(item, "HOME=") || strings.HasPrefix(item, "USERPROFILE=") {
			continue
		}
		out = append(out, item)
	}
	return append(out, "HOME="+home, "USERPROFILE="+home)
}

type cmdResult struct {
	stdout []byte
	stderr []byte
	code   int
}

// runAgent 执行 axivow-agent 子命令；非零退出不视为测试失败，由调用方断言。
func (e *hookEnv) runAgent(t *testing.T, stdin []byte, args ...string) cmdResult {
	t.Helper()
	cmd := exec.Command(clineAgent(t), args...)
	cmd.Env = commandEnv(e.home)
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
	return cmdResult{stdout: stdout.Bytes(), stderr: stderr.Bytes(), code: code}
}

func (e *hookEnv) runHook(t *testing.T, payload []byte) cmdResult {
	t.Helper()
	return e.runAgent(t, payload, "hook", "--config", e.configPath, "--agent", "cline", "--event", "PreToolUse")
}

func (e *hookEnv) install(t *testing.T) cmdResult {
	t.Helper()
	return e.runAgent(t, nil, "install", "--agent", "cline", "--config", e.configPath)
}

func (e *hookEnv) uninstall(t *testing.T) cmdResult {
	t.Helper()
	return e.runAgent(t, nil, "uninstall", "--agent", "cline", "--config", e.configPath)
}

// spoolRecords 读取整个 JSONL spool。空文件返回 nil。
func (e *hookEnv) spoolRecords(t *testing.T) []eventRecord {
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

// findRecord 按产品与原生事件名查找记录；找不到直接失败。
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

func countRecords(records []eventRecord, product, name string) int {
	n := 0
	for _, rec := range records {
		if rec.AgentProduct == product && rec.NativeEventName == name {
			n++
		}
	}
	return n
}

// assertClineObserveOnly 断言当前离线/无控制面路径按 D1=C 语义只观察：
// 不产生 AxivowPolicyDecision，也不向客户端输出 cancel。本地策略 Mode 不再
// 驱动规则执行，只有 helper/平台研判会给出决定。
func assertClineObserveOnly(t *testing.T, records []eventRecord) {
	t.Helper()
	if countRecords(records, "cline", "AxivowPolicyDecision") != 0 {
		t.Fatalf("离线观察路径不应产生 AxivowPolicyDecision: %+v", records)
	}
}

// findClineGap 返回产品为 cline 且 reason 匹配的覆盖缺口。
func findClineGap(t *testing.T, records []eventRecord, reason string) eventRecord {
	t.Helper()
	for _, rec := range records {
		if rec.AgentProduct == "cline" && rec.NativeEventName == "AxivowCoverageGap" {
			if reason == "" || rec.Fields["reason"] == reason {
				return rec
			}
		}
	}
	t.Fatalf("spool 中缺少 cline 覆盖缺口 reason=%q: %+v", reason, records)
	return eventRecord{}
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	clineAgent(t)
	data, err := os.ReadFile(filepath.Join(repoRoot, "agent", "internal", "adapter", "cline", "testdata", "hooks", name+".json"))
	if err != nil {
		t.Fatalf("读取夹具 %s 失败: %v", name, err)
	}
	return data
}

// preToolUseWithSecret 在官方夹具基础上把命令替换为含合成密钥的命令；
// 夹具本身保持不含真实凭据。
func preToolUseWithSecret(t *testing.T) []byte {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(readFixture(t, "pre_tool_use"), &payload); err != nil {
		t.Fatalf("解析夹具失败: %v", err)
	}
	pre, ok := payload["preToolUse"].(map[string]any)
	if !ok {
		t.Fatal("夹具缺少 preToolUse")
	}
	params, ok := pre["parameters"].(map[string]any)
	if !ok {
		t.Fatal("夹具缺少 preToolUse.parameters")
	}
	params["command"] = `grep -rn "` + clineTestSecret + `" src/`
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("序列化载荷失败: %v", err)
	}
	return data
}

func hookFileName(event string) string {
	if goruntime.GOOS == "windows" {
		return event + ".ps1"
	}
	return event
}

// TestClineHookFixtureToSpool 覆盖夹具 → hook 命令 → HandleHook → spool 全链路：
// 原生字段、DLP 脱敏、覆盖声明、离线缺口，并且 spool 文本中绝不出现测试密钥。
// backend.offline 下按 D1=C 只观察，不产生 AxivowPolicyDecision。
func TestClineHookFixtureToSpool(t *testing.T) {
	env := newHookEnv(t, denyPreToolUsePolicy)
	payload := preToolUseWithSecret(t)

	res := env.runHook(t, payload)
	if res.code != 0 {
		t.Fatalf("hook 退出码 = %d，stderr=%s", res.code, res.stderr)
	}
	if len(res.stdout) != 0 {
		t.Fatalf("Cline 未实机验证时不得输出 cancel，实际 %q", res.stdout)
	}

	records := env.spoolRecords(t)
	assertClineObserveOnly(t, records)
	gap := findClineGap(t, records, "offline_no_control_plane")
	if gap.Fields["detail"] == "" {
		t.Fatalf("覆盖缺口缺少 detail: %+v", gap.Fields)
	}
	obs := findRecord(t, records, "cline", "PreToolUse")
	if obs.ProductVersion != fixtureUname {
		t.Fatalf("product_version = %q，期望 %q", obs.ProductVersion, fixtureUname)
	}
	if obs.SessionID != fixtureTask {
		t.Fatalf("session_id = %q，期望 taskId %q", obs.SessionID, fixtureTask)
	}
	if obs.SessionSource != "native" {
		t.Fatalf("session_id_source = %q，期望 native", obs.SessionSource)
	}
	if obs.Surface != "vs-code" {
		t.Fatalf("surface = %q，期望 vs-code", obs.Surface)
	}
	if obs.AdapterVersion == "" || obs.AgentInstanceID == "" {
		t.Fatalf("adapter_version/agent_instance_id 不能为空: %+v", obs)
	}
	if obs.Fields["cline_version"] != fixtureUname {
		t.Fatalf("cline_version 字段 = %v", obs.Fields["cline_version"])
	}
	if obs.Fields["tool_name"] != "execute_command" {
		t.Fatalf("tool_name = %v", obs.Fields["tool_name"])
	}

	// DLP：字段与原始载荷都必须是不可逆占位符，不能留下原文。
	input, ok := obs.Fields["tool_input"].(map[string]any)
	if !ok {
		t.Fatalf("tool_input 映射错误: %v", obs.Fields["tool_input"])
	}
	command, _ := input["command"].(string)
	if strings.Contains(command, clineTestSecret) {
		t.Fatalf("tool_input.command 未脱敏: %q", command)
	}
	if !strings.Contains(command, secretMark) {
		t.Fatalf("tool_input.command 缺少 DLP 占位符 %q: %q", secretMark, command)
	}
	if len(obs.Raw) == 0 {
		t.Fatal("spool 记录缺少脱敏后的 native_payload")
	}
	if bytes.Contains(obs.Raw, []byte(clineTestSecret)) {
		t.Fatalf("native_payload 泄露测试密钥: %s", obs.Raw)
	}
	if !bytes.Contains(obs.Raw, []byte(secretMark)) {
		t.Fatalf("native_payload 缺少 DLP 占位符: %s", obs.Raw)
	}
	meta, ok := obs.Fields["_axivow_dlp"].(map[string]any)
	if !ok {
		t.Fatalf("缺少 _axivow_dlp 元数据: %v", obs.Fields)
	}
	if meta["applied"] != false {
		t.Fatalf("_axivow_dlp.applied 必须为 false: %v", meta)
	}
	if !containsAny(meta["categories"], "secret.api_key") {
		t.Fatalf("_axivow_dlp.categories 缺少 secret.api_key: %v", meta)
	}

	// 覆盖声明：被观察字段为 observed，未出现字段明确 not_observed。
	states := map[string]string{}
	for _, cov := range obs.Coverage {
		states[cov.Path] = cov.State
	}
	if states["tool_input"] != "observed" {
		t.Fatalf("tool_input 覆盖状态 = %q，期望 observed", states["tool_input"])
	}
	if states["prompt"] != "not_observed" {
		t.Fatalf("prompt 覆盖状态 = %q，期望 not_observed", states["prompt"])
	}

	// 离线路径只记录覆盖缺口，不产生策略决定记录：本地策略 Mode 不再驱动
	// 规则执行，D1=C 语义下不得伪报 would_block 或已阻断。
	if countRecords(records, "cline", "AxivowPolicyDecision") != 0 {
		t.Fatal("离线观察路径不应产生 AxivowPolicyDecision")
	}

	// 测试密钥不得出现在 raw、归一化工具入参或覆盖缺口里。无平台策略时 DLP
	// 默认在 `_axivow_dlp.detections[].original` 保留有界原文样本（控制台
	// “查看原文”依赖它），该受控元数据是唯一允许出现原文的位置。
	for _, rec := range records {
		if bytes.Contains(rec.Raw, []byte(clineTestSecret)) {
			t.Fatalf("%s 的 raw 含测试密钥原文", rec.NativeEventName)
		}
		fields := rec.Fields
		if rec.NativeEventName == "PreToolUse" {
			fields = make(map[string]any, len(rec.Fields))
			for k, v := range rec.Fields {
				if k != "_axivow_dlp" {
					fields[k] = v
				}
			}
		}
		data, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(clineTestSecret)) {
			t.Fatalf("%s 的归一化字段含测试密钥原文", rec.NativeEventName)
		}
	}
}

// TestClineHookInstallAndUninstallGate 覆盖脚本安装 → 安装脚本真实执行 →
// 未授权卸载门禁：6 个脚本、第 2 行 marker、0755、manifest 哈希、用户文件
// 保留；拒绝卸载后全部文件原样保留（清理语义由 adapter 单测覆盖）。
func TestClineHookInstallAndUninstallGate(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("Windows 需要真实 Documents 目录与 PowerShell 执行策略，见实机验收")
	}
	env := newHookEnv(t, denyPreToolUsePolicy)

	res := env.install(t)
	if res.code != 0 {
		t.Fatalf("install 退出码 = %d，stderr=%s", res.code, res.stderr)
	}
	entries, err := os.ReadDir(env.hooksDir)
	if err != nil {
		t.Fatalf("读取 Hook 目录失败: %v", err)
	}
	if len(entries) != len(clineEvents) {
		t.Fatalf("安装脚本数 = %d，期望 %d", len(entries), len(clineEvents))
	}
	for _, event := range clineEvents {
		path := filepath.Join(env.hooksDir, hookFileName(event))
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("读取脚本 %s 失败: %v", event, err)
		}
		lines := strings.Split(string(data), "\n")
		if len(lines) < 2 || lines[1] != clineMarker {
			t.Fatalf("%s 第 2 行不是所有权 marker: %q", event, data)
		}
		if !strings.Contains(string(data), "--agent cline --event "+event) {
			t.Fatalf("%s 脚本命令错误: %s", event, data)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o755 {
			t.Fatalf("%s 权限 = %o，期望 755", event, info.Mode().Perm())
		}
	}

	manifestData, err := os.ReadFile(env.manifestPath)
	if err != nil {
		t.Fatalf("读取 manifest 失败: %v", err)
	}
	var manifest struct {
		Schema   string `json:"schema"`
		Client   string `json:"client"`
		HooksDir string `json:"hooks_dir"`
		Entries  []struct {
			Event  string `json:"event"`
			Path   string `json:"path"`
			SHA256 string `json:"sha256"`
			Mode   string `json:"mode"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(manifestData, &manifest); err != nil {
		t.Fatalf("解析 manifest 失败: %v", err)
	}
	if manifest.Schema != clineSchema || manifest.Client != "vscode-extension" {
		t.Fatalf("manifest schema/client 错误: %+v", manifest)
	}
	if manifest.HooksDir != env.hooksDir {
		t.Fatalf("manifest hooks_dir = %q，期望 %q", manifest.HooksDir, env.hooksDir)
	}
	if len(manifest.Entries) != len(clineEvents) {
		t.Fatalf("manifest 条目数 = %d", len(manifest.Entries))
	}
	for _, entry := range manifest.Entries {
		data, err := os.ReadFile(entry.Path)
		if err != nil {
			t.Fatalf("读取 %s 失败: %v", entry.Path, err)
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != entry.SHA256 {
			t.Fatalf("%s 哈希与 manifest 不一致", entry.Event)
		}
		if entry.Mode != "0755" {
			t.Fatalf("%s manifest mode = %q", entry.Event, entry.Mode)
		}
	}

	// 执行真实安装脚本：Cline 就是这样调用 Axivow 的。
	script := exec.Command(filepath.Join(env.hooksDir, hookFileName("PreToolUse")))
	script.Env = commandEnv(env.home)
	script.Stdin = bytes.NewReader(preToolUseWithSecret(t))
	var stdout, stderr bytes.Buffer
	script.Stdout = &stdout
	script.Stderr = &stderr
	if err := script.Run(); err != nil {
		t.Fatalf("执行安装脚本失败: %v (%s)", err, stderr.Bytes())
	}
	if len(stdout.Bytes()) != 0 {
		t.Fatalf("Cline 未实机验证时不得输出 cancel，实际 %q", stdout.Bytes())
	}
	records := env.spoolRecords(t)
	assertClineObserveOnly(t, records)
	if countRecords(records, "cline", "PreToolUse") != 1 {
		t.Fatal("安装脚本执行后 spool 中没有 PreToolUse 记录")
	}

	// 用户自有同名文件不归 Axivow 所有，卸载必须保留。
	userFile := filepath.Join(env.hooksDir, "UserOwnedHook")
	userContent := []byte("#!/bin/sh\necho user hook\n")
	if err := os.WriteFile(userFile, userContent, 0o644); err != nil {
		t.Fatal(err)
	}

	// 未授权的 CLI 卸载必须被安全门禁拒绝，脚本、用户文件与 manifest 保持
	// 原样；条目清理语义由 agent/internal/adapter/cline 的卸载单测覆盖。
	res = env.uninstall(t)
	assertUninstallDenied(t, res.code, string(res.stderr))
	for _, event := range clineEvents {
		if _, err := os.Stat(filepath.Join(env.hooksDir, hookFileName(event))); err != nil {
			t.Fatalf("拒绝卸载后应保留 %s 脚本: %v", event, err)
		}
	}
	kept, err := os.ReadFile(userFile)
	if err != nil || !bytes.Equal(kept, userContent) {
		t.Fatalf("用户文件被修改或删除: %v (%s)", err, kept)
	}
	if _, err := os.Stat(env.manifestPath); err != nil {
		t.Fatalf("拒绝卸载后 manifest 应保留: %v", err)
	}
}

// TestClineHookInstallRejectsUserOwnedFile 覆盖同名用户 hook 冲突：整次安装
// 失败、不覆盖、不留半套脚本。
func TestClineHookInstallRejectsUserOwnedFile(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("Windows 文件名与权限规则不同，见实机验收")
	}
	env := newHookEnv(t, denyPreToolUsePolicy)
	if err := os.MkdirAll(env.hooksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	conflictPath := filepath.Join(env.hooksDir, hookFileName("PreToolUse"))
	userContent := []byte("#!/bin/sh\necho user own pretooluse\n")
	if err := os.WriteFile(conflictPath, userContent, 0o755); err != nil {
		t.Fatal(err)
	}

	res := env.install(t)
	if res.code == 0 {
		t.Fatal("存在同名用户 hook 时安装必须失败")
	}
	if !bytes.Contains(res.stderr, []byte("冲突")) {
		t.Fatalf("安装失败原因未说明冲突: %s", res.stderr)
	}
	kept, err := os.ReadFile(conflictPath)
	if err != nil || !bytes.Equal(kept, userContent) {
		t.Fatalf("用户同名文件被覆盖: %v (%s)", err, kept)
	}
	if _, err := os.Stat(filepath.Join(env.hooksDir, hookFileName("TaskStart"))); !os.IsNotExist(err) {
		t.Fatalf("冲突时不应留下半套脚本: %v", err)
	}
	if _, err := os.Stat(env.manifestPath); !os.IsNotExist(err) {
		t.Fatalf("冲突时不应写 manifest: %v", err)
	}
}

// TestClineHookHooksEnabled 覆盖 hooksEnabled 只读与显式托管两种行为及卸载恢复。
func TestClineHookHooksEnabled(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("Windows 需要真实 Documents 目录，见实机验收")
	}
	env := newHookEnv(t, denyPreToolUsePolicy)
	globalState := filepath.Join(env.home, ".cline", "data", "globalState.json")
	if err := os.MkdirAll(filepath.Dir(globalState), 0o700); err != nil {
		t.Fatal(err)
	}
	writeHooksEnabled := func(enabled bool) {
		data := fmt.Sprintf(`{"hooksEnabled": %t, "otherKey": "keep"}`, enabled)
		if err := os.WriteFile(globalState, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	readHooksEnabled := func() bool {
		data, err := os.ReadFile(globalState)
		if err != nil {
			t.Fatalf("读取 globalState 失败: %v", err)
		}
		var root map[string]any
		if err := json.Unmarshal(data, &root); err != nil {
			t.Fatalf("globalState 不是合法 JSON: %v", err)
		}
		if root["otherKey"] != "keep" {
			t.Fatalf("安装器改写了未知键: %v", root)
		}
		enabled, _ := root["hooksEnabled"].(bool)
		return enabled
	}
	writeHooksEnabled(false)

	// 默认 manage_hooks_enabled=false：安装不得改写用户开关；未授权卸载
	// 被安全门禁拒绝后同样不得改写。
	if res := env.install(t); res.code != 0 {
		t.Fatalf("install: %s", res.stderr)
	}
	if readHooksEnabled() {
		t.Fatal("默认安装不得把 hooksEnabled 改为 true")
	}
	res := env.uninstall(t)
	assertUninstallDenied(t, res.code, string(res.stderr))
	if readHooksEnabled() {
		t.Fatal("拒绝卸载不得改写 hooksEnabled")
	}

	// 显式托管：安装改为 true，并保留其他键。恢复原值发生在获得授权的
	// 真实卸载流程中，由 adapter 单测覆盖；L2 的未授权卸载只能断言开关
	// 未被改写。
	env.writeConfig(t, true)
	if res := env.install(t); res.code != 0 {
		t.Fatalf("install(manage): %s", res.stderr)
	}
	if !readHooksEnabled() {
		t.Fatal("manage_hooks_enabled=true 时安装应把 hooksEnabled 置为 true")
	}
	res = env.uninstall(t)
	assertUninstallDenied(t, res.code, string(res.stderr))
	if !readHooksEnabled() {
		t.Fatal("拒绝卸载后 hooksEnabled 应保持 manage 安装后的 true")
	}
}

// TestClineHookUninstallPreservesTamperedScript 覆盖完整性校验：脚本被篡改后
// 卸载必须保留并报告冲突，manifest 保留以便修复后重试。
func TestClineHookUninstallPreservesTamperedScript(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("Windows 脚本为 .ps1，见实机验收")
	}
	env := newHookEnv(t, denyPreToolUsePolicy)
	if res := env.install(t); res.code != 0 {
		t.Fatalf("install: %s", res.stderr)
	}
	tampered := filepath.Join(env.hooksDir, hookFileName("PreToolUse"))
	original, err := os.ReadFile(tampered)
	if err != nil {
		t.Fatal(err)
	}
	tamperedContent := append(append([]byte{}, original...), []byte("# tampered by user\n")...)
	if err := os.WriteFile(tampered, tamperedContent, 0o755); err != nil {
		t.Fatal(err)
	}

	// CLI 卸载在到达完整性校验前就被安全门禁拒绝；这里断言拒绝原因明确，
	// 篡改脚本与 manifest 保持原样。哈希冲突的保留语义由 adapter 单测覆盖。
	res := env.uninstall(t)
	assertUninstallDenied(t, res.code, string(res.stderr))
	kept, err := os.ReadFile(tampered)
	if err != nil || !bytes.Equal(kept, tamperedContent) {
		t.Fatalf("被篡改脚本被删除或改写: %v", err)
	}
	if _, err := os.Stat(env.manifestPath); err != nil {
		t.Fatalf("存在冲突时 manifest 应保留: %v", err)
	}
}

// TestClineHookHelperAndLocalFallback 断言 helper 路径与本地回退都按离线语义
// 只观察（不产生 AxivowPolicyDecision），且只有回退路径记录
// AxivowHelperUnavailable。
func TestClineHookHelperAndLocalFallback(t *testing.T) {
	env := newHookEnv(t, denyPreToolUsePolicy)
	payload := preToolUseWithSecret(t)

	stop := startHelper(t, env)
	helperRes := env.runHook(t, payload)
	if helperRes.code != 0 {
		t.Fatalf("helper 路径 hook 退出码 = %d，stderr=%s", helperRes.code, helperRes.stderr)
	}
	if len(helperRes.stdout) != 0 {
		t.Fatalf("Cline 未实机验证时不得输出 cancel，实际 %q", helperRes.stdout)
	}

	records := env.spoolRecords(t)
	assertClineObserveOnly(t, records)
	if countRecords(records, "cline", "AxivowHelperUnavailable") != 0 {
		t.Fatal("helper 可达时不应记录 AxivowHelperUnavailable")
	}
	if countRecords(records, "cline", "PreToolUse") != 1 {
		t.Fatal("helper 路径应恰好记录一个 PreToolUse 事件")
	}
	stop()

	// 本地回退：写一个 loopback 但不可达的 helper 地址。
	statePath := filepath.Join(filepath.Dir(env.spoolPath), "helper.json")
	unreachable := `{"url":"http://127.0.0.1:1","capability":"` + strings.Repeat("0", 64) + `"}`
	if err := os.WriteFile(statePath, []byte(unreachable), 0o600); err != nil {
		t.Fatal(err)
	}
	before := len(env.spoolRecords(t))
	localRes := env.runHook(t, payload)
	if localRes.code != 0 {
		t.Fatalf("本地回退 hook 退出码 = %d，stderr=%s", localRes.code, localRes.stderr)
	}
	if len(localRes.stdout) != 0 {
		t.Fatalf("本地回退也不得输出 cancel，实际 %q", localRes.stdout)
	}
	after := env.spoolRecords(t)
	if len(after) <= before {
		t.Fatal("本地回退未写入事件")
	}
	appended := after[before:]
	if countRecords(appended, "cline", "AxivowHelperUnavailable") != 1 {
		t.Fatal("本地回退必须记录 AxivowHelperUnavailable")
	}
	if countRecords(appended, "cline", "PreToolUse") != 1 {
		t.Fatal("本地回退必须记录 PreToolUse 事件")
	}
	assertClineObserveOnly(t, appended)
	findClineGap(t, appended, "")
}

// startHelper 启动 helper 子进程并等待 helper.json 写入可用 URL；返回的 stop
// 会终止进程并等待退出。
func startHelper(t *testing.T, env *hookEnv) func() {
	t.Helper()
	cmd := exec.Command(clineAgent(t), "helper", "--config", env.configPath)
	cmd.Env = commandEnv(env.home)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("启动 helper 失败: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	statePath := filepath.Join(filepath.Dir(env.spoolPath), "helper.json")
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			t.Fatalf("helper 提前退出: %v (%s%s)", err, stdout.Bytes(), stderr.Bytes())
		default:
		}
		data, err := os.ReadFile(statePath)
		if err == nil {
			var state struct {
				URL string `json:"url"`
			}
			if json.Unmarshal(data, &state) == nil && state.URL != "" {
				return func() {
					if cmd.Process != nil {
						_ = cmd.Process.Signal(os.Interrupt)
					}
					select {
					case <-done:
					case <-time.After(5 * time.Second):
						if cmd.Process != nil {
							_ = cmd.Process.Kill()
						}
						<-done
					}
				}
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	<-done
	t.Fatalf("helper 未在 10s 内就绪: %s%s", stdout.Bytes(), stderr.Bytes())
	return nil
}

func containsAny(value any, want string) bool {
	switch v := value.(type) {
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok && s == want {
				return true
			}
		}
	case []string:
		for _, item := range v {
			if item == want {
				return true
			}
		}
	case string:
		return v == want
	}
	return false
}
