package claudecode

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// synchronousEvents are the events where Axivow can block synchronously.
// M1 契约（docs/superpowers/plans/security/08-runtime-m1-contract.md §2）把
// PermissionRequest、ConfigChange、PostToolBatch 纳入同步阻断点；只阻断，
// 不改写（改写仍只有 PreToolUse 的 updatedInput）。
var synchronousEvents = map[string]bool{
	"UserPromptSubmit":  true,
	"PreToolUse":        true,
	"PermissionRequest": true,
	"ConfigChange":      true,
	"PostToolBatch":     true,
}

// versionPattern extracts a semver-ish version from `claude --version`.
var versionPattern = regexp.MustCompile(`\d+\.\d+\.\d+`)

// 阻断能力证据分级（test/vm/real-client-matrix/README.md，2026-11-06）：
//
//   - PreToolUse/Bash 在 VM 10.211.55.9、Claude Code 2.1.316 上完成 allow/deny
//     对照：deny 后 sentinel 不存在，hook 输出 permissionDecision=deny，记为
//     deny_verified，因此可以 supported。
//   - 其余 M1 同步控制点只有契约和单元测试，没有真实客户端逐事件阻断证据，
//     保持 pending_review：可以声明预期动作，但不允许进入 canary 或执行路径。
const (
	evidencePreToolUseDeny = "real-client-matrix 2026-11-06：Claude Code 2.1.316 VM Bash deny 后 sentinel 不存在（deny_verified）"
	evidenceSyncUnverified = "M1 契约同步控制点，但真实客户端矩阵仅验证 PreToolUse/Bash deny；尚未在真实 Claude Code 验证该事件阻断（pending_review）"
)

// SettingsPath returns the user-level Claude Code settings file for home.
// CLAUDE_CONFIG_DIR follows Claude Code's own configuration-directory contract:
// when set for the current user it replaces ~/.claude for settings, history and
// plugins. Reading another user's home must not adopt the daemon's env, so the
// env is resolved through ConfigDir. This is not Axivow business configuration,
// so it is the only environment variable read.
// An empty home falls back to the current user's home directory.
func SettingsPath(home string) string {
	return filepath.Join(ConfigDir(home), "settings.json")
}

// ClaudeInstanceID is a stable identifier for the Claude Code installation in
// the given user home. It is intentionally not the Axivow installation ID: one
// machine can host several Claude installs, and session correlation must not
// merge them.
//
// The lookup must not use the calling process's PATH: the Settings Hook runs as
// the user, while the Mods bridge is processed by the root/LocalSystem daemon.
// Two processes resolving claude differently would compute different instance
// IDs for the same native session, splitting one conversation into several
// agent_sessions rows. Resolve within the home (and shared platform locations)
// so every caller sees the same installation.
func ClaudeInstanceID(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	key := home + "|"
	if path, err := ResolveBinary(home, nil); err == nil {
		key += path
	} else {
		key += "claude"
	}
	sum := sha256.Sum256([]byte(key))
	return "claude-" + hex.EncodeToString(sum[:8])
}

// DetectVersion probes the installed Claude Code version with a short timeout.
// A missing binary or timeout returns ("", reason) rather than a guessed value.
// DetectVersion reports the Claude Code version installed for home. The
// machine service runs as root/LocalSystem, so resolving against the process
// account would miss per-user installs; home must be the user whose
// integrations are being reported.
func DetectVersion(home string) (string, string) {
	binary := resolveClaudeBinary(home)
	if binary == "" {
		return "", "未找到 claude 可执行文件（PATH 或常见安装位置）"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// claudeCommandContext 在 Windows 上通过 cmd.exe 执行 .cmd/.bat 启动器；
	// 直接 CreateProcess 批处理文件会失败（见 claude_command_windows.go）。
	out, err := claudeCommandContext(ctx, binary, "--version").Output()
	if err != nil {
		return "", "无法执行 claude --version（未安装或不可执行）"
	}
	if m := versionPattern.FindString(string(out)); m != "" {
		return m, ""
	}
	return "", "claude --version 输出中没有版本号"
}

// claudeCommand builds the command used to run a resolved Claude Code binary.
// On Windows, .cmd/.bat launchers must run through cmd.exe; see
// claude_command_windows.go for the quoting rules and their Go stdlib basis.
func claudeCommand(path string, args ...string) *exec.Cmd {
	return claudeCommandContext(context.Background(), path, args...)
}

// resolveClaudeBinary returns the launcher for the given user home (empty uses
// the current user). The search order and the Windows .cmd/.bat handling live
// in binary.go so discovery uses exactly the same rules.
func resolveClaudeBinary(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	path, err := ResolveBinary(home, exec.LookPath)
	if err != nil {
		return ""
	}
	return path
}

// Capabilities reports, per registered event, what Axivow can do for the user
// home. It never claims a capability that has not been implemented or is not
// currently installed; Block is only advertised for validated synchronous
// control points.
func Capabilities(home string) []adapter.Capability {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	installs := InstalledSurfaces(home)
	if len(installs) == 0 {
		version, versionReason := DetectVersion(home)
		installs = []SurfaceInstall{{Surface: runtime.DetectSurface(), Version: version, VersionReason: versionReason}}
	}
	return capabilitiesForInstalls(SettingsPath(home), installs, filepath.Join(home, ".axivow"))
}

// capabilitiesFor is the settings-aware part of Capabilities. Installed Axivow
// hooks are verified in the actual settings file; a registered event that is
// not a validated synchronous control point stays observe-only/unknown.
func capabilitiesFor(settingsPath, version, versionReason, surface, axivowStateDir string) []adapter.Capability {
	blockedReason, hooksBlocked := hookPolicyBlockReason(settingsPath)
	installed := installedHookEvents(settingsPath)

	caps := make([]adapter.Capability, 0, len(managedEvents)+5)
	caps = append(caps, adapter.Capability{
		Name: "claude-code.version", State: stateFor(version == ""),
		Reason: versionReason, ProductVersion: version, Surface: surface,
	})
	for _, event := range managedEvents {
		capability := adapter.Capability{
			Name:           "hook:" + event,
			ProductVersion: version,
			Surface:        surface,
			Actions:        []string{"observe"},
		}
		switch {
		case hooksBlocked:
			capability.State = adapter.CapabilityUnsupported
			capability.Reason = blockedReason
			capability.Actions = nil
		case version == "":
			// Without a detected client version we cannot prove this event
			// exists on the installed build; report unknown instead of
			// advertising a capability we have not verified.
			capability.State = adapter.CapabilityUnknown
			capability.Reason = "未探测到 Claude Code 版本，无法确认该事件可用"
			capability.Actions = nil
		case !installed[event]:
			capability.State = adapter.CapabilityUnknown
			capability.Reason = "settings 中未发现 Axivow 管理的该事件 Hook（未安装或已被移除）"
			capability.Actions = nil
		case event == "PreToolUse":
			// 唯一在真实客户端完成 allow/deny 对照的阻断点。
			capability.State = adapter.CapabilitySupported
			capability.Actions = []string{"observe", "block"}
			capability.Reason = evidencePreToolUseDeny
		case synchronousEvents[event]:
			// 契约声明的同步控制点，但还没有真实客户端逐事件阻断证据。
			capability.State = adapter.CapabilityPendingReview
			capability.Actions = []string{"observe", "block"}
			capability.Reason = evidenceSyncUnverified
		default:
			// 已注册但未验证为同步控制点：保持 observe 语义，不夸大为可阻断。
			capability.State = adapter.CapabilityUnknown
			capability.Reason = "已注册；该事件只观察，不是已验证的同步阻断点"
			capability.Actions = []string{"observe"}
		}
		caps = append(caps, capability)
	}
	// Mods 能力按真实安装状态上报：只有插件写入且 bridge 状态存在时才 supported。
	caps = append(caps, modsCapabilities(axivowStateDir, surface, hooksBlocked, blockedReason)...)
	// OS 探针能力按当前运行平台的最小实现状态如实上报。
	for _, probeCapability := range platform.CapabilitiesForOS(goruntime.GOOS) {
		caps = append(caps, adapter.Capability{
			Name:    probeCapability.Name,
			State:   probeCapabilityState(probeCapability.State),
			Reason:  probeCapability.Reason,
			Surface: "os-probe",
		})
	}
	return caps
}

// probeCapabilityState 将 OS 探针状态映射为 adapter 能力状态。adapter 没有
// planned/permission_denied 状态：planned 与权限降级都报告 unknown，
// 具体原因保留在 Reason 中，避免把未验证能力标为 supported。
func probeCapabilityState(state platform.State) adapter.CapabilityState {
	switch state {
	case platform.StateSupported:
		return adapter.CapabilitySupported
	case platform.StateUnsupported:
		return adapter.CapabilityUnsupported
	case platform.StatePlanned, platform.StatePermissionDenied:
		return adapter.CapabilityUnknown
	default:
		return adapter.CapabilityUnknown
	}
}

func stateFor(unknown bool) adapter.CapabilityState {
	if unknown {
		return adapter.CapabilityUnknown
	}
	return adapter.CapabilitySupported
}
