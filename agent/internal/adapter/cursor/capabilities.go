// Cursor 能力上报：版本门槛、逐事件/动作、安装层级、运行表面、冲突与完整性。
//
// 能力按（产品, 表面, 事件, 动作）粒度声明；任何非 supported 条目都带原因。
// 契约见 docs/architecture/cursor-adapter-hooks.md §1、§2、§7。
package cursor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

const (
	// minHooksVersion 与安装器共用同一门槛，避免能力与安装判断漂移。
	minHooksVersion = MinHooksVersion
	// hooksIntroducedVersion 是 Cursor Hooks 首次出现的客户端版本（契约 §1）。
	hooksIntroducedVersion = "1.7"
	// PendingReviewReason 是 hook:runtime 等待首个事件的原因文本。线上映射依赖
	// 该文本，修改时必须同步 toProtoCapabilities 的默认值。
	PendingReviewReason = "等待首个 Cursor hook 事件"
	// CursorStaticOnlyReason 记录当前阻断证据级别：真实客户端矩阵只做了临时
	// HOME 的 hooks schema 校验（Cursor 3.27.22 GUI/keychain 无法无头执行），
	// 因此事件级能力保持 pending_review，不能声明 supported 或进入 canary。
	CursorStaticOnlyReason = "static_only：VM Cursor 3.27.22 无头不可行（GUI/keychain 锁定），仅校验 hooks schema，未在真实客户端验证阻断（pending_review）"
	// unknownSurface 用于无法区分运行表面的能力。
	unknownSurface = "unknown"
)

// enforceHookEvents 是 7 个同步控制点；其余受管事件只 Observe。
var enforceHookEvents = []string{
	eventPreToolUse,
	eventSubagentStart,
	eventBeforeShellExecution,
	eventBeforeMCPExecution,
	eventBeforeReadFile,
	eventBeforeTabFileRead,
	eventBeforeSubmitPrompt,
}

// observeHookEvents 是除同步控制点外的 14 个观察事件。
var observeHookEvents = []string{
	eventSessionStart,
	eventSessionEnd,
	eventPostToolUse,
	eventPostToolUseFailure,
	eventSubagentStop,
	eventAfterShellExecution,
	eventAfterMCPExecution,
	eventAfterFileEdit,
	eventPreCompact,
	eventStop,
	eventAfterAgentResponse,
	eventAfterAgentThought,
	eventAfterTabFileEdit,
	eventWorkspaceOpen,
}

// IntegrationStatePath 返回默认的 Axivow 集成状态文件路径。守护进程按配置的
// policy_cache_file 同目录写入；这里提供用户 home 下的默认位置，供没有显式
// 状态路径的调用方使用。
func IntegrationStatePath(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return filepath.Join(home, ".axivow", "cursor-integration.json")
}

// Capabilities 报告用户 home 下 Cursor 的逐项能力，状态文件取默认位置。
func Capabilities(home string) []adapter.Capability {
	return CapabilitiesFor(home, IntegrationStatePath(home), "")
}

// CapabilitiesFor 是 Capabilities 的显式状态路径版本。版本优先取安装状态中的
// product_version；没有可用记录时才探测 cursor-agent，避免能力上报与门禁判断
// 使用不同版本。evidencePath 指向 spool 同目录的 hook 运行证据：状态文件没有
// last_hook_event_at 时回退到它，避免 root 安装、普通用户 Hook 无法改写状态时
// hook:runtime 永久停在 pending_review。
func CapabilitiesFor(home, statePath, evidencePath string) []adapter.Capability {
	if statePath == "" {
		statePath = IntegrationStatePath(home)
	}
	state, err := ReadIntegrationState(statePath)
	if err != nil {
		// 损坏的状态不能证明任何安装结果；按无状态上报，完整性记 missing。
		state = nil
	}
	var lastHookEvent *time.Time
	if state != nil && state.LastHookEventAt != nil {
		lastHookEvent = state.LastHookEventAt
	} else if at, err := ReadHookEvidence(evidencePath); err == nil {
		lastHookEvent = at
	}
	version, versionReason := resolvedVersion(home, state)
	return capabilitiesFor(version, versionReason, state, lastHookEvent)
}

func resolvedVersion(home string, state *IntegrationState) (string, string) {
	if state != nil {
		if version := strings.TrimSpace(state.ProductVersion); version != "" {
			return version, ""
		}
	}
	return DetectVersion(home)
}

func capabilitiesFor(version, versionReason string, state *IntegrationState, lastHookEvent *time.Time) []adapter.Capability {
	caps := make([]adapter.Capability, 0, 40)
	caps = append(caps, versionCapability(version, versionReason))
	caps = append(caps, discoveryCapability())
	caps = append(caps, installCapability(version, versionReason, state, HookScopeUser))
	caps = append(caps, installCapability(version, versionReason, state, HookScopeProject))
	caps = append(caps, runtimeCapability(version, versionReason, state, lastHookEvent))
	caps = append(caps, workspaceTrustCapability())
	caps = append(caps, eventCapabilities(version, versionReason)...)
	caps = append(caps, askCapability())
	caps = append(caps, surfaceCapabilities(version)...)
	caps = append(caps, conflictCapability())
	caps = append(caps, failClosedCapability(state))
	caps = append(caps, integrityCapability(state))
	return caps
}

func versionCapability(version, versionReason string) adapter.Capability {
	capability := adapter.Capability{
		Name:           "cursor.version",
		State:          adapter.CapabilitySupported,
		Reason:         versionReason,
		ProductVersion: version,
		Surface:        unknownSurface,
	}
	if version == "" {
		capability.State = adapter.CapabilityUnknown
	}
	return capability
}

func discoveryCapability() adapter.Capability {
	return adapter.Capability{
		Name:    "discovery:assets",
		State:   adapter.CapabilitySupported,
		Reason:  "只读发现 hooks.json、mcp.json、extensions 清单、项目 rules 与 AGENTS.md",
		Actions: []string{"observe"},
		Surface: unknownSurface,
	}
}

// installCapability 只根据安装记录判断某一层是否已安装；没有状态文件时无法
// 证明 enabled/scope，按 unsupported 上报而不是猜测配置。
func installCapability(version, versionReason string, state *IntegrationState, layer HookScope) adapter.Capability {
	capability := adapter.Capability{
		Name:           "hook:install:" + string(layer),
		ProductVersion: version,
		Surface:        unknownSurface,
	}
	switch {
	case version == "":
		capability.State = adapter.CapabilityUnsupported
		capability.Reason = "无法探测 Cursor 版本：" + versionReason
	case !VersionAtLeast(version, minHooksVersion):
		capability.State = adapter.CapabilityUnsupported
		capability.Reason = fmt.Sprintf("Cursor %s 低于 hooks 最低版本 %s，不写 hooks.json", version, minHooksVersion)
	case state == nil:
		capability.State = adapter.CapabilityUnsupported
		capability.Reason = "未找到 cursor-integration.json，无法确认 enabled/scope 与安装结果"
	case !state.Enabled:
		capability.State = adapter.CapabilityUnsupported
		capability.Reason = "integrations.cursor.enabled=false，未安装 hooks"
	case !scopeIncludes(state.Scope, layer):
		capability.State = adapter.CapabilityUnsupported
		capability.Reason = fmt.Sprintf("integrations.cursor.scope=%s 不包含 %s 层", state.Scope, layer)
	case layer == HookScopeProject && len(state.Projects) == 0:
		capability.State = adapter.CapabilityUnsupported
		capability.Reason = "无可用项目根（未配置、全部不存在、不是目录或被跳过）" + skippedSummary(state.Skipped)
	case layer == HookScopeUser && state.UserPath == "":
		capability.State = adapter.CapabilityUnsupported
		capability.Reason = "安装记录没有用户级 hooks 路径（安装失败或已被清理）"
	default:
		capability.State = adapter.CapabilitySupported
		if layer == HookScopeProject {
			capability.Reason = fmt.Sprintf("已为 %d 个项目根安装项目级 hooks", len(state.Projects))
		} else if state.UserPath != "" {
			capability.Reason = "已安装用户级 hooks：" + state.UserPath
		} else {
			capability.Reason = "scope 包含 user 且集成已启用"
		}
	}
	return capability
}

func scopeIncludes(scope string, layer HookScope) bool {
	switch scope {
	case "project":
		return layer == HookScopeProject
	case "user":
		return layer == HookScopeUser
	default:
		return true
	}
}

func skippedSummary(skipped []SkippedRoot) string {
	if len(skipped) == 0 {
		return ""
	}
	return fmt.Sprintf("；%d 个配置根被跳过", len(skipped))
}

func runtimeCapability(version, versionReason string, state *IntegrationState, lastHookEvent *time.Time) adapter.Capability {
	capability := adapter.Capability{
		Name:           "hook:runtime",
		ProductVersion: version,
		Surface:        unknownSurface,
	}
	switch {
	case version == "":
		capability.State = adapter.CapabilityUnknown
		capability.Reason = "无法探测 Cursor 版本：" + versionReason
	case !VersionAtLeast(version, minHooksVersion):
		capability.State = adapter.CapabilityUnsupported
		capability.Reason = fmt.Sprintf("Cursor %s 低于 hooks 最低版本 %s", version, minHooksVersion)
	case state != nil && !state.Enabled:
		capability.State = adapter.CapabilityUnsupported
		capability.Reason = "integrations.cursor.enabled=false，Hook 不会执行"
	case lastHookEvent != nil:
		capability.State = adapter.CapabilitySupported
		capability.Actions = []string{"observe"}
		capability.Reason = "已收到 Cursor hook 事件（" + lastHookEvent.UTC().Format(time.RFC3339) + "）"
	default:
		// 尚未收到首个真实事件：原生能力已声明，但不把安装成功当作已生效。
		capability.State = adapter.CapabilityPendingReview
		capability.Reason = PendingReviewReason
	}
	return capability
}

func workspaceTrustCapability() adapter.Capability {
	return adapter.Capability{
		Name:    "hook:workspace_trust",
		State:   adapter.CapabilityUnknown,
		Reason:  "项目级 hooks 是否在当前工作区加载取决于 Workspace Trust；默认值与加载行为未经实机确认",
		Surface: unknownSurface,
	}
}

func eventCapabilities(version, versionReason string) []adapter.Capability {
	gateState, gateReason := eventGate(version, versionReason)
	caps := make([]adapter.Capability, 0, len(enforceHookEvents)+len(observeHookEvents))
	for _, event := range enforceHookEvents {
		capability := adapter.Capability{
			Name:           "hook:enforce:" + event,
			ProductVersion: version,
			Surface:        unknownSurface,
			NativeSince:    hooksIntroducedVersion,
		}
		if gateState == adapter.CapabilitySupported {
			// hooks schema 与版本满足只说明“可以注册”，不等于真实客户端已执行
			// 或阻断；VM 只有 static_only 证据，保持 pending_review。
			capability.State = adapter.CapabilityPendingReview
			capability.Actions = []string{"observe", "block"}
			capability.Reason = CursorStaticOnlyReason
		} else {
			capability.State = gateState
			capability.Reason = gateReason
		}
		caps = append(caps, capability)
	}
	for _, event := range observeHookEvents {
		capability := adapter.Capability{
			Name:           "hook:observe:" + event,
			ProductVersion: version,
			Surface:        unknownSurface,
			NativeSince:    hooksIntroducedVersion,
		}
		if gateState == adapter.CapabilitySupported {
			capability.State = adapter.CapabilityPendingReview
			capability.Actions = []string{"observe"}
			capability.Reason = CursorStaticOnlyReason
		} else {
			capability.State = gateState
			capability.Reason = gateReason
		}
		caps = append(caps, capability)
	}
	return caps
}

func eventGate(version, versionReason string) (adapter.CapabilityState, string) {
	switch {
	case version == "":
		return adapter.CapabilityUnknown, "无法探测 Cursor 版本：" + versionReason
	case !VersionAtLeast(version, minHooksVersion):
		return adapter.CapabilityUnsupported, fmt.Sprintf("Cursor %s 低于 hooks 最低版本 %s", version, minHooksVersion)
	default:
		return adapter.CapabilitySupported, ""
	}
}

func askCapability() adapter.Capability {
	return adapter.Capability{
		Name:    "hook:ask",
		State:   adapter.CapabilityUnsupported,
		Actions: []string{"ask"},
		Reason:  "Cursor 接受 ask 但不强制（只有 deny 生效），Axivow 不输出 ask",
		Surface: unknownSurface,
	}
}

func surfaceCapabilities(version string) []adapter.Capability {
	return []adapter.Capability{
		{
			Name:           "hook:surface:desktop",
			ProductVersion: version,
			Surface:        "desktop",
			State:          adapter.CapabilityUnknown,
			Reason:         "Cursor Desktop/IDE 的逐表面 hook 支持未经实机确认",
		},
		{
			Name:           "hook:surface:cli",
			ProductVersion: version,
			Surface:        "cli",
			State:          adapter.CapabilityUnknown,
			Reason:         "Cursor CLI 事件矩阵官方未给出，未经实机确认；不把 IDE 能力外推到 CLI",
		},
		{
			Name:           "hook:surface:cloud",
			ProductVersion: version,
			Surface:        "cloud",
			State:          adapter.CapabilityUnsupported,
			Reason:         "Cursor 云代理不加载用户级 hooks，也没有 session 事件",
		},
	}
}

func conflictCapability() adapter.Capability {
	return adapter.Capability{
		Name:    "hook:conflict:third_party_import",
		State:   adapter.CapabilitySupported,
		Reason:  "Claude Code hook handler 已按 stdin 形状（cursor_version，或 conversation_id 且无 session_id）拒绝 Cursor 事件，避免三方导入重复执行",
		Surface: unknownSurface,
	}
}

func failClosedCapability(state *IntegrationState) adapter.Capability {
	capability := adapter.Capability{Name: "hook:fail_closed", Surface: unknownSurface}
	if state == nil {
		capability.State = adapter.CapabilityUnknown
		capability.Reason = "未找到 cursor-integration.json，无法确认 failClosed 配置"
		return capability
	}
	capability.State = adapter.CapabilitySupported
	if state.FailClosed {
		capability.Reason = "fail_closed=on：hook 崩溃、超时、非零退出或无输出时由 Cursor 阻断"
	} else {
		capability.Reason = "fail_closed=off：hook 异常时 Cursor 默认放行（fail-open），安全关键场景建议开启"
	}
	return capability
}

func integrityCapability(state *IntegrationState) adapter.Capability {
	capability := adapter.Capability{Name: "hook:integrity", Surface: unknownSurface}
	switch currentIntegrity(state) {
	case VerifyOK:
		capability.State = adapter.CapabilitySupported
		capability.Reason = "ok：安装的 hooks.json 中 Axivow 条目与记录一致"
	case VerifyModified:
		capability.State = adapter.CapabilityUnknown
		capability.Reason = "modified：hooks.json 中的 Axivow 条目与安装记录不一致"
	case VerifyForeign:
		capability.State = adapter.CapabilityUnknown
		capability.Reason = "foreign：hooks.json 存在但没有 Axivow 条目"
	default:
		capability.State = adapter.CapabilityUnknown
		capability.Reason = "missing：未找到安装的 hooks.json（未安装、已被删除或状态缺失）"
	}
	return capability
}

// currentIntegrity 校验状态记录的所有 hooks 文件。多文件时任一 modified 优先，
// 其次 foreign；只有全部 ok 才报告 ok。缺少状态时按 missing 处理。
func currentIntegrity(state *IntegrationState) string {
	if state == nil {
		return VerifyMissing
	}
	paths := state.HooksFiles()
	if len(paths) == 0 {
		if state.Integrity != "" {
			return state.Integrity
		}
		return VerifyMissing
	}
	return verifyHooksFiles(paths, state.HooksHash)
}

// computeIntegrity 在写状态文件时计算一次快照，便于离线读取状态的人看到安装
// 当时的校验结果；能力上报仍会重新校验当前文件。
func computeIntegrity(state *IntegrationState) string {
	paths := state.HooksFiles()
	if len(paths) == 0 {
		return VerifyMissing
	}
	return verifyHooksFiles(paths, state.HooksHash)
}

func verifyHooksFiles(paths []string, expectedHash string) string {
	allOK := true
	modified := false
	foreign := false
	for _, path := range paths {
		result, err := VerifyHooks(path, expectedHash)
		if err != nil {
			// 文件不可解析时不能声称一致；归入 modified 并保留原因由调用方决定。
			return VerifyModified
		}
		switch result {
		case VerifyOK:
		case VerifyModified:
			modified = true
			allOK = false
		case VerifyForeign:
			foreign = true
			allOK = false
		default:
			allOK = false
		}
	}
	switch {
	case modified:
		return VerifyModified
	case foreign:
		return VerifyForeign
	case allOK:
		return VerifyOK
	default:
		return VerifyMissing
	}
}
