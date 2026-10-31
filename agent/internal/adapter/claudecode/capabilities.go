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
var synchronousEvents = map[string]bool{
	"UserPromptSubmit": true,
	"PreToolUse":       true,
}

// versionPattern extracts a semver-ish version from `claude --version`.
var versionPattern = regexp.MustCompile(`\d+\.\d+\.\d+`)

// SettingsPath returns the user-level Claude Code settings file for home.
// An empty home falls back to the current user's home directory.
func SettingsPath(home string) string {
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
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "claude", "--version").Output()
	if err != nil {
		return "", "无法执行 claude --version（未安装或不在 PATH）"
	}
	if m := versionPattern.FindString(string(out)); m != "" {
		return m, ""
	}
	return "", "claude --version 输出中没有版本号"
}

// Capabilities reports, per registered event, what Axivow can do for the user
// home. It never claims a capability that has not been implemented; Block is
// only advertised for validated synchronous control points.
func Capabilities(home string) []adapter.Capability {
	version, versionReason := DetectVersion()
	surface := runtime.DetectSurface()
	hooksDisabled := ensureHooksAllowed(SettingsPath(home)) != nil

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
		case hooksDisabled:
			capability.State = adapter.CapabilityUnsupported
			capability.Reason = "hooks disabled by settings or managed policy"
			capability.Actions = nil
		case version == "":
			// Without a detected client version we cannot prove this event
			// exists on the installed build; report unknown instead of
			// advertising a capability we have not verified.
			capability.State = adapter.CapabilityUnknown
			capability.Reason = "未探测到 Claude Code 版本，无法确认该事件可用"
			capability.Actions = nil
		case event == "PreToolUse":
			capability.State = adapter.CapabilitySupported
			// PreToolUse 是唯一已验证的同步改写控制点（updatedInput）。
			capability.Actions = []string{"observe", "block", "redact"}
		case synchronousEvents[event]:
			capability.State = adapter.CapabilitySupported
			capability.Actions = []string{"observe", "block"}
		default:
			capability.State = adapter.CapabilitySupported
			capability.Reason = "只观察；该事件不支持同步阻断"
		}
		caps = append(caps, capability)
	}
	// 未实现的 Agent 扩展点显式报告 unknown，而不是让平台误以为可用。
	caps = append(caps, adapter.Capability{
		Name: "mods:turn.step", State: adapter.CapabilityUnknown, Surface: surface, Reason: "Mods 插件未经实机验证",
	})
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
