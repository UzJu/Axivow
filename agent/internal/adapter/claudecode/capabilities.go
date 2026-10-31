package claudecode

import (
	"context"
	"os/exec"
	"regexp"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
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

	caps := make([]adapter.Capability, 0, len(managedEvents)+2)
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
	// 未实现的能力显式报告 planned，而不是让平台误以为可用。
	caps = append(caps,
		adapter.Capability{Name: "mods:turn.step", State: adapter.CapabilityUnknown, Surface: surface, Reason: "Mods 插件未经实机验证"},
		adapter.Capability{Name: "os:process:enumerate", State: adapter.CapabilityUnknown, Surface: "os-probe", Reason: "按平台探针实现状态上报"},
		adapter.Capability{Name: "os:network:enumerate", State: adapter.CapabilityUnknown, Surface: "os-probe", Reason: "按平台探针实现状态上报"},
	)
	return caps
}

func stateFor(unknown bool) adapter.CapabilityState {
	if unknown {
		return adapter.CapabilityUnknown
	}
	return adapter.CapabilitySupported
}
