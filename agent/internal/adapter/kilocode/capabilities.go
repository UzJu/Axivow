package kilocode

import (
	"fmt"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// Capabilities reports the honest state of the Kilo adapter for one user home.
// version comes from DetectVersion; callers must not substitute a guess. Before
// the plugin is installed and observed, install/runtime never report supported.
func Capabilities(home, pluginDir, stateDir, version string) []adapter.Capability {
	installed := Installed(PluginPath(home, pluginDir))
	capabilities := []adapter.Capability{
		versionCapability(version),
		{
			Name:    "discovery:assets",
			State:   adapter.CapabilitySupported,
			Reason:  "配置内容仅哈希，不读取密钥",
			Surface: "",
		},
		installCapability(version, installed),
		runtimeCapability(version, installed, stateDir),
	}
	capabilities = append(capabilities, hookCapabilities(version)...)
	capabilities = append(capabilities, coverageCapabilities()...)
	return capabilities
}

func versionState(version string) adapter.CapabilityState {
	if strings.TrimSpace(version) == "" {
		return adapter.CapabilityUnknown
	}
	if !SupportsVersion(version) {
		return adapter.CapabilityUnsupported
	}
	return adapter.CapabilitySupported
}

func versionCapability(version string) adapter.Capability {
	capability := adapter.Capability{
		Name:           "kilocode.version",
		State:          versionState(version),
		ProductVersion: version,
		Reason:         "CLI 与 VS Code 共用同一插件 API；surface 以插件心跳为准，不单独声称某表面支持",
	}
	if capability.State == adapter.CapabilityUnknown {
		capability.Reason = "未探测到 Kilo Code 版本（kilo/kilocode --version 失败或输出不可解析）"
	}
	if capability.State == adapter.CapabilityUnsupported {
		capability.Reason = fmt.Sprintf("Kilo 版本 %s 低于最低支持版本 %s", version, MinSupportedVersion)
	}
	return capability
}

// installCapability only reports supported when the installed file carries the
// Axivow marker. A detected version below the floor is intentionally reported
// unsupported even if a stale plugin file exists: that is the conservative
// behavior ruled by the controller, and Task 7 never installs below 7.8.0.
// Kilo's own config is untouched.
func installCapability(version string, installed bool) adapter.Capability {
	capability := adapter.Capability{Name: "hook:install", ProductVersion: version}
	switch {
	case version != "" && !SupportsVersion(version):
		capability.State = adapter.CapabilityUnsupported
		capability.Reason = fmt.Sprintf("Kilo 版本 %s 低于最低支持版本 %s，不安装插件", version, MinSupportedVersion)
	case installed:
		capability.State = adapter.CapabilitySupported
		capability.Reason = "已安装 Axivow Kilo 插件且 marker 校验通过"
	default:
		capability.State = adapter.CapabilityUnsupported
		capability.Reason = "尚未安装 Axivow Kilo 插件；不会修改 Kilo 自身配置"
	}
	return capability
}

// runtimeCapability requires a supported version, an owned plugin file and a
// heartbeat newer than 5 minutes. Anything less stays unknown: Kilo fails open
// when the plugin is missing or KILO_PURE disables it.
func runtimeCapability(version string, installed bool, stateDir string) adapter.Capability {
	capability := adapter.Capability{Name: "hook:runtime", ProductVersion: version}
	switch {
	case version == "":
		capability.State = adapter.CapabilityUnknown
		capability.Reason = "无法探测 Kilo Code 版本，无法确认插件运行时"
	case !SupportsVersion(version):
		capability.State = adapter.CapabilityUnsupported
		capability.Reason = fmt.Sprintf("Kilo 版本 %s 低于最低支持版本 %s", version, MinSupportedVersion)
	case !installed:
		capability.State = adapter.CapabilityUnknown
		capability.Reason = "Axivow Kilo 插件尚未安装或未观察到心跳，不能声称已保护"
	default:
		heartbeat, err := readRuntimeHeartbeat(RuntimeStatePath(stateDir))
		if err != nil || !heartbeatFresh(heartbeat, time.Now()) {
			capability.State = adapter.CapabilityUnknown
			capability.Reason = "插件已安装，但 5 分钟内没有心跳；插件可能未加载或被 KILO_PURE 禁用"
			return capability
		}
		capability.State = adapter.CapabilitySupported
		capability.Actions = []string{"observe"}
		capability.Reason = "5 分钟内收到插件心跳；surface 以插件自报为准"
	}
	return capability
}

// kiloPendingReviewReason 是真实客户端矩阵（2026-11-06，Kilo 7.8.18）的
// 证据结论：插件被加载，但 provider 未认证、未完成 deny 对照。
const kiloPendingReviewReason = "pending_review：VM Kilo 7.8.18 已加载插件（spool plugin.loaded/chat.message），但 provider 未认证/超时，未完成工具调用 deny 对照"

// kiloDenyVerifiedReason 是 2026-12-08 Linux VM 的真实客户端对照结论：
// 本地假模型驱动 write 工具，受保护路径写入被拒绝且目标文件不存在。
const kiloDenyVerifiedReason = "deny_verified：2026-12-08 Linux VM Kilo 7.8.40 真实客户端 sentinel deny 对照通过（write 被拒绝，目标文件未写入）"

// hookGate maps the detected version to hook availability. Unknown and
// unsupported versions never advertise actions for plugin API events.
func hookGate(version string) (adapter.CapabilityState, string) {
	switch state := versionState(version); state {
	case adapter.CapabilitySupported:
		return adapter.CapabilitySupported, ""
	case adapter.CapabilityUnsupported:
		return adapter.CapabilityUnsupported, fmt.Sprintf("Kilo 版本 %s 低于最低支持版本 %s", version, MinSupportedVersion)
	default:
		return adapter.CapabilityUnknown, "无法探测 Kilo Code 版本，无法确认插件 API 事件"
	}
}

func eventCapability(name, version, reason string, actions ...string) adapter.Capability {
	state, gateReason := hookGate(version)
	capability := adapter.Capability{Name: name, State: state, ProductVersion: version}
	if state == adapter.CapabilitySupported {
		// DenyVerifiedVersion 的 tool.execute.before 完成了真实客户端 sentinel
		// deny 对照；其他版本与其他事件最多 pending_review，Actions 仅供展示，
		// 不允许进入 canary/执行。
		if name == "hook:tool.execute.before" && version == DenyVerifiedVersion {
			capability.State = adapter.CapabilitySupported
			capability.Actions = actions
			capability.Reason = reason + "；" + kiloDenyVerifiedReason
			return capability
		}
		capability.State = adapter.CapabilityPendingReview
		capability.Actions = actions
		capability.Reason = reason + "；" + kiloPendingReviewReason
		return capability
	}
	capability.Reason = gateReason
	return capability
}

func hookCapabilities(version string) []adapter.Capability {
	return []adapter.Capability{
		eventCapability(
			"hook:tool.execute.before", version,
			"仅覆盖经过工具流水线的调用；用户 !、skill 模板 shell 与 PTY 不经过该 hook",
			"observe", "block",
		),
		eventCapability(
			"hook:tool.execute.after", version,
			"不能阻止已执行副作用；MCP 输出不盲写，形状不符时只观察",
			"observe",
		),
		eventCapability(
			"hook:chat.message", version,
			"只观察；Kilo 会持久化改写，首期不改写也不阻断",
			"observe",
		),
		unverifiedEventCapability(
			"hook:command.execute.before", version,
			"VM 未单独实测；模板 shell 已在 hook 前执行",
			"observe",
		),
		compactingCapability(version),
		eventCapability(
			"hook:event", version,
			"partial coverage：fire-and-forget、同 directory、仅 VM 观测到 session.status/idle 等，不保证完整；"+
				"只注册 session.created/status/error/compacted、permission.asked/replied、file.edited、file.watcher.updated、command.executed；"+
				"auto-approve 不发 permission.asked",
			"observe",
		),
	}
}

// unverifiedEventCapability keeps an event that exists in the plugin API at
// unknown until it is exercised on the VM; it never claims supported.
func unverifiedEventCapability(name, version, reason string, actions ...string) adapter.Capability {
	capability := eventCapability(name, version, reason, actions...)
	if capability.State == adapter.CapabilitySupported || capability.State == adapter.CapabilityPendingReview {
		capability.State = adapter.CapabilityUnknown
		capability.Reason = reason
	}
	return capability
}

// compactingCapability is deliberately unknown: the experimental hook exists in
// source but was not exercised on the VM, so only the observation interface is
// declared.
func compactingCapability(version string) adapter.Capability {
	return unverifiedEventCapability(
		"hook:experimental.session.compacting", version,
		"VM 未单独实测 experimental hook；只声明观察接口存在",
		"observe",
	)
}

// coverageCapabilities lists what Kilo cannot cover. These are product
// properties, so they stay unsupported/unknown regardless of detected version.
func coverageCapabilities() []adapter.Capability {
	return []adapter.Capability{
		{
			Name:   "hook:permission.ask",
			State:  adapter.CapabilityUnsupported,
			Reason: "Kilo 7.3.0+ 运行时未接线（文档/类型滞后）；权限只能通过 permission.asked/replied 观察",
		},
		{
			Name:   "hook:fail_closed",
			State:  adapter.CapabilityUnsupported,
			Reason: "插件加载失败、KILO_PURE 或被删除时 Kilo fail-open；不能保证失败关闭",
		},
		{
			Name:   "hook:integrity",
			State:  adapter.CapabilityUnsupported,
			Reason: "Kilo 不校验插件签名；SHA-256 只能作为文件漂移证据，不是强制完整性",
		},
		{
			Name:   "hook:coverage:user_shell",
			State:  adapter.CapabilityUnsupported,
			Reason: "用户 ! shell 命令不经过 tool.execute.before（源码确认，VM 未实测）",
		},
		{
			Name:   "hook:coverage:skill_shell",
			State:  adapter.CapabilityUnsupported,
			Reason: "skill/command 模板 !`cmd` 在 command.execute.before 之前执行（源码确认，VM 未实测）",
		},
		{
			Name:   "hook:coverage:pty",
			State:  adapter.CapabilityUnsupported,
			Reason: "PTY 输入不走工具流水线，无法阻断（源码确认，VM 未实测）",
		},
		{
			Name:   "hook:coverage:external_mcp",
			State:  adapter.CapabilityUnsupported,
			Reason: "Kilo 外部 MCP 客户端不经过 Kilo 工具流水线（源码确认，VM 未实测）",
		},
		// The capability state is unknown (the contract's "partial" has no
		// adapter state) but observe Actions stay: the attachment summary path
		// exists, only the read-before-hook behavior is unverified. This is
		// intentional and independent of the detected version.
		{
			Name:    "hook:coverage:attachments",
			State:   adapter.CapabilityUnknown,
			Actions: []string{"observe"},
			Reason:  "附件在 chat.message 触发前已被读取；只收集 type/count/size，不读取正文、data URL 或哈希；VM 未单独实测",
		},
	}
}
