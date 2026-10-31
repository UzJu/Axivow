package claudecode

import (
	"context"
	"os/exec"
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

// Capabilities reports, per registered event, what Axivow can do on this
// endpoint. It never claims a capability that has not been implemented; Block
// is only advertised for validated synchronous control points.
func Capabilities(settingsPath string) []adapter.Capability {
	version, versionReason := DetectVersion()
	surface := runtime.DetectSurface()
	hooksDisabled := ensureHooksAllowed(settingsPath) != nil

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
