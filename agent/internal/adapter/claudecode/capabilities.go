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
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// synchronousEvents are the events where Axivow can block synchronously.
var synchronousEvents = map[string]bool{
	"UserPromptSubmit": true,
	"PreToolUse":       true,
}

// versionPattern extracts a semver-ish version from `claude --version`.
var versionPattern = regexp.MustCompile(`\d+\.\d+\.\d+`)

// SettingsPath returns the user-level Claude Code settings file for home.
// CLAUDE_CONFIG_DIR follows Claude Code's own configuration-directory contract:
// when set it replaces ~/.claude for settings, history and plugins. This is not
// Axivow business configuration, so it is the only environment variable read.
// An empty home falls back to the current user's home directory.
func SettingsPath(home string) string {
	if dir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); dir != "" {
		return filepath.Join(dir, "settings.json")
	}
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return filepath.Join(home, ".claude", "settings.json")
}

// ClaudeInstanceID is a stable identifier for the Claude Code installation in
// the given user home. It is intentionally not the Axivow installation ID: one
// machine can host several Claude installs, and session correlation must not
// merge them. Passing the current user's home preserves the existing ID.
func ClaudeInstanceID(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	key := home + "|"
	if path, err := exec.LookPath("claude"); err == nil {
		key += path
	} else {
		key += "claude"
	}
	sum := sha256.Sum256([]byte(key))
	return "claude-" + hex.EncodeToString(sum[:8])
}

// DetectVersion probes the installed Claude Code version with a short timeout.
// A missing binary or timeout returns ("", reason) rather than a guessed value.
func DetectVersion() (string, string) {
	binary := resolveClaudeBinary()
	if binary == "" {
		return "", "未找到 claude 可执行文件（PATH 或常见安装位置）"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, binary, "--version").Output()
	if err != nil {
		return "", "无法执行 claude --version（未安装或不可执行）"
	}
	if m := versionPattern.FindString(string(out)); m != "" {
		return m, ""
	}
	return "", "claude --version 输出中没有版本号"
}

// resolveClaudeBinary mirrors Claude Code's common install locations. The
// machine service and sudo-installed user hooks often run with a PATH that
// does not include ~/.local/bin, so PATH alone is not enough.
func resolveClaudeBinary() string {
	if path, err := exec.LookPath("claude"); err == nil && path != "" {
		return path
	}
	home, _ := os.UserHomeDir()
	candidates := []string{
		filepath.Join(home, ".local", "bin", "claude"),
		filepath.Join(home, ".claude", "local", "claude"),
		filepath.Join(home, ".npm-global", "bin", "claude"),
		filepath.Join(home, ".bun", "bin", "claude"),
		"/opt/homebrew/bin/claude",
		"/usr/local/bin/claude",
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return candidate
		}
	}
	return ""
}

// Capabilities reports, per registered event, what Axivow can do for the user
// home. It never claims a capability that has not been implemented or is not
// currently installed; Block is only advertised for validated synchronous
// control points.
func Capabilities(home string) []adapter.Capability {
	version, versionReason := DetectVersion()
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return capabilitiesFor(SettingsPath(home), version, versionReason, runtime.DetectSurface(), filepath.Join(home, ".axivow"))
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
			capability.State = adapter.CapabilitySupported
			// PreToolUse 是唯一已验证的同步改写控制点（updatedInput）。
			capability.Actions = []string{"observe", "block", "redact"}
		case synchronousEvents[event]:
			capability.State = adapter.CapabilitySupported
			capability.Actions = []string{"observe", "block"}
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
