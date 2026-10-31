// WorkBuddy Hook 的本地端到端测试：stdin 信封 → 解析/normalize → 本地 DLP →
// 本地策略决定 → spool JSONL / stdout。
//
// 覆盖范围只包括不依赖 Backend 的路径，全部使用合成数据，不启动网络服务：
// spool 上报、ACK 续传与策略下发属于 Agent-Backend 集成部分，需在有 Backend
// 的环境执行，因此这里没有需要按环境跳过的网络用例。
//
// 实机触发（真实 WorkBuddy 宿主）不在自动化测试范围内，见
// docs/architecture/workbuddy-adapter-hooks.md 的“实机验证记录”。

package workbuddy_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter/workbuddy"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

const (
	testAgentInstanceID = "e2e-inst"
	testExePath         = "/opt/axivow-agent"
	testConfigPath      = "/etc/axivow/agent.yaml"
)

// userPromptSubmitFixture 是合成的 UserPromptSubmit 信封：会话、路径和提示词
// 均为虚构内容，不含真实凭据。
const userPromptSubmitFixture = `{
  "session_id": "e2e-session-0001",
  "transcript_path": "~/.workbuddy/projects/-Users-e2e-demo/e2e-session-0001.jsonl",
  "cwd": "/Users/e2e/demo",
  "permission_mode": "default",
  "generation_id": "gen-e2e-0001",
  "hook_event_name": "UserPromptSubmit",
  "prompt": "请扫描 src/ 目录，列出可能泄露凭证的文件。"
}`

// credentialFixture 与 userPromptSubmitFixture 结构相同，只在 prompt 中放入一个
// 合成 API Key，用于断言凭证不会落盘。
const credentialFixture = `{
  "session_id": "e2e-session-0002",
  "cwd": "/Users/e2e/demo",
  "permission_mode": "default",
  "generation_id": "gen-e2e-0002",
  "hook_event_name": "UserPromptSubmit",
  "prompt": "请确认这个密钥是否有效：sk-ant-e2efixturekey0000000000"
}`

// syntheticAPIKey 必须与 credentialFixture 中的值一致。
const syntheticAPIKey = "sk-ant-e2efixturekey0000000000"

func readEventRecords(t *testing.T, path string) []runtime.EventRecord {
	t.Helper()
	records, _, err := runtime.ReadEventRecords(path, 0)
	if err != nil {
		t.Fatalf("读取 spool %s 失败: %v", path, err)
	}
	return records
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", path, err)
	}
	return string(data)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("创建目录 %s 失败: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("写入 %s 失败: %v", path, err)
	}
}

// TestWorkBuddyHookToSpool 验证一次 UserPromptSubmit Hook 调用把事件归因到
// workbuddy、保留原生事件名，并且 Observe 默认策略输出合法的 {}。
func TestWorkBuddyHookToSpool(t *testing.T) {
	spoolPath := filepath.Join(t.TempDir(), "events.jsonl")
	var out bytes.Buffer

	if err := workbuddy.HandleHook(
		strings.NewReader(userPromptSubmitFixture),
		&out,
		runtime.DefaultObservePolicy(),
		spoolPath,
		testAgentInstanceID,
	); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}

	if got := out.String(); got != "{}\n" {
		t.Fatalf("observe 模式 stdout = %q, want %q", got, "{}\n")
	}

	records := readEventRecords(t, spoolPath)
	if len(records) == 0 {
		t.Fatal("spool 中没有事件记录")
	}
	obs := records[0]
	if obs.AgentProduct != "workbuddy" {
		t.Fatalf("AgentProduct = %q, want workbuddy", obs.AgentProduct)
	}
	if obs.NativeEventName != "UserPromptSubmit" {
		t.Fatalf("NativeEventName = %q, want UserPromptSubmit", obs.NativeEventName)
	}
	if obs.NativeSessionID != "e2e-session-0001" {
		t.Fatalf("NativeSessionID = %q", obs.NativeSessionID)
	}
	if obs.AgentInstanceID != testAgentInstanceID {
		t.Fatalf("AgentInstanceID = %q", obs.AgentInstanceID)
	}
	if prompt, _ := obs.Fields["prompt"].(string); !strings.Contains(prompt, "扫描 src/") {
		t.Fatalf("fields.prompt = %v", obs.Fields["prompt"])
	}
	// 无规则命中时不应产生策略决定事件。
	if len(records) != 1 {
		t.Fatalf("Observe 默认策略下记录数 = %d, want 1: %+v", len(records), records)
	}
}

// TestWorkBuddyHookScrubsCredentialBeforeSpool 验证 DLP 在写盘前脱敏：原始
// spool 文件、字段与 Raw 中都不能出现凭证原文。
func TestWorkBuddyHookScrubsCredentialBeforeSpool(t *testing.T) {
	spoolPath := filepath.Join(t.TempDir(), "events.jsonl")
	var out bytes.Buffer

	if err := workbuddy.HandleHook(
		strings.NewReader(credentialFixture),
		&out,
		runtime.DefaultObservePolicy(),
		spoolPath,
		testAgentInstanceID,
	); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if got := out.String(); got != "{}\n" {
		t.Fatalf("observe 模式 stdout = %q, want %q", got, "{}\n")
	}

	rawSpool := readFile(t, spoolPath)
	if strings.Contains(rawSpool, syntheticAPIKey) {
		t.Fatal("spool 文件中出现凭证原文")
	}
	if !strings.Contains(rawSpool, "[已脱敏:secret.api_key]") {
		t.Fatalf("spool 中缺少凭据脱敏占位符: %s", rawSpool)
	}

	records := readEventRecords(t, spoolPath)
	if len(records) == 0 {
		t.Fatal("spool 中没有事件记录")
	}
	prompt, _ := records[0].Fields["prompt"].(string)
	if strings.Contains(prompt, syntheticAPIKey) {
		t.Fatalf("fields.prompt 未脱敏: %q", prompt)
	}
	if !strings.Contains(string(records[0].Raw), "[已脱敏:secret.api_key]") {
		t.Fatalf("Raw 未脱敏: %s", records[0].Raw)
	}
}

// TestWorkBuddyHookDenyEmitsDecision 验证 Block 策略在已验证的同步控制点
// UserPromptSubmit 上输出阻断，并在 spool 中记录 emitted_deny 而不是 enforced。
func TestWorkBuddyHookDenyEmitsDecision(t *testing.T) {
	policy := runtime.DefaultObservePolicy()
	policy.Version = "e2e-policy"
	policy.Mode = runtime.ModeBlock
	policy.Rules = []runtime.Rule{{
		ID:     "e2e-prompt-deny",
		Event:  "UserPromptSubmit",
		Action: runtime.ActionDeny,
	}}

	spoolPath := filepath.Join(t.TempDir(), "events.jsonl")
	var out bytes.Buffer
	if err := workbuddy.HandleHook(
		strings.NewReader(userPromptSubmitFixture),
		&out,
		policy,
		spoolPath,
		testAgentInstanceID,
	); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}

	var decision struct {
		Continue *bool  `json:"continue"`
		Reason   string `json:"reason"`
	}
	if err := json.Unmarshal(out.Bytes(), &decision); err != nil {
		t.Fatalf("stdout 不是合法 JSON: %q: %v", out.String(), err)
	}
	if decision.Continue == nil || *decision.Continue {
		t.Fatalf("阻断输出 continue 必须为 false: %s", out.String())
	}
	if decision.Reason == "" {
		t.Fatalf("阻断输出缺少 reason: %s", out.String())
	}

	records := readEventRecords(t, spoolPath)
	if len(records) != 2 {
		t.Fatalf("记录数 = %d, want 观测 + 策略决定 2 条: %+v", len(records), records)
	}
	dec := records[1]
	if dec.NativeEventName != "AxivowPolicyDecision" {
		t.Fatalf("决定事件名 = %q", dec.NativeEventName)
	}
	if action, _ := dec.Fields["action"].(string); action != "denied" {
		t.Fatalf("action = %v, want denied", dec.Fields["action"])
	}
	status, _ := dec.Fields["execution_status"].(string)
	if status != "emitted_deny" {
		t.Fatalf("execution_status = %q, want emitted_deny", status)
	}
	if status == "enforced" {
		t.Fatal("端点不得把 hook 输出谎报为 enforced")
	}
}

// TestWorkBuddyUninstallLeavesNoResidue 验证安装/卸载只改动 Axivow 自有 Hook：
// 双数据根都安装，卸载后用户内容与用户 hook 完整保留，且无状态文件与备份残留。
func TestWorkBuddyUninstallLeavesNoResidue(t *testing.T) {
	home := t.TempDir()
	domesticRoot := filepath.Join(home, ".workbuddy")
	overseasRoot := filepath.Join(home, ".workbuddy-ai")
	userSettings := `{
  "theme": "dark",
  "hooks": {
    "UserPromptSubmit": [
      {"hooks": [{"type": "command", "command": "echo user-hook"}]}
    ]
  }
}`
	domesticSettings := filepath.Join(domesticRoot, "settings.json")
	overseasSettings := filepath.Join(overseasRoot, "settings.json")
	writeFile(t, domesticSettings, userSettings)
	writeFile(t, overseasSettings, userSettings)
	statePath := filepath.Join(home, ".axivow", "workbuddy-integration.json")

	if err := workbuddy.Install(home, testExePath, testConfigPath, statePath, 10); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("安装后缺少状态文件: %v", err)
	}
	for _, path := range []string{domesticSettings, overseasSettings} {
		data := readFile(t, path)
		if !strings.Contains(data, workbuddy.ManagedHookMarker) {
			t.Fatalf("%s 缺少 Axivow Hook: %s", path, data)
		}
		if !strings.Contains(data, `"theme": "dark"`) {
			t.Fatalf("%s 用户配置在安装时丢失: %s", path, data)
		}
	}

	if err := workbuddy.Uninstall(home, testExePath, testConfigPath, statePath); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}

	for _, path := range []string{domesticSettings, overseasSettings} {
		data := readFile(t, path)
		if strings.Contains(data, workbuddy.ManagedHookMarker) {
			t.Fatalf("%s 卸载后仍有 Axivow Hook 残留: %s", path, data)
		}
		if !strings.Contains(data, `"theme": "dark"`) {
			t.Fatalf("%s 卸载后用户配置丢失: %s", path, data)
		}
		if !strings.Contains(data, "echo user-hook") {
			t.Fatalf("%s 卸载后用户 hook 丢失: %s", path, data)
		}
		var root map[string]any
		if err := json.Unmarshal([]byte(data), &root); err != nil {
			t.Fatalf("%s 卸载后不是合法 JSON: %v", path, err)
		}
		if root["theme"] != "dark" {
			t.Fatalf("%s 顶层用户字段不完整: %v", path, root)
		}
		backups, err := filepath.Glob(path + ".axivow.*.bak")
		if err != nil {
			t.Fatal(err)
		}
		if len(backups) != 0 {
			t.Fatalf("%s 卸载后遗留 Axivow 备份: %v", path, backups)
		}
	}

	if _, err := os.Stat(statePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("卸载后状态文件仍存在: %v", err)
	}
}

// TestWorkBuddyInstallRejectsInvalidTimeout 验证超出 1–120 秒的超时不会写入
// settings.json，也不会被静默替换为默认值。
func TestWorkBuddyInstallRejectsInvalidTimeout(t *testing.T) {
	for _, timeout := range []int{-1, 0, 121} {
		home := t.TempDir()
		statePath := filepath.Join(home, ".axivow", "workbuddy-integration.json")
		err := workbuddy.Install(home, testExePath, testConfigPath, statePath, timeout)
		if !errors.Is(err, workbuddy.ErrInvalidHookTimeout) {
			t.Fatalf("timeout=%d 错误 = %v, want ErrInvalidHookTimeout", timeout, err)
		}
		if _, statErr := os.Stat(statePath); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("timeout=%d 时不得写入状态文件: %v", timeout, statErr)
		}
	}
}

// TestWorkBuddyInstallWithoutProductCreatesNothing 验证没有 WorkBuddy 数据根时
// 安装返回产品未安装，并且不创建目录或状态文件。
func TestWorkBuddyInstallWithoutProductCreatesNothing(t *testing.T) {
	home := t.TempDir()
	statePath := filepath.Join(home, ".axivow", "workbuddy-integration.json")

	err := workbuddy.Install(home, testExePath, testConfigPath, statePath, 10)
	if !errors.Is(err, workbuddy.ErrProductNotInstalled) {
		t.Fatalf("Install 错误 = %v, want ErrProductNotInstalled", err)
	}
	for _, path := range []string{
		filepath.Join(home, ".workbuddy"),
		filepath.Join(home, ".workbuddy-ai"),
		statePath,
	} {
		if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("安装失败时不得创建 %s: %v", path, statErr)
		}
	}
}
