// Codex hooks 能力上报：按版本、托管策略、信任与完整性逐事件报告可用状态。
//
// 能力状态只使用 supported/unsupported/unknown；pending_review、untrusted、
// modified、missing、foreign 等细粒度结论写进 Reason，不新增 wire 枚举。
// 信任状态由 trust_state.go 读取 $CODEX_HOME/config.toml 的 [hooks.state]
// （按 hooks.json 中自有 handler 的真实组/处理器索引），绝不写 trusted_hash，
// 也不自动执行 /hooks 信任。

package codex

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

const (
	capabilitySurfaceCLI   = "cli"
	capabilitySurfaceExec  = "exec"
	capabilitySurfaceCloud = "cloud"

	// minExecHooksVersion 是 `codex exec` hook trust/exec 修复的版本；低于它
	// 不能宣称 hooks 在 exec 表面生效。
	minExecHooksVersion = "0.141.0"

	minModelRequestHooksVersion = "0.164.0"

	// 阻断能力证据分级：
	// Codex 0.166.0（2026-11-06，macOS VM）与 0.174.0（2026-12-08，Linux VM）
	// 均完成真实客户端 allow/deny 对照，deny 后 sentinel 不存在。该证据只覆盖
	// PreToolUse/Bash；其他同步控制点只有版本/策略门禁，没有逐事件真实客户端
	// 阻断证据，保持 pending_review。
	codexPreToolUseDenyEvidence = "real-client matrix 2026-11-06/2026-12-08：Codex CLI 0.166.0 VM 与 0.174.0 VM Bash deny 后 sentinel 不存在（deny_verified）"
	codexSyncPendingReason      = "同步控制点已按 Codex hooks 契约接入，但真实客户端矩阵仅验证 PreToolUse/Bash deny；该事件阻断尚未验证（pending_review）"
)

// syncEventNames 是 Axivow 已验证的同步控制点，可 observe + block。
var syncEventNames = []string{eventPreToolUse, eventPermissionRequest, eventUserPromptSubmit}

// observeEventNames 是其余 9 个官方事件，只观察不阻断。
var observeEventNames = []string{
	"SessionStart",
	"SessionEnd",
	"SubagentStart",
	"SubagentStop",
	"PostToolUse",
	"PreCompact",
	"PostCompact",
	"Stop",
	"Interrupt",
}

var modelRequestEventNames = []string{"PreModelRequest", "PostModelRequest"}

// eventStateKeys 是 Codex config.toml [hooks.state] 使用的 snake_case event_key。
// 14 个官方事件与安装目录一一对应。
var eventStateKeys = map[string]string{
	"SessionStart":      "session_start",
	"SessionEnd":        "session_end",
	"SubagentStart":     "subagent_start",
	"SubagentStop":      "subagent_stop",
	"PreToolUse":        "pre_tool_use",
	"PermissionRequest": "permission_request",
	"PostToolUse":       "post_tool_use",
	"PreCompact":        "pre_compact",
	"PostCompact":       "post_compact",
	"UserPromptSubmit":  "user_prompt_submit",
	"Stop":              "stop",
	"Interrupt":         "interrupt",
	"PreModelRequest":   "pre_model_request",
	"PostModelRequest":  "post_model_request",
}

func eventStateKey(event string) string { return eventStateKeys[event] }

// hookPolicyState 是 Codex hooks 是否可用的托管策略结论。
type hookPolicyState struct {
	Known    bool
	Disabled bool
	Reason   string
}

// capabilityResult 是某一维度（完整性/信任）的结论。
type capabilityResult struct {
	State  adapter.CapabilityState
	Reason string
}

// Capabilities 报告 Codex adapter 对某个用户 home 的真实能力（默认 user
// scope）。缺少 hooks.json、未安装或缺少运行状态文件时仍返回完整能力表，用
// unknown/unsupported + reason 表达，不 panic、不返回空表。
func Capabilities(home string) []adapter.Capability {
	return CapabilitiesWithScope(home, ScopeUser)
}

// CapabilitiesWithScope 按 integrations.codex.scope 报告能力。系统托管
// hooks 的 source=system/isManaged=true/trustStatus=managed 由 Codex 判定，
// 不需要用户信任；因此系统文件含 Axivow 标记时 hook:trust 直接 supported。
func CapabilitiesWithScope(home, scope string) []adapter.Capability {
	version, versionReason := DetectVersion(home)
	return capabilitiesForScope(home, version, versionReason, probeHookPolicy(home), normalizeScope(scope), probeSystemHooks())
}

func normalizeScope(scope string) string {
	if strings.TrimSpace(scope) == ScopeSystem {
		return ScopeSystem
	}
	return ScopeUser
}

// systemHookStatus 是只读的系统托管 hooks 探测结果。helper 以普通用户运行，
// 可读取 0644 的 /etc/codex/hooks.json。
type systemHookStatus struct {
	Path    string
	Managed bool
	Err     error
}

// probeSystemHooks 探测当前 OS 的系统 hooks 文件。Windows 返回
// ErrProductUnsupported，能力上报据此说明不支持而不是宣称可用。
func probeSystemHooks() systemHookStatus {
	path, err := SystemHooksPath()
	if err != nil {
		return systemHookStatus{Err: err}
	}
	managed, err := SystemHooksManaged(path)
	return systemHookStatus{Path: path, Managed: managed, Err: err}
}

// probeHookPolicy 读取用户 config.toml 与托管 requirements 判定 hooks 是否被
// 禁用。无法确认时 Known=false，不能把未知当作允许。
func probeHookPolicy(home string) hookPolicyState {
	err := HooksAllowed(home)
	if err == nil {
		return hookPolicyState{Known: true}
	}
	var disabled *HooksDisabledError
	if errors.As(err, &disabled) {
		return hookPolicyState{Known: true, Disabled: true, Reason: "hooks 被禁用：" + disabled.Reason}
	}
	return hookPolicyState{Reason: "无法确认 Codex hooks 是否被托管策略禁用：" + err.Error()}
}

// capabilitiesFor 是能力表的可注入实现；version 与 policy 由调用方给出，
// 测试不需要真实 Codex CLI 或宿主机 /etc/codex 策略文件。默认按 user scope
// 且不读取系统 hooks；系统托管场景使用 capabilitiesForScope。
func capabilitiesFor(home, version, versionReason string, policy hookPolicyState) []adapter.Capability {
	return capabilitiesForScope(home, version, versionReason, policy, ScopeUser, systemHookStatus{})
}

func capabilitiesForScope(home, version, versionReason string, policy hookPolicyState, scope string, system systemHookStatus) []adapter.Capability {
	runtimeState, stateErr := ReadRuntimeState(home)
	integrity := evaluateIntegrity(home, runtimeState, stateErr)
	trust := evaluateTrust(home, integrity)

	// 系统托管 hooks 由 Codex 标记为 managed，不需要用户信任。System scope
	// 下系统文件缺失时保持 pending_review，并提示重新运行安装器；不得回退成
	// “用户级已安装”或宣称受保护。
	switch {
	case system.Managed:
		integrity = capabilityResult{
			State:  adapter.CapabilitySupported,
			Reason: "系统托管 hooks：" + system.Path + " 含 Axivow 标记条目",
		}
		trust = capabilityResult{
			State:  adapter.CapabilitySupported,
			Reason: "系统托管 hooks（managed），无需用户信任",
		}
	case scope == ScopeSystem && system.Err != nil:
		integrity = capabilityResult{State: adapter.CapabilityUnknown, Reason: "系统托管 hooks 不可读，无法确认完整性：" + system.Err.Error()}
		trust = capabilityResult{State: adapter.CapabilityUnknown, Reason: "system scope 下无法确认系统托管 hooks：" + system.Err.Error()}
	case scope == ScopeSystem:
		path := system.Path
		if path == "" {
			path = systemHooksFile
		}
		integrity = capabilityResult{
			State:  adapter.CapabilityUnsupported,
			Reason: "pending_review：system scope 下 " + path + " 未安装 Axivow 系统 hooks",
		}
		trust = capabilityResult{
			State:  adapter.CapabilityUnsupported,
			Reason: "pending_review：integrations.codex.scope=system 但系统托管 hooks 未安装；请以 root 重新运行 Axivow 安装器或 `axivow-agent system-install --config /etc/axivow/agent.yaml`",
		}
	}

	caps := make([]adapter.Capability, 0, 24)
	versionState := adapter.CapabilityUnknown
	if version != "" {
		versionState = adapter.CapabilitySupported
	}
	caps = append(caps, adapter.Capability{
		Name:           "codex.version",
		State:          versionState,
		Reason:         versionReason,
		ProductVersion: version,
		Surface:        capabilitySurfaceCLI,
	})
	caps = append(caps, adapter.Capability{
		Name:    "discovery:assets",
		State:   adapter.CapabilitySupported,
		Surface: capabilitySurfaceCLI,
		Reason:  "只读发现 install、config.toml（MCP/模型端点/plugins/hooks）、Skills、AGENTS.md 与 legacy prompts",
		Actions: []string{"observe"},
	})

	caps = append(caps, hookRuntimeCapability(home, version, versionReason, policy, integrity, trust, runtimeState, stateErr))
	caps = append(caps, hookInstallCapability(version, versionReason, policy))
	caps = append(caps, adapter.Capability{
		Name: "hook:trust", State: trust.State, Reason: trust.Reason,
		ProductVersion: version, Surface: capabilitySurfaceCLI,
	})
	caps = append(caps, adapter.Capability{
		Name: "hook:integrity", State: integrity.State, Reason: integrity.Reason,
		ProductVersion: version, Surface: capabilitySurfaceCLI,
	})

	for _, event := range syncEventNames {
		caps = append(caps, gatedSyncEventCapability(event, version, versionReason, policy))
	}
	for _, event := range observeEventNames {
		caps = append(caps, gatedEventCapability("hook:observe:"+event, version, versionReason, policy, []string{"observe"}))
	}
	for _, event := range modelRequestEventNames {
		capability := gatedEventCapability("hook:observe:"+event, version, versionReason, policy, []string{"observe"})
		if version != "" && compareSemver(version, minModelRequestHooksVersion) < 0 {
			capability.State = adapter.CapabilityUnsupported
			capability.Reason = fmt.Sprintf("Codex %s 的模型请求 Hook 需要 %s 或更新版本", version, minModelRequestHooksVersion)
			capability.Actions = nil
		}
		caps = append(caps, capability)
	}
	caps = append(caps, hookSurfaceCLICapability(version, versionReason))
	caps = append(caps, hookSurfaceExecCapability(version, versionReason))
	caps = append(caps, adapter.Capability{
		Name:    "hook:surface:cloud",
		State:   adapter.CapabilityUnsupported,
		Surface: capabilitySurfaceCloud,
		Reason:  "Codex Cloud/Work 编排禁用 command hook，Axivow 不接入该表面",
	})
	return caps
}

// hookSurfaceCLICapability 只按版本判断 CLI 表面：hooks 在 0.124.0 稳定，
// 无法探测版本时保持 unknown，不能把未知当作可用。
func hookSurfaceCLICapability(version, versionReason string) adapter.Capability {
	capability := adapter.Capability{
		Name: "hook:surface:cli", ProductVersion: version, Surface: capabilitySurfaceCLI,
	}
	switch {
	case version == "":
		capability.State = adapter.CapabilityUnknown
		capability.Reason = "无法探测 Codex 版本，无法确认 CLI hook 表面"
		if versionReason != "" {
			capability.Reason += "：" + versionReason
		}
	case !SupportsHooks(version):
		capability.State = adapter.CapabilityUnsupported
		capability.Reason = fmt.Sprintf("Codex 版本 %s 低于 hooks 稳定门槛 %s", version, minHooksVersion)
	default:
		capability.State = adapter.CapabilitySupported
	}
	return capability
}

// hookSurfaceExecCapability 在 0.124.0–0.140.x 保持 unknown：hooks 本身稳定，
// 但 `codex exec` 的 hook trust/exec 路径到 0.141.0 才修复，不能宣称可阻断。
func hookSurfaceExecCapability(version, versionReason string) adapter.Capability {
	capability := adapter.Capability{
		Name: "hook:surface:exec", ProductVersion: version, Surface: capabilitySurfaceExec,
	}
	switch {
	case version == "":
		capability.State = adapter.CapabilityUnknown
		capability.Reason = "无法探测 Codex 版本，无法确认 `codex exec` hook 表面"
		if versionReason != "" {
			capability.Reason += "：" + versionReason
		}
	case !SupportsHooks(version):
		capability.State = adapter.CapabilityUnsupported
		capability.Reason = fmt.Sprintf("Codex 版本 %s 低于 hooks 稳定门槛 %s", version, minHooksVersion)
	case compareSemver(version, minExecHooksVersion) < 0:
		capability.State = adapter.CapabilityUnknown
		capability.Reason = fmt.Sprintf("Codex %s：`codex exec` 的 hook trust/exec 修复在 %s，当前版本无法确认 hook 在 exec 表面生效", version, minExecHooksVersion)
	default:
		capability.State = adapter.CapabilitySupported
	}
	return capability
}

// gate 组合版本与托管策略门槛。无法探测版本或无法确认策略时为 unknown；
// 版本不足或被禁用时为 unsupported。
func gate(version, versionReason string, policy hookPolicyState) (adapter.CapabilityState, string) {
	switch {
	case version == "":
		reason := "无法探测 Codex 版本，无法确认 hooks 能力"
		if versionReason != "" {
			reason += "：" + versionReason
		}
		return adapter.CapabilityUnknown, reason
	case !SupportsHooks(version):
		return adapter.CapabilityUnsupported, fmt.Sprintf("Codex 版本 %s 低于 hooks 稳定门槛 %s", version, minHooksVersion)
	case !policy.Known:
		return adapter.CapabilityUnknown, policy.Reason
	case policy.Disabled:
		return adapter.CapabilityUnsupported, policy.Reason
	default:
		return adapter.CapabilitySupported, ""
	}
}

// gatedEventCapability 返回按版本/策略门控的事件能力；未 supported 时清空
// actions，避免宣称尚未验证的能力。
func gatedEventCapability(name, version, versionReason string, policy hookPolicyState, actions []string) adapter.Capability {
	state, reason := gate(version, versionReason, policy)
	capability := adapter.Capability{
		Name: name, State: state, Reason: reason,
		ProductVersion: version, Surface: capabilitySurfaceCLI,
	}
	if state == adapter.CapabilitySupported {
		capability.Actions = actions
	}
	return capability
}

// gatedSyncEventCapability 区分“已验证阻断”和“仅契约声明”：只有 PreToolUse
// 有真实客户端 deny 证据，可以 supported；其余同步事件即使版本/策略满足也
// 保持 pending_review，不能进入 canary 或执行路径。
func gatedSyncEventCapability(event, version, versionReason string, policy hookPolicyState) adapter.Capability {
	capability := gatedEventCapability("hook:sync:"+event, version, versionReason, policy,
		[]string{"observe", "block"})
	if capability.State != adapter.CapabilitySupported {
		return capability
	}
	if event == eventPreToolUse {
		capability.Reason = codexPreToolUseDenyEvidence
		return capability
	}
	capability.State = adapter.CapabilityPendingReview
	capability.Actions = nil
	capability.Reason = codexSyncPendingReason
	return capability
}

func hookInstallCapability(version, versionReason string, policy hookPolicyState) adapter.Capability {
	state, reason := gate(version, versionReason, policy)
	return adapter.Capability{
		Name: "hook:install", State: state, Reason: reason,
		ProductVersion: version, Surface: capabilitySurfaceCLI,
	}
}

// hookRuntimeCapability 只在版本、策略、完整性、信任与首事件证据全部满足时
// 报告 supported；其余情况保持 unknown/unsupported 并说明阻塞原因。
func hookRuntimeCapability(home, version, versionReason string, policy hookPolicyState, integrity, trust capabilityResult, runtimeState RuntimeState, stateErr error) adapter.Capability {
	state, reason := gate(version, versionReason, policy)
	if state == adapter.CapabilitySupported {
		switch {
		case stateErr != nil && !errors.Is(stateErr, os.ErrNotExist):
			state = adapter.CapabilityUnknown
			reason = "runtime_state_unreadable：无法读取 Axivow 运行状态文件 " + RuntimeStatePath(home) + "，无法确认是否已收到 hook 事件：" + stateErr.Error()
		case integrity.State != adapter.CapabilitySupported:
			state, reason = adapter.CapabilityUnknown, runtimeBlockReason(integrity)
		case trust.State != adapter.CapabilitySupported:
			state, reason = adapter.CapabilityUnknown, trust.Reason
		case runtimeState.LastHookEventAt == nil:
			state = adapter.CapabilityUnknown
			reason = "pending_review：尚未收到首个 Codex hook 事件（hooks 可能尚未被信任、被跳过或尚未运行）"
		}
	}
	return adapter.Capability{
		Name: "hook:runtime", State: state, Reason: reason,
		ProductVersion: version, Surface: capabilitySurfaceCLI,
	}
}

// runtimeBlockReason 把完整性结论映射为 runtime 的阻塞原因：未安装/被移除
// 归入 pending_review，定义被改写归入 modified，无法校验时保留原说明。
func runtimeBlockReason(integrity capabilityResult) string {
	if integrity.State == adapter.CapabilityUnknown {
		return integrity.Reason
	}
	if strings.HasPrefix(integrity.Reason, "missing") || strings.HasPrefix(integrity.Reason, "foreign") {
		return "pending_review：hooks.json 尚未提供可用的 Axivow 安装（" + integrity.Reason + "）"
	}
	return integrity.Reason
}

// evaluateIntegrity 对比 hooks.json 中的自有命令与安装时记录的指纹。
// 没有安装指纹时无法校验，返回 unknown 而不是错误地宣称为 modified。
func evaluateIntegrity(home string, runtimeState RuntimeState, stateErr error) capabilityResult {
	expected := ""
	if stateErr == nil {
		expected = runtimeState.HooksHash
	}
	result, err := VerifyHooks(HooksPath(home), expected)
	if err != nil {
		return capabilityResult{adapter.CapabilityUnknown, "hooks.json 无法解析，无法校验完整性：" + err.Error()}
	}
	switch result {
	case "ok":
		return capabilityResult{State: adapter.CapabilitySupported}
	case "missing":
		return capabilityResult{adapter.CapabilityUnsupported, "missing：hooks.json 不存在或为空，Axivow hooks 未安装"}
	case "foreign":
		return capabilityResult{adapter.CapabilityUnsupported, "foreign：hooks.json 中没有 Axivow 管理的 handler（被移除或被其他工具替换）"}
	default:
		if expected == "" {
			return capabilityResult{adapter.CapabilityUnknown, "缺少 Axivow 安装指纹（运行状态缺失或未记录 hooks_hash），无法确认 hooks.json 是否被改写"}
		}
		return capabilityResult{adapter.CapabilityUnsupported, "modified：hooks.json 中的 Axivow handler 与安装时指纹不一致"}
	}
}
