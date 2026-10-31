package claudecode

import (
	"os"
	"path/filepath"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/modsbridge"
)

// verifiedModsEvents were observed end-to-end on a real Claude Code session
// (turn/session/prompt). All other registered events are reported unknown
// until they have the same evidence.
var verifiedModsEvents = map[string]bool{
	"turn.start":        true,
	"turn.step":         true,
	"turn.complete":     true,
	"session.start":     true,
	"session.end":       true,
	"session.append":    true,
	"session.measure":   true,
	"prompt.submit":     true,
	"prompt.section":    true,
	"prompt.context":    true,
	"prompt.attachment": true,
	"prompt.compose":    true,
	"tool.call":         true,
	"tool.check":        true,
	"tool.describe":     true,
	"agent.offer":       true,
	"attribution.text":  true,
	"command.describe":  true,
	"settings.read":     true,
	"fs.read":           true,
	"fs.list":           true,
	"fs.ancestors":      true,
	"process.run":       true,
	"telemetry.log":     true,
	"clock.after":       true,
	"env.get":           true,
	"session.authorize": true,
	"session.cwd":       true,
	"session.id":        true,
	"session.repo":      true,
	"session.root":      true,
	"session.version":   true,
	"store.get":         true,
	"store.set":         true,
	"ui.log":            true,
}

// modsCapabilities reflects the real Mods install state instead of a fixed
// "unknown": unsupported when the client version is too old, unknown when the
// plugin is missing or its bridge state has not been written yet, and
// supported only when both exist.
func modsCapabilities(stateDir, surface string, hooksBlocked bool, blockedReason string) []adapter.Capability {
	caps := make([]adapter.Capability, 0, len(modsbridge.SubscribedEvents)+1)
	state, reason := modsInstallCapabilityState(stateDir)
	if hooksBlocked {
		state = adapter.CapabilityUnsupported
		reason = blockedReason
	}
	caps = append(caps, adapter.Capability{
		Name:    "mods.install",
		State:   state,
		Surface: surface,
		Reason:  reason,
	})
	for _, event := range modsbridge.SubscribedEvents {
		capability := adapter.Capability{
			Name:    "mods:" + event,
			State:   state,
			Surface: surface,
			Reason:  reason,
		}
		if state == adapter.CapabilitySupported {
			if verifiedModsEvents[event] {
				capability.Actions = []string{"observe"}
			} else {
				capability.State = adapter.CapabilityUnknown
				capability.Reason = "事件已注册，但尚未实机验证"
			}
		}
		caps = append(caps, capability)
	}
	return caps
}

func modsInstallCapabilityState(stateDir string) (adapter.CapabilityState, string) {
	if stateDir == "" {
		return adapter.CapabilityUnknown, "未配置 Axivow 状态目录，无法确认 Mods 安装状态"
	}
	bridgeStatePath := filepath.Join(stateDir, "mods-bridge.json")
	status, err := LoadModsStatus(ModsStatusPath(bridgeStatePath))
	if err != nil {
		return adapter.CapabilityUnknown, "尚未安装 Mods 插件"
	}
	switch status.State {
	case ModsStateInstalled:
		if _, err := os.Stat(bridgeStatePath); err != nil {
			return adapter.CapabilityUnknown, "插件已写入，等待 Agent 启动写入 bridge 状态"
		}
		return adapter.CapabilitySupported, ""
	case ModsStateUnsupported:
		reason := status.Reason
		if reason == "" {
			reason = status.Error
		}
		if reason == "" {
			reason = "当前 Claude Code 版本或运行表面不支持 Mods"
		}
		return adapter.CapabilityUnsupported, reason
	case ModsStateFailed:
		reason := status.Error
		if reason == "" {
			reason = "Mods 安装失败"
		}
		return adapter.CapabilityUnknown, reason
	case ModsStateSkipped:
		return adapter.CapabilityUnknown, "Mods 安装已跳过"
	default:
		return adapter.CapabilityUnknown, "Mods 安装状态未知"
	}
}
