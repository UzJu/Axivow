// Qoder adapter 的逐事件/版本/表面/旁路能力上报。
//
// 版本门槛（契约 §1）：
//   - < 1.0.29：hook 语义未严格化，不安装、不宣称能力；
//   - 1.0.29..1.0.46：交互式 CLI 可用，headless 未验证（unknown）；
//   - >= 1.0.47：headless/SDK 的 PreToolUse 修复，按完整能力上报。
package qoder

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

const (
	minHooksVersion     = "1.0.29"
	headlessHookVersion = "1.0.47"

	// qoderPendingReviewReason 是真实客户端矩阵（2026-11-06，Qoder 1.1.81）
	// 的证据结论：hook 被 CLI 加载，但未登录、未完成 deny 对照。
	qoderPendingReviewReason = "pending_review：VM Qoder 1.1.81 已加载 hook（spool 有 qoder 事件），但未登录/认证被阻断，未完成 deny 对照；"
)

// Capabilities 使用默认配置目录计算能力（无显式 config_dir 覆盖时）。
func Capabilities(home string, v Variant) []adapter.Capability {
	return CapabilitiesAt(home, v, ConfigDir(home, "", v))
}

// CapabilitiesAt 按指定配置目录计算能力。两个产品 ID 独立计算，互不继承。
func CapabilitiesAt(home string, v Variant, configDir string) []adapter.Capability {
	version, versionReason := DetectVersionForHome(home, v)
	bypass := DetectBypass(configDir, v)
	state, hasState := ReadIntegrationState(StatePath(configDir))
	integrity := integrityState(v, configDir, state, hasState)
	return capabilitiesFor(version, versionReason, bypass, integrity, state, v)
}

// capabilitiesFor 是能力表的纯函数部分，便于测试各版本/旁路组合。
func capabilitiesFor(version, versionReason string, bypass BypassState, integrity string, state IntegrationState, v Variant) []adapter.Capability {
	caps := []adapter.Capability{{
		Name:           v.id() + ".version",
		State:          stateForVersion(version),
		Reason:         versionReason,
		ProductVersion: version,
		Surface:        "cli",
		NativeSince:    minHooksVersion,
	}}

	if version == "" {
		caps = append(caps,
			adapter.Capability{Name: "hook:runtime", State: adapter.CapabilityUnknown, Reason: "无法探测 " + v.id() + " 版本，不宣称 hook 运行时可用", Surface: "cli"},
			adapter.Capability{Name: "hook:install", State: adapter.CapabilityUnknown, Reason: "版本未知，拒绝安装", Surface: "cli"},
		)
		return append(caps, bypassAndIntegrityCaps(bypass, integrity, state)...)
	}
	if !versionAtLeast(version, minHooksVersion) {
		caps = append(caps,
			adapter.Capability{Name: "hook:runtime", State: adapter.CapabilityUnsupported, Reason: "Qoder " + version + " 低于 " + minHooksVersion + "，hook 语义未严格化", ProductVersion: version, Surface: "cli"},
			adapter.Capability{Name: "hook:install", State: adapter.CapabilityUnsupported, Reason: "版本低于最低支持门槛", ProductVersion: version, Surface: "cli"},
		)
		return append(caps, bypassAndIntegrityCaps(bypass, integrity, state)...)
	}

	runtimeState := adapter.CapabilitySupported
	runtimeReason := "已收到真实 hook 事件"
	if bypass.State != BypassEnabled {
		runtimeState = adapter.CapabilityUnsupported
		runtimeReason = bypass.Reason
	} else if state.LastHookEventAt == nil {
		// 能力模型没有 pending_review 枚举；用 unknown + reason 表达“已安装但
		// 尚未收到首个真实事件”，避免把安装成功当成阻断可用。
		runtimeState = adapter.CapabilityUnknown
		runtimeReason = "pending_review：已安装，尚未收到首个真实 hook 事件"
	}

	caps = append(caps,
		adapter.Capability{Name: "hook:runtime", State: runtimeState, Reason: runtimeReason, ProductVersion: version, Surface: "cli"},
		adapter.Capability{Name: "hook:install", State: installState(bypass), Reason: installReason(bypass), ProductVersion: version, Surface: "cli"},
	)
	caps = append(caps, bypassAndIntegrityCaps(bypass, integrity, state)...)

	// 同步控制点：真实客户端矩阵（2026-11-06）只证明 hook 被 Qoder CLI 加载
	// （spool 有 qoder 事件），Qoder 未登录、命令停在
	// blocked_authentication_required，未完成 deny 对照。因此 block 只能
	// pending_review，不能进入 canary/执行。
	caps = append(caps,
		adapter.Capability{Name: "hook:sync:PreToolUse", State: adapter.CapabilityPendingReview, Actions: []string{"observe", "block"}, Reason: qoderPendingReviewReason + "PreToolUse 可阻断工具调用", ProductVersion: version, Surface: "cli"},
		adapter.Capability{Name: "hook:sync:UserPromptSubmit", State: adapter.CapabilityPendingReview, Actions: []string{"observe", "block"}, Reason: qoderPendingReviewReason + "UserPromptSubmit 可阻断用户输入", ProductVersion: version, Surface: "cli"},
		adapter.Capability{Name: "hook:sync:PermissionRequest", State: adapter.CapabilityPendingReview, Actions: []string{"observe", "block"}, Reason: qoderPendingReviewReason + "PermissionRequest 可拒绝授权请求", ProductVersion: version, Surface: "cli"},
	)
	// 观察事件（18 个中除 3 个同步点）：hook 已加载，但未登录/未完成真实事件
	// 验证，同样保持 pending_review。
	for _, event := range managedEvents {
		switch event {
		case eventPreToolUse, eventUserPromptSubmit, eventPermissionRequest:
			continue
		}
		caps = append(caps, adapter.Capability{
			Name: "hook:observe:" + event, State: adapter.CapabilityPendingReview,
			Actions: []string{"observe"}, Reason: qoderPendingReviewReason, ProductVersion: version, Surface: "cli",
		})
	}
	caps = append(caps, unregisteredEventCapabilities(version)...)
	// 运行表面
	caps = append(caps,
		adapter.Capability{Name: "hook:surface:gui", State: adapter.CapabilityUnsupported, Reason: "P0 只覆盖 CLI；GUI/IDE 声称兼容但未验证", ProductVersion: version},
	)
	if versionAtLeast(version, headlessHookVersion) && bypass.State != BypassHeadlessFastMode {
		caps = append(caps, adapter.Capability{Name: "hook:surface:headless", State: adapter.CapabilitySupported, Reason: "1.0.47 起 PreToolUse 在 headless/SDK 生效", ProductVersion: version, Surface: "cli"})
	} else {
		caps = append(caps, adapter.Capability{Name: "hook:surface:headless", State: adapter.CapabilityUnknown, Reason: "版本低于 " + headlessHookVersion + " 或 headless fast hook 已启用", ProductVersion: version, Surface: "cli"})
	}
	return caps
}

// unregisteredEventCapabilities 显式列出 Qoder 1.1.110 客户端已实现、但 Axivow
// P0 事件目录未注册的事件。契约要求这些事件在能力表标 unknown/unsupported，
// 不能让用户把“未注册”误当成“已覆盖”。
//
// 2026-12-11 对 1.1.110 bundle 的静态审计：事件枚举 31 项，hook 输出 schema
// 30 项；其中 18 项已注册，下列 13 项未注册。
func unregisteredEventCapabilities(version string) []adapter.Capability {
	type entry struct {
		event  string
		state  adapter.CapabilityState
		reason string
	}
	entries := []entry{
		{"InstructionsLoaded", adapter.CapabilityUnknown, "P1 未接入：" + implementedNote(version) + "，Axivow P0 未注册（安全价值低、噪声高）"},
		{"CwdChanged", adapter.CapabilityUnknown, "P1 未接入：" + implementedNote(version) + "，Axivow P0 未注册（安全价值低、噪声高）"},
		{"FileChanged", adapter.CapabilityUnknown, "P1 未接入：" + implementedNote(version) + "，Axivow P0 未注册（安全价值低、噪声高）"},
		{"WorktreeCreate", adapter.CapabilityUnsupported, "WorktreeCreate 必须返回 worktree 绝对路径，与观察型 adapter 语义冲突，Axivow 不注册"},
		{"WorktreeRemove", adapter.CapabilityUnknown, "P1 候选：" + implementedNote(version) + "，Axivow 未注册"},
		{"TaskCreated", adapter.CapabilityUnknown, "P0 未注册：" + schemaNote(version) + "，但当前事件目录未纳入"},
		{"TaskCompleted", adapter.CapabilityUnknown, "P0 未注册：" + schemaNote(version) + "，但当前事件目录未纳入"},
		{"TeammateIdle", adapter.CapabilityUnknown, "P0 未注册：" + schemaNote(version) + "，但当前事件目录未纳入"},
		{"Setup", adapter.CapabilityUnknown, "P0 未注册：" + schemaNote(version) + "，但当前事件目录未纳入"},
		{"PreModelSwitch", adapter.CapabilityUnknown, implementedNote(version) + "，未纳入 Axivow 事件目录"},
		{"PostModelSwitch", adapter.CapabilityUnknown, implementedNote(version) + "，未纳入 Axivow 事件目录"},
		{"QueryEnd", adapter.CapabilityUnknown, implementedNote(version) + "，未纳入 Axivow 事件目录"},
		{"ImagePrepare", adapter.CapabilityUnknown, "客户端内部事件，无 hook 输出 schema，未纳入 Axivow 事件目录"},
	}
	caps := make([]adapter.Capability, 0, len(entries))
	for _, e := range entries {
		caps = append(caps, adapter.Capability{
			Name: "hook:observe:" + e.event, State: e.state,
			Reason: e.reason, ProductVersion: version, Surface: "cli",
		})
	}
	return caps
}

// implementedNote 按版本描述客户端是否已确认实现未注册事件；低于静态审计
// 基线时只声明未验证，不把 1.1.110 的结论套到旧版本。
func implementedNote(version string) string {
	if versionAtLeast(version, "1.1.110") {
		return "Qoder 1.1.110 客户端已实现"
	}
	return "客户端是否实现未验证"
}

// schemaNote 按版本描述未注册事件的逐事件 schema 证据。
func schemaNote(version string) string {
	if versionAtLeast(version, "1.1.110") {
		return "Qoder 1.1.110 已提供逐事件 schema"
	}
	return "逐事件 schema 未验证"
}

func stateForVersion(version string) adapter.CapabilityState {
	if version == "" {
		return adapter.CapabilityUnknown
	}
	return adapter.CapabilitySupported
}

func installState(bypass BypassState) adapter.CapabilityState {
	switch bypass.State {
	case BypassEnabled:
		return adapter.CapabilitySupported
	case BypassUnknown:
		return adapter.CapabilityUnknown
	default:
		return adapter.CapabilityUnsupported
	}
}

func installReason(bypass BypassState) string {
	if bypass.State == BypassEnabled {
		return "可增量安装用户级 settings.json hooks"
	}
	return bypass.Reason
}

func bypassAndIntegrityCaps(bypass BypassState, integrity string, state IntegrationState) []adapter.Capability {
	caps := []adapter.Capability{{
		Name:   "hook:bypass",
		State:  bypassCapState(bypass.State),
		Reason: bypass.Reason,
	}}
	integrityCap := adapter.Capability{Name: "hook:integrity", State: adapter.CapabilityUnknown, Reason: "未确认真实事件"}
	switch integrity {
	case "ok":
		integrityCap.State = adapter.CapabilitySupported
		integrityCap.Reason = "自有 hook 指纹与安装记录一致"
	case "missing":
		integrityCap.State = adapter.CapabilityUnknown
		integrityCap.Reason = "未找到自有 hook 条目"
	case "modified":
		integrityCap.State = adapter.CapabilityUnknown
		integrityCap.Reason = "自有 hook 命令与安装记录不一致"
	case "foreign":
		integrityCap.State = adapter.CapabilityUnknown
		integrityCap.Reason = "settings.json 中没有该产品的自有 hook"
	}
	if !state.InstalledAt.IsZero() {
		integrityCap.Reason += fmt.Sprintf("（安装于 %s）", state.InstalledAt.Format("2006-01-02T15:04:05Z07:00"))
	}
	caps = append(caps, integrityCap)
	return caps
}

func bypassCapState(state string) adapter.CapabilityState {
	switch state {
	case BypassEnabled:
		return adapter.CapabilitySupported
	case BypassUnknown:
		return adapter.CapabilityUnknown
	default:
		return adapter.CapabilityUnsupported
	}
}

// integrityState 在安装记录存在时用记录中的指纹校验；否则按文件现状判断。
func integrityState(v Variant, configDir string, state IntegrationState, hasState bool) string {
	expected := ""
	if hasState {
		expected = state.HooksHash
	}
	result, err := VerifyHooks(SettingsPath(configDir), v, expected)
	if err != nil {
		return "unknown"
	}
	return result
}

// versionAtLeast 比较 a >= b 的数值版本；无法解析时返回 false。
func versionAtLeast(a, b string) bool {
	av, ok := parseVersion(a)
	if !ok {
		return false
	}
	bv, ok := parseVersion(b)
	if !ok {
		return false
	}
	for i := 0; i < 3; i++ {
		if av[i] != bv[i] {
			return av[i] > bv[i]
		}
	}
	return true
}

func parseVersion(s string) ([3]int, bool) {
	var out [3]int
	m := versionPattern.FindString(s)
	if m == "" {
		return out, false
	}
	m = strings.SplitN(m, "-", 2)[0]
	m = strings.SplitN(m, "+", 2)[0]
	parts := strings.Split(m, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
