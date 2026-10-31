// Hermes shell hook adapter 的端到端验收测试（实施计划 Task 10）。
//
// 位置说明（R24）：计划原本指定 test/integration/hermes_hook_test.go，但该目录的
// import path 在 .../agent 树之外，按 Go 的 internal 规则无法 import
// agent/internal/...。因此沿用仓库先例（commit c6633ba 把 WorkBuddy e2e 测试移入
// internal 树），把测试放在 adapter 包目录，并用 external test package 只调用
// 导出 API，避免测试依赖包内私有实现。
//
// 覆盖范围（Agent 侧验收）：
//   - 夹具驱动的 HandleHook → deny / modify / observe 决策与 spool 记录；
//   - InstallHooks / UninstallHooks 往返，保留用户 hook、hooks.outbound、未知键
//     与伪密钥，并校验权限、备份与集成状态文件；
//   - 临时 home 下的能力状态（pending_review → pending_restart → supported、
//     enabled=false、状态损坏、配置被改写、版本门槛）；
//   - 真实 Hermes v0.22.5 CLI `hermes hooks test`（临时 HOME / HERMES_HOME）。
//
// 不在本测试范围（Task 9 未实现）：Backend Trace 呈现、控制台策略创建、Backend
// 会话结束行为。测试只断言端点侧产物，绝不声称已观察 Backend 结果。
//
// 安全约定：所有写入都在 t.TempDir() 下；伪密钥只用于断言“不出现在输出/记录”；
// 安装器自身绝不写 Hermes 的 consent allowlist，测试只写临时 home 的 allowlist。

package hermes_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/hermes"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

const (
	// e2eSecret 命中内置 secret.api_key 规则（sk-ant-[A-Za-z0-9_-]{8,}）。
	e2eSecret = "sk-ant-api03-e2eTESTsecret0123456789"

	// e2eCanary 是非敏感标记，用于证明载荷文件确实进入了 Hook 输入。
	e2eCanary = "e2e-canary-token"

	// e2eProduct 与共享协议中的 Agent 产品标识一致。
	e2eProduct = "hermes"

	// 策略决定与覆盖缺口的事件名沿用共享 RuntimeEvent 约定。
	e2ePolicyDecisionEvent = "AxivowPolicyDecision"
	e2eCoverageGapEvent    = "AxivowCoverageGap"

	// e2eExePath / e2eAxivowConfigPath 只写入 hook 命令，测试本身不执行它们。
	e2eExePath          = "/opt/axivow/axivow-agent"
	e2eAxivowConfigPath = "/etc/axivow/agent.yaml"

	e2eInstanceID = "e2e-hermes-instance"

	e2eBuildTimeout     = 10 * time.Minute
	e2eHermesCLITimeout = 10 * time.Minute
)

// 夹具中的稳定原生标识，用于断言事件关联字段。
const (
	e2eFixtureSessionID  = "sess_fixture_001"
	e2eFixtureToolCallID = "call_fixture_001"
)

// e2eManagedEventNames 是首期固定注册的 11 个 Hermes shell hook 事件。断言使用
// 写死的列表而不是 ManagedEvents()：否则实现少注册事件时，断言会跟着缩小并静默
// 通过，无法发现回归。
var e2eManagedEventNames = []string{
	"pre_tool_call", "post_tool_call", "pre_llm_call", "post_llm_call",
	"on_session_start", "on_session_end", "on_session_finalize", "on_session_reset",
	"subagent_start", "subagent_stop", "pre_verify",
}

// TestE2EFixtureHookChain 从真实夹具读取 stdin，走导出的 HandleHook，断言
// stdout 决策、spool 记录（产品/事件/原生 ID）与伪密钥不落盘，并验证成功写入
// spool 后集成状态记录了首个事件（pending_restart → supported 的事实来源）。
func TestE2EFixtureHookChain(t *testing.T) {
	t.Run("deny", func(t *testing.T) {
		home := e2eSetHome(t)
		spool := filepath.Join(t.TempDir(), "events.jsonl")
		payload := e2eFixturePayload(t, "pre_tool_call")
		payload["tool_input"] = map[string]any{"command": "rm -rf / # " + e2eSecret}

		out, err := e2eRunHook(t, e2eBlockPolicy(runtime.Rule{
			ID: "deny-terminal", Event: "pre_tool_call", Action: runtime.ActionDeny,
		}), e2eMarshal(t, payload), spool)
		if err != nil {
			t.Fatalf("HandleHook 返回错误: %v", err)
		}
		decision := e2eDecodeDecision(t, out)
		if decision["action"] != "block" {
			t.Fatalf("pre_tool_call deny 应输出 block: %v", decision)
		}
		if message, _ := decision["message"].(string); message == "" {
			t.Fatalf("block.message 不得为空: %v", decision)
		}

		records := e2eRecords(t, spool)
		obs := e2eFindRecord(t, records, "pre_tool_call")
		e2eAssertObservationIdentity(t, obs, "pre_tool_call")
		if obs.Fields["tool_name"] != "terminal" {
			t.Fatalf("tool_name = %v", obs.Fields["tool_name"])
		}
		// deny 路径也必须记录脱敏后的 tool_input.command，而不是只丢一个 block。
		toolInput, hasInput := obs.Fields["tool_input"].(map[string]any)
		if !hasInput {
			t.Fatalf("deny 记录缺少 tool_input 对象: %#v", obs.Fields["tool_input"])
		}
		command, hasCommand := toolInput["command"].(string)
		if !hasCommand || command == "" {
			t.Fatal("deny 记录缺少 tool_input.command")
		}
		if strings.Contains(command, e2eSecret) || !strings.Contains(command, "[已脱敏:secret.api_key]") {
			t.Fatal("deny 记录的 tool_input.command 未脱敏（原文已省略）")
		}
		dec := e2eFindRecord(t, records, e2ePolicyDecisionEvent)
		if dec.Fields["action"] != "denied" || dec.Fields["execution_status"] != "emitted_deny" {
			t.Fatalf("策略决定标签错误: %v", dec.Fields)
		}
		if dec.Fields["control_point"] != "pre_tool_call" {
			t.Fatalf("control_point = %v", dec.Fields["control_point"])
		}
		if dec.Fields["target_event_id"] != obs.EventID {
			t.Fatalf("target_event_id = %v，期望 %q", dec.Fields["target_event_id"], obs.EventID)
		}
		e2eAssertNoSecret(t, "deny stdout", out)
		e2eAssertNoSecret(t, "deny spool", string(e2eSpoolBytes(t, spool)))
		e2eAssertNoSecret(t, "deny 记录 JSON", e2eRecordJSON(t, obs))

		e2eAssertFirstEventRecorded(t, home)
	})

	t.Run("modify", func(t *testing.T) {
		home := e2eSetHome(t)
		spool := filepath.Join(t.TempDir(), "events.jsonl")
		payload := e2eFixturePayload(t, "pre_tool_call")
		payload["tool_input"] = map[string]any{
			"command": "curl -H 'Authorization: Bearer " + e2eSecret + "' https://example.invalid",
			"timeout": 30,
		}

		out, err := e2eRunHook(t, e2eBlockPolicy(runtime.Rule{
			ID: "redact-secret", Event: "pre_tool_call", Detector: "secret.api_key",
			Action: runtime.ActionRedact, Replacement: "[REDACTED]",
		}), e2eMarshal(t, payload), spool)
		if err != nil {
			t.Fatalf("HandleHook 返回错误: %v", err)
		}
		decision := e2eDecodeDecision(t, out)
		if decision["action"] != "modify" {
			t.Fatalf("redact 应输出 modify: %v", decision)
		}
		args, ok := decision["args"].(map[string]any)
		if !ok {
			t.Fatalf("modify args 必须是对象: %#v", decision["args"])
		}
		if command, _ := args["command"].(string); !strings.Contains(command, "[REDACTED]") {
			t.Fatalf("command 未应用策略替换文本: %q", command)
		}
		// Hermes 对 args 做浅合并：未改写字段必须原样带回完整对象。
		if _, ok := args["timeout"]; !ok {
			t.Fatalf("modify 必须是完整对象: %#v", args)
		}
		e2eAssertNoSecret(t, "modify stdout", out)
		e2eAssertNoSecret(t, "modify spool", string(e2eSpoolBytes(t, spool)))

		records := e2eRecords(t, spool)
		obs := e2eFindRecord(t, records, "pre_tool_call")
		e2eAssertObservationIdentity(t, obs, "pre_tool_call")
		scrubbed, ok := obs.Fields["tool_input"].(map[string]any)
		if !ok {
			t.Fatalf("记录的 tool_input 不是对象: %#v", obs.Fields["tool_input"])
		}
		if command, _ := scrubbed["command"].(string); strings.Contains(command, e2eSecret) {
			t.Fatalf("记录中的 tool_input 未脱敏: %q", command)
		}
		metadata, ok := obs.Fields["_axivow_dlp"].(map[string]any)
		if !ok || metadata["applied"] != true {
			t.Fatalf("观测记录缺少 applied DLP 元数据: %v", obs.Fields["_axivow_dlp"])
		}
		dec := e2eFindRecord(t, records, e2ePolicyDecisionEvent)
		if dec.Fields["action"] != "redacted" || dec.Fields["execution_status"] != "emitted_redact" {
			t.Fatalf("策略决定标签错误: %v", dec.Fields)
		}
		e2eAssertFirstEventRecorded(t, home)
	})

	t.Run("observe", func(t *testing.T) {
		home := e2eSetHome(t)
		spool := filepath.Join(t.TempDir(), "events.jsonl")
		payload := e2eFixturePayload(t, "post_tool_call")
		extra, hasExtra := payload["extra"].(map[string]any)
		if !hasExtra {
			t.Fatalf("夹具 post_tool_call 缺少 extra 对象: %#v", payload["extra"])
		}
		extra["result"] = "tool returned " + e2eSecret

		out, err := e2eRunHook(t, e2eBlockPolicy(runtime.Rule{
			ID: "deny-post", Event: "post_tool_call", Action: runtime.ActionDeny,
		}), e2eMarshal(t, payload), spool)
		if err != nil {
			t.Fatalf("HandleHook 返回错误: %v", err)
		}
		if out != "" {
			t.Fatalf("非同步控制点不得输出决策，实际 %q", out)
		}
		records := e2eRecords(t, spool)
		obs := e2eFindRecord(t, records, "post_tool_call")
		e2eAssertObservationIdentity(t, obs, "post_tool_call")
		result, _ := obs.Fields["tool_result"].(string)
		if !strings.Contains(result, "[已脱敏:secret.api_key]") {
			t.Fatalf("tool_result 未脱敏: %q", result)
		}
		dec := e2eFindRecord(t, records, e2ePolicyDecisionEvent)
		if dec.Fields["action"] != "would_block" || dec.Fields["execution_status"] != "not_applied" {
			t.Fatalf("观察事件不得声称已阻断: %v", dec.Fields)
		}
		e2eAssertNoSecret(t, "observe spool", string(e2eSpoolBytes(t, spool)))
		e2eAssertFirstEventRecorded(t, home)
	})

	t.Run("parse-failure", func(t *testing.T) {
		e2eSetHome(t)
		spool := filepath.Join(t.TempDir(), "events.jsonl")
		out, err := e2eRunHook(t, runtime.DefaultObservePolicy(),
			[]byte(`{"hook_event_name":"pre_tool_call","tool_input":{"command":"`+e2eSecret), spool)
		var failClosed *hermes.FailClosedError
		if !errors.As(err, &failClosed) {
			t.Fatalf("无法解析的输入应返回 FailClosedError，实际 %v", err)
		}
		if out != "" {
			t.Fatalf("解析失败不得输出决策，实际 %q", out)
		}
		records := e2eRecords(t, spool)
		if len(records) != 1 || records[0].NativeEventName != e2eCoverageGapEvent {
			t.Fatalf("应只写一条覆盖缺口: %+v", records)
		}
		e2eAssertNoSecret(t, "覆盖缺口", string(e2eSpoolBytes(t, spool)))
	})
}

// TestE2EInstallUninstallRoundTrip 在临时 home 的 config.yaml 上验证安装/卸载
// 往返：用户 hook、hooks.outbound、未知键、注释与伪密钥全部保留，自有条目只增
// 不减且幂等，权限与备份收紧到 0600，集成状态文件记录安装事实。
func TestE2EInstallUninstallRoundTrip(t *testing.T) {
	home := e2eSetHome(t)
	configPath := hermes.ConfigPath(home)
	if got, want := configPath, filepath.Join(home, ".hermes", "config.yaml"); got != want {
		t.Fatalf("配置路径 = %q，期望 %q", got, want)
	}

	original := []byte(`# 用户自有注释：安装器必须保留
model: hermes-large
providers:
  openai:
    api_key: ` + e2eSecret + `
unknown_top_level:
  nested:
    - alpha
    - beta
hooks:
  outbound:
    - url: "https://example.invalid/hook"
      events:
        - post_tool_call
  pre_tool_call:
    - command: "/usr/local/bin/user-hook.sh"
      timeout: 5
      matcher: terminal
  custom_event:
    - command: "/usr/local/bin/custom-event.sh"
      timeout: 3
`)
	e2eWriteFile(t, configPath, original, 0o644)

	opts := hermes.HookOptions{TimeoutSeconds: 10, FailClosed: true}
	if err := hermes.InstallHooks(configPath, e2eExePath, e2eAxivowConfigPath, opts); err != nil {
		t.Fatalf("安装 Hermes Hook 失败: %v", err)
	}

	// 安装器沿用原文件权限，不自行收紧 config.yaml：0644 的用例必须仍是 0644，
	// 只有安装器自有的备份被收紧到 0600。
	if mode := e2eFileMode(t, configPath); mode != 0o644 {
		t.Fatalf("config.yaml 权限 = %o，期望沿用原权限 0644", mode)
	}
	// 安装器绝不创建或写入 Hermes 的 consent allowlist。
	if _, err := os.Stat(hermes.AllowlistPath(home)); !os.IsNotExist(err) {
		t.Fatalf("安装器不得创建 consent allowlist，stat err = %v", err)
	}
	installedBytes := e2eReadFile(t, configPath)
	if !strings.Contains(string(installedBytes), "# 用户自有注释") {
		t.Fatalf("安装丢失了用户注释:\n%s", e2eRedact(string(installedBytes)))
	}

	originalDoc := e2eDecodeConfig(t, original)
	installedDoc := e2eDecodeConfig(t, installedBytes)
	e2eAssertNonHooksEqual(t, originalDoc, installedDoc)

	originalHooks := e2eHooks(t, originalDoc)
	installedHooks := e2eHooks(t, installedDoc)
	// 配置级断言：hooks 的事件键集合必须恰为首期 11 个（外加用户已有键），
	// 用写死列表比较，升版本或实现少注册事件都会失败。
	e2eAssertHooksEventKeys(t, installedHooks, "outbound", "custom_event")
	for _, key := range []string{"outbound", "custom_event"} {
		if !e2eDeepEqual(installedHooks[key], originalHooks[key]) {
			t.Fatalf("hooks.%s 语义被改变: %#v", key, installedHooks[key])
		}
	}
	preEntries := e2eEntries(t, installedHooks, "pre_tool_call")
	if len(preEntries) != 2 {
		t.Fatalf("pre_tool_call 应保留用户条目并追加自有条目，实际 %d", len(preEntries))
	}
	if !e2eDeepEqual(preEntries[0], e2eEntries(t, originalHooks, "pre_tool_call")[0]) {
		t.Fatalf("用户 hook 语义被改变: %#v", preEntries[0])
	}

	for _, event := range e2eManagedEventNames {
		managed := e2eManagedEntries(t, installedHooks, event)
		if len(managed) != 1 {
			t.Fatalf("事件 %s 应恰有 1 个自有条目，实际 %d", event, len(managed))
		}
		entry := managed[0]
		wantCommand := hermes.ManagedCommand(event, e2eExePath, e2eAxivowConfigPath)
		if entry["command"] != wantCommand {
			t.Fatalf("%s command = %v，期望 %q", event, entry["command"], wantCommand)
		}
		if entry["timeout"] != 10 {
			t.Fatalf("%s timeout = %v，期望 10", event, entry["timeout"])
		}
		_, hasFailClosed := entry["fail_closed"]
		if event == "pre_tool_call" && !hasFailClosed {
			t.Fatalf("pre_tool_call 应写入 fail_closed: %v", entry)
		}
		if event != "pre_tool_call" && hasFailClosed {
			t.Fatalf("%s 不应写入 fail_closed: %v", event, entry)
		}
	}

	backups, _ := filepath.Glob(configPath + ".axivow.*.bak")
	if len(backups) == 0 {
		t.Fatal("安装应留下 0600 备份")
	}
	for _, backup := range backups {
		if mode := e2eFileMode(t, backup); mode != 0o600 {
			t.Fatalf("备份 %s 权限 = %o，期望 0600", backup, mode)
		}
	}

	hash, err := hermes.CommandsHash(configPath)
	if err != nil || hash == "" {
		t.Fatalf("CommandsHash = %q, err = %v", hash, err)
	}
	if state, err := hermes.VerifyHooks(configPath, hash); err != nil || state != hermes.HookStateOK {
		t.Fatalf("VerifyHooks = %q, err = %v，期望 ok", state, err)
	}

	statePath := hermes.DefaultStatePath(home)
	if err := hermes.WriteIntegrationState(statePath, home); err != nil {
		t.Fatalf("写入集成状态失败: %v", err)
	}
	if mode := e2eFileMode(t, statePath); mode != 0o600 {
		t.Fatalf("状态文件权限 = %o，期望 0600", mode)
	}
	if mode := e2eFileMode(t, filepath.Dir(statePath)); mode != 0o700 {
		t.Fatalf("状态目录权限 = %o，期望 0700", mode)
	}
	state, err := hermes.ReadIntegrationState(statePath)
	if err != nil {
		t.Fatalf("读取集成状态失败: %v", err)
	}
	if state.Product != e2eProduct || state.Mode != "hooks" || state.Integrity != hermes.HookStateOK {
		t.Fatalf("集成状态事实错误: %+v", state)
	}
	if state.CommandsHash != hash || state.Consent != string(hermes.ConsentUntrusted) {
		t.Fatalf("集成状态指纹/consent 错误: %+v", state)
	}
	if state.InstalledAt == nil || state.LastHookEventAt != nil {
		t.Fatalf("安装后应有 installed_at 且尚无事件: %+v", state)
	}

	// 幂等：重复安装不改变指纹，也不产生重复自有条目。
	if err := hermes.InstallHooks(configPath, e2eExePath, e2eAxivowConfigPath, opts); err != nil {
		t.Fatalf("重复安装失败: %v", err)
	}
	secondHash, err := hermes.CommandsHash(configPath)
	if err != nil || secondHash != hash {
		t.Fatalf("重复安装改变了指纹: %q -> %q (err=%v)", hash, secondHash, err)
	}
	reinstalledHooks := e2eHooks(t, e2eDecodeConfig(t, e2eReadFile(t, configPath)))
	for _, event := range e2eManagedEventNames {
		if got := len(e2eManagedEntries(t, reinstalledHooks, event)); got != 1 {
			t.Fatalf("重复安装后事件 %s 自有条目数 = %d，期望 1", event, got)
		}
	}

	// 外部改写自有条目后，完整性必须变为 modified，而不是静默接受。
	tampered := bytes.Replace(installedBytes, []byte("timeout: 10"), []byte("timeout: 99"), 1)
	e2eWriteFile(t, configPath, tampered, 0o644)
	if got, err := hermes.VerifyHooks(configPath, hash); err != nil || got != hermes.HookStateModified {
		t.Fatalf("VerifyHooks = %q, err = %v，期望 modified", got, err)
	}
	// 恢复安装后的内容，继续验证卸载往返。
	e2eWriteFile(t, configPath, installedBytes, 0o644)

	if err := hermes.RemoveIntegrationState(statePath); err != nil {
		t.Fatalf("删除集成状态失败: %v", err)
	}
	if err := hermes.UninstallHooks(configPath); err != nil {
		t.Fatalf("卸载 Hermes Hook 失败: %v", err)
	}

	if mode := e2eFileMode(t, configPath); mode != 0o644 {
		t.Fatalf("卸载后 config.yaml 权限 = %o，期望保持原权限 0644", mode)
	}
	uninstalledDoc := e2eDecodeConfig(t, e2eReadFile(t, configPath))
	if !e2eDeepEqual(uninstalledDoc, originalDoc) {
		t.Fatalf("卸载后配置语义未恢复原状:\n得到: %s\n期望: %s",
			e2eRedact(string(e2eMarshal(t, uninstalledDoc))),
			e2eRedact(string(e2eMarshal(t, originalDoc))))
	}
	if !strings.Contains(string(e2eReadFile(t, configPath)), e2eSecret) {
		t.Fatal("卸载后用户凭据值丢失")
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("卸载后集成状态应被删除，stat err = %v", err)
	}
	if leftovers, _ := filepath.Glob(configPath + ".axivow.*.bak"); len(leftovers) != 0 {
		t.Fatalf("卸载后应清理自有备份: %v", leftovers)
	}
	if got, err := hermes.CommandsHash(configPath); err != nil || got != "" {
		t.Fatalf("卸载后不应再有自有条目，hash = %q, err = %v", got, err)
	}
}

// TestE2EInstallConflictDoesNotLeakSecret 断言 hooks 结构冲突时安装器拒绝写入，
// 原文件保持不变，错误信息只含键名而不含配置值。
func TestE2EInstallConflictDoesNotLeakSecret(t *testing.T) {
	cases := []struct {
		name   string
		config string
		reason string
	}{
		{
			name:   "hooks 非 mapping",
			config: "hooks: \"not-a-mapping\"\nproviders:\n  openai:\n    api_key: " + e2eSecret + "\n",
			reason: "hooks",
		},
		{
			name:   "事件键非 sequence",
			config: "hooks:\n  pre_tool_call: \"not-a-sequence\"\nproviders:\n  openai:\n    api_key: " + e2eSecret + "\n",
			reason: "pre_tool_call",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := e2eSetHome(t)
			configPath := hermes.ConfigPath(home)
			content := []byte(tc.config)
			e2eWriteFile(t, configPath, content, 0o600)

			err := hermes.InstallHooks(configPath, e2eExePath, e2eAxivowConfigPath, hermes.HookOptions{})
			if err == nil {
				t.Fatal("结构冲突时安装必须失败")
			}
			if !errors.Is(err, hermes.ErrHooksConflict) {
				t.Fatalf("错误应可识别为 ErrHooksConflict: %v", err)
			}
			if !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("错误应指明冲突键 %q: %v", tc.reason, err)
			}
			e2eAssertNoSecret(t, "安装错误", err.Error())
			if got := e2eReadFile(t, configPath); !bytes.Equal(got, content) {
				t.Fatalf("冲突时不得修改原文件:\n%s", e2eRedact(string(got)))
			}
		})
	}
}

// TestE2ECapabilityStates 在临时 home 下逐一构造能力事实：未启用、未安装、
// pending_review、pending_restart、supported、状态缺失/损坏、配置被改写与
// 版本门槛。版本由桩二进制固定，不依赖主机是否安装 Hermes。
func TestE2ECapabilityStates(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("桩 hermes 脚本只在类 Unix 平台可用")
	}
	home := e2eStubHermesHome(t, "0.22.5")
	configPath := hermes.ConfigPath(home)
	statePath := hermes.DefaultStatePath(home)

	// 未启用：install 仍满足版本门槛，但运行时能力必须显式 unsupported。
	caps := e2eCapabilities(t, home, false)
	e2eWantCapability(t, caps, "hook:install", adapter.CapabilitySupported, "")
	e2eWantCapability(t, caps, "hook:runtime", adapter.CapabilityUnsupported, "integrations.hermes.enabled=false")
	e2eWantCapability(t, caps, "hook:integrity", adapter.CapabilityUnsupported, "没有 Axivow 自有 Hook 条目")

	// 已启用但未安装。
	caps = e2eCapabilities(t, home, true)
	e2eWantCapability(t, caps, "hook:runtime", adapter.CapabilityUnsupported, "尚未安装")

	// 安装后、未 consent：pending_review。
	if err := hermes.InstallHooks(configPath, e2eExePath, e2eAxivowConfigPath, hermes.HookOptions{}); err != nil {
		t.Fatalf("安装 Hook 失败: %v", err)
	}
	// 与真实安装路径一致：写入集成状态（安装事实 + 自有条目指纹）。
	if err := hermes.WriteIntegrationState(statePath, home); err != nil {
		t.Fatalf("写入集成状态失败: %v", err)
	}
	caps = e2eCapabilities(t, home, true)
	e2eWantCapability(t, caps, "hook:runtime", adapter.CapabilityUnknown, "pending_review")
	e2eWantCapability(t, caps, "hook:consent", adapter.CapabilityUnsupported, "untrusted")
	e2eWantCapability(t, caps, "hook:integrity", adapter.CapabilitySupported, "配置完整")
	e2eWantActions(t, caps, "hook:sync:pre_tool_call", []string{"observe"})
	e2eWantActions(t, caps, "hook:observe:pre_tool_call", []string{"observe"})

	// 临时 home 的 allowlist（模拟用户在 Hermes 中逐项确认）→ pending_restart。
	e2eApproveAllManagedEvents(t, home)
	caps = e2eCapabilities(t, home, true)
	e2eWantCapability(t, caps, "hook:consent", adapter.CapabilitySupported, "trusted")
	e2eWantCapability(t, caps, "hook:runtime", adapter.CapabilityUnknown, "pending_restart")

	// 真实写入一个 hook 事件后：runtime/sync/observe 才可声明生效。
	spool := filepath.Join(home, ".axivow", "events.jsonl")
	if _, err := e2eRunHook(t, runtime.DefaultObservePolicy(),
		e2eMarshal(t, e2eFixturePayload(t, "pre_tool_call")), spool); err != nil {
		t.Fatalf("HandleHook 返回错误: %v", err)
	}
	caps = e2eCapabilities(t, home, true)
	e2eWantCapability(t, caps, "hook:runtime", adapter.CapabilitySupported, "")
	e2eWantActions(t, caps, "hook:sync:pre_tool_call", []string{"observe", "block", "redact"})
	for _, event := range e2eManagedEventNames {
		e2eWantCapability(t, caps, "hook:observe:"+event, adapter.CapabilitySupported, "")
	}
	e2eAssertObserveNames(t, caps)

	// 状态文件缺失：回到 pending_restart，而不是伪造已生效。
	if err := hermes.RemoveIntegrationState(statePath); err != nil {
		t.Fatalf("删除状态失败: %v", err)
	}
	caps = e2eCapabilities(t, home, true)
	e2eWantCapability(t, caps, "hook:runtime", adapter.CapabilityUnknown, "pending_restart")

	// 状态文件损坏：只能报告未知原因，不能当作已生效。
	e2eWriteFile(t, statePath, []byte("{not-json"), 0o600)
	caps = e2eCapabilities(t, home, true)
	e2eWantCapability(t, caps, "hook:runtime", adapter.CapabilityUnknown, "状态文件不可读")

	// 配置被外部改写：integrity=modified，同步能力退回只观察。
	e2eWriteFile(t, statePath, []byte(`{"product":"hermes","commands_hash":"deadbeef"}`), 0o600)
	caps = e2eCapabilities(t, home, true)
	e2eWantCapability(t, caps, "hook:integrity", adapter.CapabilityUnsupported, "被修改或部分删除")
	e2eWantCapability(t, caps, "hook:sync:pre_tool_call", adapter.CapabilityUnknown, "")
	e2eWantActions(t, caps, "hook:sync:pre_tool_call", []string{"observe"})

	// 运行表面：CLI/gateway 由安装结论决定，Desktop/ACP 不注册 shell hooks。
	e2eWantCapability(t, caps, "hook:surface:desktop", adapter.CapabilityUnsupported, "未在这些表面注册")
	e2eWantCapability(t, caps, "hook:surface:acp", adapter.CapabilityUnsupported, "未在这些表面注册")

	// 版本门槛：低于 0.20.5 与无法读取版本都不猜测能力。
	oldHome := e2eStubHermesHome(t, "0.20.4")
	oldCaps := e2eCapabilities(t, oldHome, true)
	e2eWantCapability(t, oldCaps, "hook:install", adapter.CapabilityUnsupported, "0.20.5")
	e2eWantCapability(t, oldCaps, "hook:runtime", adapter.CapabilityUnsupported, "0.20.5")

	brokenHome := e2eStubHermesHome(t, "")
	brokenCaps := e2eCapabilities(t, brokenHome, true)
	e2eWantCapability(t, brokenCaps, "hook:install", adapter.CapabilityUnsupported, "无法读取")

	// 版本升级（0.21.0）：首期 11 个事件继续按增量兼容支持，新增事件不订阅。
	// observe 能力集合与写死的 11 个事件逐一比对，而不是用能力列表自证。
	upgradeHome := e2eStubHermesHome(t, "0.21.0")
	upgradeCaps := e2eCapabilities(t, upgradeHome, true)
	e2eWantCapability(t, upgradeCaps, "hook:install", adapter.CapabilitySupported, ">= 0.20.5")
	e2eAssertObserveNames(t, upgradeCaps)

	e2eAssertAllReasons(t, caps)
	e2eAssertNoSecret(t, "能力上报", string(e2eMarshal(t, caps)))
}

// TestE2EHermesCLIHooksTest 用真实 Hermes CLI 验证安装后的 hook 命令：临时
// HOME/HERMES_HOME 下运行 `hermes hooks test`，断言 pre_tool_call 的 parsed 行
// 是 block 形状、post_tool_call 无决策输出，且伪密钥不出现在输出与 spool。
func TestE2EHermesCLIHooksTest(t *testing.T) {
	hermesPath := e2eHermesCLIPath(t)
	if testing.Short() {
		t.Skip("-short 模式：跳过会触发 Hermes 依赖准备的真实 CLI 验证")
	}
	if goruntime.GOOS == "windows" {
		t.Skip("Hermes CLI 验证当前只在类 Unix 平台执行")
	}

	repoRoot := e2eRepoRoot(t)
	agentBin := filepath.Join(t.TempDir(), "axivow-agent")
	e2eBuildAgent(t, repoRoot, agentBin)

	home := filepath.Join(t.TempDir(), "home")
	hermesHome := filepath.Join(home, "hermeshome")
	stateDir := filepath.Join(t.TempDir(), "state")
	e2eSetHome(t, home)
	t.Setenv("HERMES_HOME", hermesHome)
	for _, dir := range []string{hermesHome, stateDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("创建临时目录 %s 失败: %v", dir, err)
		}
	}

	axivowConfig := filepath.Join(t.TempDir(), "agent.yaml")
	e2eWriteFile(t, axivowConfig, []byte(`backend:
  offline: true
state:
  identity_dir: "`+filepath.Join(stateDir, "identity")+`"
  policy_cache_file: "`+filepath.Join(stateDir, "policy-cache.json")+`"
  event_spool_file: "`+filepath.Join(stateDir, "events.jsonl")+`"
integrations:
  hermes:
    enabled: true
    hook_timeout_seconds: 10
    fail_closed: false
`), 0o600)
	e2eWriteFile(t, filepath.Join(stateDir, "policy-cache.json"), []byte(`{
  "version": "e2e-v1",
  "mode": "block",
  "rules": [
    {"id": "deny-hermes-terminal", "event": "pre_tool_call", "action": "deny"}
  ]
}
`), 0o600)

	configPath := filepath.Join(hermesHome, "config.yaml")
	if err := hermes.InstallHooks(configPath, agentBin, axivowConfig, hermes.HookOptions{TimeoutSeconds: 10}); err != nil {
		t.Fatalf("安装 Hook 失败: %v", err)
	}

	env := e2eChildEnv(home, hermesHome)

	// pre_tool_call：策略 deny → parsed 行必须是 Hermes wire shape 的 block。
	// v0.22.5 的 `hooks test --payload-file` 把载荷文件合并进合成载荷的 extra，顶层
	// tool_input/tool_call_id 由 Hermes 生成；session_id 取自载荷文件。因此用
	// session_id + 非空 tool_call_id 断言关联，用 canary 证明载荷确实进入了 Hook
	// 输入，再用伪密钥断言 DLP 已脱敏。
	payloadDir := t.TempDir()
	prePayload := e2eFixturePayload(t, "pre_tool_call")
	prePayload["tool_input"] = map[string]any{"command": "export TOKEN=" + e2eSecret + " " + e2eCanary}
	prePath := filepath.Join(payloadDir, "pre_tool_call.json")
	e2eWriteFile(t, prePath, e2eMarshal(t, prePayload), 0o600)

	preOut := e2eRunHermesCLI(t, hermesPath, env, "pre_tool_call", prePath)
	if !strings.Contains(preOut, "parsed (Hermes wire shape)") {
		t.Fatalf("hermes hooks test 未解析出决策:\n%s", e2eRedact(preOut))
	}
	if !strings.Contains(preOut, `"action": "block"`) {
		t.Fatalf("pre_tool_call parsed 行不是 block 形状:\n%s", e2eRedact(preOut))
	}
	if !strings.Contains(preOut, "hook --config") {
		t.Fatalf("Hermes 未执行 Axivow 自有命令:\n%s", e2eRedact(preOut))
	}
	e2eAssertNoSecret(t, "hermes hooks test 输出", preOut)

	// post_tool_call：非同步控制点，parsed 必须为空（无决策）。
	postPath := filepath.Join(payloadDir, "post_tool_call.json")
	e2eWriteFile(t, postPath, e2eReadFixture(t, "post_tool_call"), 0o600)
	postOut := e2eRunHermesCLI(t, hermesPath, env, "post_tool_call", postPath)
	if !strings.Contains(postOut, "parsed: <none") {
		t.Fatalf("post_tool_call 不应产生决策:\n%s", e2eRedact(postOut))
	}
	e2eAssertNoSecret(t, "post_tool_call 输出", postOut)

	// 端点侧产物：事件记录带产品/事件/原生 ID，伪密钥不落盘；状态闭环已完成。
	spool := filepath.Join(stateDir, "events.jsonl")
	records := e2eRecords(t, spool)
	obs := e2eFindRecord(t, records, "pre_tool_call")
	if obs.AgentProduct != e2eProduct || obs.NativeEventName != "pre_tool_call" {
		t.Fatalf("CLI 路径观测记录标识错误: %+v", obs)
	}
	if obs.NativeSessionID != e2eFixtureSessionID {
		t.Fatalf("session_id = %q，期望载荷文件中的 %q", obs.NativeSessionID, e2eFixtureSessionID)
	}
	if obs.NativeToolID == "" {
		t.Fatal("CLI 路径应记录非空 native_tool_id")
	}
	if obs.Surface != "cli" {
		t.Fatalf("surface = %q，期望 cli", obs.Surface)
	}
	dec := e2eFindRecord(t, records, e2ePolicyDecisionEvent)
	if dec.Fields["action"] != "denied" || dec.Fields["execution_status"] != "emitted_deny" {
		t.Fatalf("真实 CLI 路径的决定标签错误: %v", dec.Fields)
	}
	post := e2eFindRecord(t, records, "post_tool_call")
	if post.Fields["tool_name"] != "terminal" {
		t.Fatalf("post_tool_call tool_name = %v", post.Fields["tool_name"])
	}
	spoolText := string(e2eSpoolBytes(t, spool))
	if !strings.Contains(spoolText, e2eCanary) {
		t.Fatalf("载荷文件未进入 Hook 输入：spool 缺少 canary %q", e2eCanary)
	}
	e2eAssertNoSecret(t, "CLI 路径 spool", spoolText)
	e2eAssertFirstEventRecorded(t, home)

	// 首期 11 个事件仍全部由安装器注册（升级到 0.22.5 后不减少），且没有多订阅
	// 范围外事件：用写死的事件键集合做配置级断言。
	hooks := e2eHooks(t, e2eDecodeConfig(t, e2eReadFile(t, configPath)))
	e2eAssertHooksEventKeys(t, hooks)
	for _, event := range e2eManagedEventNames {
		if got := len(e2eManagedEntries(t, hooks, event)); got != 1 {
			t.Fatalf("事件 %s 自有条目数 = %d，期望 1", event, got)
		}
	}
}

// TestE2EHermesCLIHooksListConsentStatus 用真实 `hermes hooks list` 验证：安装后
// 在没有 allowlist 的临时 HOME/HERMES_HOME 下，11 个自有条目全部报告为
// 未确认（✗ not allowlisted），安装本身不写任何 allowlist。
func TestE2EHermesCLIHooksListConsentStatus(t *testing.T) {
	hermesPath := e2eHermesCLIPath(t)
	if testing.Short() {
		t.Skip("-short 模式：跳过会触发 Hermes 依赖准备的真实 CLI 验证")
	}
	if goruntime.GOOS == "windows" {
		t.Skip("Hermes CLI 验证当前只在类 Unix 平台执行")
	}

	repoRoot := e2eRepoRoot(t)
	agentBin := filepath.Join(t.TempDir(), "axivow-agent")
	e2eBuildAgent(t, repoRoot, agentBin)

	home := filepath.Join(t.TempDir(), "home")
	hermesHome := filepath.Join(home, "hermeshome")
	e2eSetHome(t, home)
	t.Setenv("HERMES_HOME", hermesHome)
	if err := os.MkdirAll(hermesHome, 0o700); err != nil {
		t.Fatalf("创建临时 HERMES_HOME 失败: %v", err)
	}

	axivowConfig := filepath.Join(t.TempDir(), "agent.yaml")
	e2eWriteFile(t, axivowConfig, []byte("integrations:\n  hermes:\n    enabled: true\n"), 0o600)
	configPath := filepath.Join(hermesHome, "config.yaml")
	if err := hermes.InstallHooks(configPath, agentBin, axivowConfig, hermes.HookOptions{TimeoutSeconds: 10}); err != nil {
		t.Fatalf("安装 Hook 失败: %v", err)
	}

	env := e2eChildEnv(home, hermesHome)
	out := e2eRunHermesCommand(t, hermesPath, env, "hooks", "list")

	if got := strings.Count(out, "✗ not allowlisted"); got != len(e2eManagedEventNames) {
		t.Fatalf("hermes hooks list 报告 %d 个未确认条目，期望 %d:\n%s",
			got, len(e2eManagedEventNames), e2eRedact(out))
	}
	if strings.Contains(out, "✓ allowed") {
		t.Fatalf("未写 allowlist 时不应出现已确认条目:\n%s", e2eRedact(out))
	}
	for _, event := range e2eManagedEventNames {
		if !strings.Contains(out, "["+event+"]") {
			t.Fatalf("hermes hooks list 缺少事件 %s:\n%s", event, e2eRedact(out))
		}
	}
	if _, err := os.Stat(hermes.AllowlistPath(home)); !os.IsNotExist(err) {
		t.Fatalf("安装不得创建 Hermes allowlist: %v", err)
	}
	// 与 CLI 输出一致：能力上报的 consent 为未确认。
	caps := e2eCapabilities(t, home, true)
	e2eWantCapability(t, caps, "hook:consent", adapter.CapabilityUnsupported, "untrusted")
}

// TestE2EHermesCLIFailClosedBlock 做故障注入验证 fail_closed 接线：安装时写入
// fail_closed: true，再用超过 Axivow 1 MiB 输入上限的载荷让 Axivow 命令确定性
// 失败（exit 2），断言 Hermes 在 `hooks test pre_tool_call` 中报告 blocked 且
// message 来自 Axivow；去掉 fail_closed 后同样的失败改为 fail-open。
func TestE2EHermesCLIFailClosedBlock(t *testing.T) {
	hermesPath := e2eHermesCLIPath(t)
	if testing.Short() {
		t.Skip("-short 模式：跳过会触发 Hermes 依赖准备的真实 CLI 验证")
	}
	if goruntime.GOOS == "windows" {
		t.Skip("Hermes CLI 验证当前只在类 Unix 平台执行")
	}

	repoRoot := e2eRepoRoot(t)
	agentBin := filepath.Join(t.TempDir(), "axivow-agent")
	e2eBuildAgent(t, repoRoot, agentBin)

	home := filepath.Join(t.TempDir(), "home")
	hermesHome := filepath.Join(home, "hermeshome")
	stateDir := filepath.Join(t.TempDir(), "state")
	e2eSetHome(t, home)
	t.Setenv("HERMES_HOME", hermesHome)
	for _, dir := range []string{hermesHome, stateDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("创建临时目录 %s 失败: %v", dir, err)
		}
	}

	axivowConfig := filepath.Join(t.TempDir(), "agent.yaml")
	e2eWriteFile(t, axivowConfig, []byte(`backend:
  offline: true
state:
  identity_dir: "`+filepath.Join(stateDir, "identity")+`"
  policy_cache_file: "`+filepath.Join(stateDir, "policy-cache.json")+`"
  event_spool_file: "`+filepath.Join(stateDir, "events.jsonl")+`"
integrations:
  hermes:
    enabled: true
    hook_timeout_seconds: 10
    fail_closed: true
`), 0o600)

	configPath := filepath.Join(hermesHome, "config.yaml")
	if err := hermes.InstallHooks(configPath, agentBin, axivowConfig, hermes.HookOptions{
		TimeoutSeconds: 10,
		FailClosed:     true,
	}); err != nil {
		t.Fatalf("安装 Hook 失败: %v", err)
	}

	// 1 MiB 以上的 extra 字段让 Axivow 走“输入超限”内部错误路径；fail_closed
	// 开启时该错误映射为 exit 2。
	const oversizeBytes = 1<<20 + 1024
	bigPayload := filepath.Join(t.TempDir(), "oversize.json")
	e2eWriteFile(t, bigPayload, []byte(`{"big_blob":"`+strings.Repeat("x", oversizeBytes)+`"}`), 0o600)

	env := e2eChildEnv(home, hermesHome)
	out := e2eRunHermesCLI(t, hermesPath, env, "pre_tool_call", bigPayload)
	if !strings.Contains(out, "exit=2") {
		t.Fatalf("fail_closed 下 Axivow 内部错误应以 exit 2 结束:\n%s", e2eRedact(out))
	}
	if !strings.Contains(out, `"action": "block"`) {
		t.Fatalf("Hermes 未按 fail-closed 阻断 pre_tool_call:\n%s", e2eRedact(out))
	}
	if !strings.Contains(out, "1 MiB") {
		t.Fatalf("block message 应来自 Axivow 的失败原因:\n%s", e2eRedact(out))
	}

	// 核心在把输入交给 adapter 之前就记录了覆盖缺口：只写事件名与固定覆盖声明，
	// 不落盘超限载荷。
	spool := filepath.Join(stateDir, "events.jsonl")
	records := e2eRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("应只写一条覆盖缺口，实际 %d: %+v", len(records), records)
	}
	gap := records[0]
	if gap.NativeEventName != "pre_tool_call" {
		t.Fatalf("覆盖缺口事件名 = %q，期望 pre_tool_call", gap.NativeEventName)
	}
	if len(gap.Coverage) != 1 || gap.Coverage[0].Path != "native_payload" ||
		gap.Coverage[0].State != runtime.CoverageNotCollected || !strings.Contains(gap.Coverage[0].Reason, "1 MiB") {
		t.Fatalf("覆盖缺口未声明 native_payload 未收集: %+v", gap.Coverage)
	}
	if len(gap.Fields) != 0 || len(gap.Raw) != 0 {
		t.Fatalf("覆盖缺口不得记录任何载荷: fields=%v raw=%s", gap.Fields, gap.Raw)
	}
	e2eAssertNoSecret(t, "fail-closed spool", string(e2eSpoolBytes(t, spool)))

	// 对照组：Axivow 配置与条目都不开启 fail_closed 时，同样的失败必须 fail-open。
	openConfig := filepath.Join(t.TempDir(), "agent-open.yaml")
	e2eWriteFile(t, openConfig, []byte(`backend:
  offline: true
state:
  identity_dir: "`+filepath.Join(stateDir, "identity")+`"
  policy_cache_file: "`+filepath.Join(stateDir, "policy-cache.json")+`"
  event_spool_file: "`+filepath.Join(stateDir, "events.jsonl")+`"
integrations:
  hermes:
    enabled: true
    hook_timeout_seconds: 10
    fail_closed: false
`), 0o600)
	if err := hermes.InstallHooks(configPath, agentBin, openConfig, hermes.HookOptions{TimeoutSeconds: 10}); err != nil {
		t.Fatalf("重新安装（fail_closed=false）失败: %v", err)
	}
	openOut := e2eRunHermesCLI(t, hermesPath, env, "pre_tool_call", bigPayload)
	if strings.Contains(openOut, `"action": "block"`) {
		t.Fatalf("fail_closed=false 时不应阻断:\n%s", e2eRedact(openOut))
	}
	if !strings.Contains(openOut, "exit=1") {
		t.Fatalf("fail_closed=false 时 Axivow 内部错误应 exit 1:\n%s", e2eRedact(openOut))
	}
	if !strings.Contains(openOut, "parsed: <none") {
		t.Fatalf("fail_closed=false 时应无决策输出:\n%s", e2eRedact(openOut))
	}
}

// 测试辅助函数

// e2eSetHome 把进程 HOME 隔离到临时目录：HandleHook 会按当前用户 home 刷新集成
// 状态，测试绝不能写入真实 ~/.axivow；同时清空 HERMES_HOME，避免外部残留影响
// HermesHome 的路径解析。
func e2eSetHome(t *testing.T, dirs ...string) string {
	t.Helper()
	home := t.TempDir()
	if len(dirs) > 0 && dirs[0] != "" {
		home = dirs[0]
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatalf("创建临时 home 失败: %v", err)
	}
	t.Setenv("HOME", home)
	t.Setenv("HERMES_HOME", "")
	// Hermes 的 CLI 表面判定把 TERM_PROGRAM=vscode 视为未验证的 IDE 表面；
	// 清空它让验收固定断言 cli 表面，不受测试宿主终端影响。
	t.Setenv("TERM_PROGRAM", "")
	if goruntime.GOOS == "windows" {
		t.Setenv("USERPROFILE", home)
	}
	return home
}

// e2eStubHermesHome 返回带桩 hermes 二进制的临时 home，并清空 PATH，使版本探测
// 只看到桩文件（version 为空时输出不含版本号的文本）。
func e2eStubHermesHome(t *testing.T, version string) string {
	t.Helper()
	home := e2eSetHome(t)
	t.Setenv("PATH", "")
	output := "Hermes Agent v" + version + " (2026.9.24)"
	if version == "" {
		output = "no version here"
	}
	script := "#!/bin/sh\necho '" + output + "'\n"
	e2eWriteFile(t, filepath.Join(home, ".local", "bin", "hermes"), []byte(script), 0o755)
	return home
}

// e2eRunHook 调用导出 HandleHook，返回 stdout 文本。
func e2eRunHook(t *testing.T, policy runtime.Policy, input []byte, spool string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := hermes.HandleHook(bytes.NewReader(input), &out, policy, spool, e2eInstanceID)
	return out.String(), err
}

// e2eBlockPolicy 构造 Block 模式的单规则策略。
func e2eBlockPolicy(rule runtime.Rule) runtime.Policy {
	return runtime.Policy{Version: "e2e-v1", Mode: runtime.ModeBlock, Rules: []runtime.Rule{rule}}
}

// e2eCapabilities 按导出 API 收集能力并建立名称索引。
func e2eCapabilities(t *testing.T, home string, enabled bool) map[string]adapter.Capability {
	t.Helper()
	caps := hermes.CapabilitiesWithOptions(home, hermes.CapabilityOptions{HooksEnabled: enabled})
	byName := make(map[string]adapter.Capability, len(caps))
	for _, capability := range caps {
		byName[capability.Name] = capability
	}
	if len(byName) != len(caps) {
		t.Fatalf("能力名称重复: %d 条能力只有 %d 个名称", len(caps), len(byName))
	}
	return byName
}

func e2eWantCapability(t *testing.T, caps map[string]adapter.Capability, name string, want adapter.CapabilityState, reasonContains string) {
	t.Helper()
	capability, ok := caps[name]
	if !ok {
		t.Fatalf("缺少能力 %q", name)
	}
	if capability.State != want {
		t.Fatalf("能力 %s 状态 = %q，期望 %q（reason=%q）", name, capability.State, want, capability.Reason)
	}
	if reasonContains != "" && !strings.Contains(capability.Reason, reasonContains) {
		t.Fatalf("能力 %s 原因 = %q，期望包含 %q", name, capability.Reason, reasonContains)
	}
	if strings.TrimSpace(capability.Reason) == "" {
		t.Fatalf("能力 %s 缺少原因", name)
	}
}

func e2eWantActions(t *testing.T, caps map[string]adapter.Capability, name string, want []string) {
	t.Helper()
	capability, ok := caps[name]
	if !ok {
		t.Fatalf("缺少能力 %q", name)
	}
	if len(capability.Actions) != len(want) {
		t.Fatalf("能力 %s actions = %v，期望 %v", name, capability.Actions, want)
	}
	for i := range want {
		if capability.Actions[i] != want[i] {
			t.Fatalf("能力 %s actions = %v，期望 %v", name, capability.Actions, want)
		}
	}
}

func e2eAssertAllReasons(t *testing.T, caps map[string]adapter.Capability) {
	t.Helper()
	for name, capability := range caps {
		if strings.TrimSpace(capability.Reason) == "" {
			t.Fatalf("能力 %s(%s) 缺少原因", name, capability.State)
		}
	}
}

// e2eApproveAllManagedEvents 只写临时 home 的 allowlist，模拟用户在 Hermes 中
// 逐项确认；安装器本身绝不写该文件。
func e2eApproveAllManagedEvents(t *testing.T, home string) {
	t.Helper()
	type approval struct {
		Event   string `json:"event"`
		Command string `json:"command"`
	}
	approvals := make([]approval, 0, len(e2eManagedEventNames))
	for _, event := range e2eManagedEventNames {
		approvals = append(approvals, approval{
			Event:   event,
			Command: hermes.ManagedCommand(event, e2eExePath, e2eAxivowConfigPath),
		})
	}
	data, err := json.Marshal(map[string]any{"approvals": approvals})
	if err != nil {
		t.Fatalf("编码临时 allowlist 失败: %v", err)
	}
	e2eWriteFile(t, hermes.AllowlistPath(home), data, 0o600)
}

// e2eAssertFirstEventRecorded 断言成功写入 spool 后集成状态记录了首个事件时间
// （能力 pending_restart → supported 的事实来源）。
func e2eAssertFirstEventRecorded(t *testing.T, home string) {
	t.Helper()
	state, err := hermes.ReadIntegrationState(hermes.DefaultStatePath(home))
	if err != nil {
		t.Fatalf("读取集成状态失败: %v", err)
	}
	if state.LastHookEventAt == nil {
		t.Fatalf("首个事件写入后应记录 last_hook_event_at: %+v", state)
	}
}

// e2eAssertObservationIdentity 断言事件的共享标识：产品、原生事件名、会话与
// 工具调用 ID。
func e2eAssertObservationIdentity(t *testing.T, rec runtime.EventRecord, event string) {
	t.Helper()
	if rec.AgentProduct != e2eProduct {
		t.Fatalf("agent_product = %q，期望 %q", rec.AgentProduct, e2eProduct)
	}
	if rec.NativeEventName != event {
		t.Fatalf("native_event_name = %q，期望 %q", rec.NativeEventName, event)
	}
	if rec.NativeSessionID != e2eFixtureSessionID {
		t.Fatalf("session_id = %q，期望 %q", rec.NativeSessionID, e2eFixtureSessionID)
	}
	if rec.NativeToolID != e2eFixtureToolCallID {
		t.Fatalf("native_tool_id = %q，期望 %q", rec.NativeToolID, e2eFixtureToolCallID)
	}
	if rec.AdapterVersion == "" {
		t.Fatal("记录缺少 adapter_version")
	}
	if rec.Surface != "cli" {
		t.Fatalf("surface = %q，期望 cli", rec.Surface)
	}
}

func e2eAssertNoSecret(t *testing.T, label string, values ...string) {
	t.Helper()
	for _, value := range values {
		if strings.Contains(value, e2eSecret) {
			// 失败信息也不回显伪密钥原文，避免测试日志成为泄漏样本。
			t.Fatalf("%s 泄漏伪密钥（原文已省略）", label)
		}
	}
}

// e2eRedact 把伪密钥替换为占位符，供失败信息打印配置内容时使用。
func e2eRedact(text string) string {
	return strings.ReplaceAll(text, e2eSecret, "[FAKE_SECRET]")
}

// e2eRecords 读取整个 spool 文件。
func e2eRecords(t *testing.T, spool string) []runtime.EventRecord {
	t.Helper()
	records, _, err := runtime.ReadEventRecords(spool, 0)
	if err != nil {
		t.Fatalf("读取 spool 失败: %v", err)
	}
	return records
}

func e2eFindRecord(t *testing.T, records []runtime.EventRecord, name string) runtime.EventRecord {
	t.Helper()
	for _, rec := range records {
		if rec.NativeEventName == name {
			return rec
		}
	}
	t.Fatalf("spool 中缺少事件 %q: %+v", name, records)
	return runtime.EventRecord{}
}

func e2eSpoolBytes(t *testing.T, spool string) []byte {
	t.Helper()
	data, err := os.ReadFile(spool)
	if err != nil {
		t.Fatalf("读取 spool 文件失败: %v", err)
	}
	return data
}

func e2eRecordJSON(t *testing.T, rec runtime.EventRecord) string {
	t.Helper()
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatalf("编码记录失败: %v", err)
	}
	return string(data)
}

func e2eDecodeDecision(t *testing.T, out string) map[string]any {
	t.Helper()
	if strings.TrimSpace(out) == "" {
		t.Fatal("stdout 没有决策输出")
	}
	var decision map[string]any
	if err := json.Unmarshal([]byte(out), &decision); err != nil {
		t.Fatalf("stdout 不是 JSON 决策: %v\n%s", err, out)
	}
	return decision
}

func e2eReadFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "hooks", name+".json"))
	if err != nil {
		t.Fatalf("读取夹具 %s 失败: %v", name, err)
	}
	return data
}

func e2eFixturePayload(t *testing.T, name string) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(e2eReadFixture(t, name), &payload); err != nil {
		t.Fatalf("解码夹具 %s 失败: %v", name, err)
	}
	return payload
}

func e2eMarshal(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("编码 JSON 失败: %v", err)
	}
	return data
}

// e2eDecodeConfig 把 config.yaml 解码为通用结构，用于比较语义而非格式。
func e2eDecodeConfig(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatalf("解析 config.yaml 失败: %v\n%s", err, e2eRedact(string(data)))
	}
	return doc
}

func e2eHooks(t *testing.T, doc map[string]any) map[string]any {
	t.Helper()
	hooks, ok := doc["hooks"].(map[string]any)
	if !ok {
		t.Fatalf("配置缺少 hooks mapping: %#v", doc["hooks"])
	}
	return hooks
}

func e2eEntries(t *testing.T, hooks map[string]any, event string) []any {
	t.Helper()
	entries, ok := hooks[event].([]any)
	if !ok {
		t.Fatalf("hooks.%s 不是 sequence: %#v", event, hooks[event])
	}
	return entries
}

// e2eManagedEntries 返回某个事件下命令含 Axivow 归属标记的条目。
func e2eManagedEntries(t *testing.T, hooks map[string]any, event string) []map[string]any {
	t.Helper()
	raw, ok := hooks[event]
	if !ok {
		return nil
	}
	entries, ok := raw.([]any)
	if !ok {
		t.Fatalf("hooks.%s 不是 sequence: %#v", event, raw)
	}
	var managed []map[string]any
	for _, item := range entries {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		command, _ := entry["command"].(string)
		if strings.Contains(command, hermes.ManagedHookMarker) {
			managed = append(managed, entry)
		}
	}
	return managed
}

// e2eAssertHooksEventKeys 断言安装后的 hooks 事件键集合恰好等于写死的 11 个事件
// 加显式保留的用户键。实现少注册或多订阅事件都会失败，不依赖 ManagedEvents()
// 自证。userKeys 是本用例配置里已有的非事件键（如 outbound、自定义事件名）。
func e2eAssertHooksEventKeys(t *testing.T, hooks map[string]any, userKeys ...string) {
	t.Helper()
	want := append(append([]string{}, e2eManagedEventNames...), userKeys...)
	got := make([]string, 0, len(hooks))
	for key := range hooks {
		got = append(got, key)
	}
	e2eAssertSameStringSet(t, "hooks 事件键", got, want)
}

// e2eAssertObserveNames 断言 hook:observe:* 能力的事件集合恰好等于写死的 11 个
// 事件，少注册或多订阅都会失败。
func e2eAssertObserveNames(t *testing.T, caps map[string]adapter.Capability) {
	t.Helper()
	got := make([]string, 0, len(e2eManagedEventNames))
	for name := range caps {
		if event, ok := strings.CutPrefix(name, "hook:observe:"); ok {
			got = append(got, event)
		}
	}
	e2eAssertSameStringSet(t, "observe 能力事件", got, e2eManagedEventNames)
}

// e2eAssertSameStringSet 比较两个字符串集合（顺序无关、重复有意义）。
func e2eAssertSameStringSet(t *testing.T, label string, got, want []string) {
	t.Helper()
	gotSorted := append([]string(nil), got...)
	wantSorted := append([]string(nil), want...)
	sort.Strings(gotSorted)
	sort.Strings(wantSorted)
	if strings.Join(gotSorted, ",") != strings.Join(wantSorted, ",") {
		t.Fatalf("%s 集合不符：得到 %v，期望 %v", label, gotSorted, wantSorted)
	}
}

// e2eAssertNonHooksEqual 断言 hooks 之外的顶层键集合与值语义未变。键顺序在
// 语义比较中不参与判断（安装器自身另有 yaml.Node 级别的顺序校验）。
func e2eAssertNonHooksEqual(t *testing.T, original, updated map[string]any) {
	t.Helper()
	for key, value := range original {
		if key == "hooks" {
			continue
		}
		updatedValue, ok := updated[key]
		if !ok {
			t.Fatalf("安装后丢失顶层键 %q", key)
		}
		if !e2eDeepEqual(updatedValue, value) {
			t.Fatalf("顶层键 %q 的值变化", key)
		}
	}
	for key := range updated {
		if key == "hooks" {
			continue
		}
		if _, ok := original[key]; !ok {
			t.Fatalf("安装后新增顶层键 %q", key)
		}
	}
}

// e2eDeepEqual 用规范 JSON 比较，避免 map 顺序影响结果。
func e2eDeepEqual(a, b any) bool {
	left, errLeft := json.Marshal(a)
	right, errRight := json.Marshal(b)
	if errLeft != nil || errRight != nil {
		return false
	}
	return bytes.Equal(left, right)
}

func e2eWriteFile(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("创建目录失败 %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatalf("写入 %s 失败: %v", path, err)
	}
	// os.WriteFile 只在创建时应用 mode；显式 Chmod 保证断言与权限收紧生效。
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("设置 %s 权限失败: %v", path, err)
	}
}

func e2eReadFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", path, err)
	}
	return data
}

func e2eFileMode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s 失败: %v", path, err)
	}
	return info.Mode().Perm()
}

// e2eRepoRoot 从测试工作目录向上查找 go.mod，定位仓库根。
func e2eRepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("获取工作目录失败: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("从 %s 向上未找到 go.mod", dir)
		}
		dir = parent
	}
}

// e2eBuildAgent 构建真实 axivow-agent 二进制供 Hermes 调用。
func e2eBuildAgent(t *testing.T, repoRoot, out string) {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("PATH 中没有 go，无法构建 axivow-agent 二进制")
	}
	ctx, cancel := context.WithTimeout(context.Background(), e2eBuildTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, goBin, "build", "-o", out, "./agent/cmd/axivow-agent")
	cmd.Dir = repoRoot
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("构建 axivow-agent 失败: %v\n%s", err, data)
	}
}

// e2eHermesCLIPath 定位真实 hermes CLI；找不到时跳过。
// 必须在 e2eSetHome 隔离 HOME 之前调用：vm.sh 的远端 PATH 不含 ~/.local/bin，
// 因此用当前用户主目录下的常规安装位置作为回退。
func e2eHermesCLIPath(t *testing.T) string {
	t.Helper()
	if path, err := exec.LookPath("hermes"); err == nil {
		return path
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidate := filepath.Join(home, ".local", "bin", "hermes")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	t.Skip("PATH 中没有 hermes CLI，跳过真实 Hermes 验证")
	return ""
}

// e2eRunHermesCommand 运行任意 hermes 子命令，返回合并输出。
func e2eRunHermesCommand(t *testing.T, hermesPath string, env []string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), e2eHermesCLITimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, hermesPath, args...)
	cmd.Env = env
	cmd.Dir = t.TempDir()
	data, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("hermes %s 失败: %v\n%s", strings.Join(args, " "), err, e2eRedact(string(data)))
	}
	return string(data)
}

// e2eRunHermesCLI 运行 `hermes hooks test <event> --for-tool terminal --payload-file`。
func e2eRunHermesCLI(t *testing.T, hermesPath string, env []string, event, payload string) string {
	t.Helper()
	return e2eRunHermesCommand(t, hermesPath, env,
		"hooks", "test", event, "--for-tool", "terminal", "--payload-file", payload)
}

// e2eChildEnv 在继承环境的基础上覆盖 HOME/HERMES_HOME，保证子进程不读写真实
// 用户目录；Axivow 的批量配置仍只来自显式 --config。
func e2eChildEnv(home, hermesHome string) []string {
	env := make([]string, 0, len(os.Environ())+4)
	for _, kv := range os.Environ() {
		key := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			key = kv[:i]
		}
		switch key {
		case "HOME", "USERPROFILE", "HERMES_HOME":
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "HOME="+home, "HERMES_HOME="+hermesHome)
	if goruntime.GOOS == "windows" {
		env = append(env, "USERPROFILE="+home)
	}
	return env
}
