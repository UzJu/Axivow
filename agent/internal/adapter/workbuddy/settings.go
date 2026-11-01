// Package workbuddy 的 Settings Hooks 安装器。
//
// 所有权识别基于命令中的稳定 marker `AXIVOW_MANAGED_HOOK=1` 且要求命令含
// `--agent workbuddy`，不依赖可执行文件路径：版本槽位切换或配置路径变化时，
// 安装器会原地更新已有 Hook，卸载器仍能识别并删除，不会产生重复 Hook。写入前
// 备份，临时文件 + rename 原子替换，并以锁文件串行化与用户/其他插件的并发修改。
package workbuddy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter/hookcmd"
	"github.com/UzJu/Axivow/agent/internal/adapter/installfile"
)

// ManagedHookMarker identifies Axivow-owned hook commands across upgrades.
const ManagedHookMarker = "AXIVOW_MANAGED_HOOK=1"

// ManagedEvents 是首版注册的官方事件；其余官方名单事件只在能力表出现。
var ManagedEvents = []string{
	"SessionStart", "SessionEnd", "SubagentStart", "SubagentStop",
	"UserPromptSubmit", "PreToolUse", "PostToolUse", "PermissionRequest",
	"Notification", "Stop", "PreCompact", "PostCompact",
}

// HooksDisabledError reports that the user's settings forbid hooks; the caller
// must surface this as unsupported.
type HooksDisabledError struct {
	Reason string
}

func (e *HooksDisabledError) Error() string { return e.Reason }

// hookCommand builds the registered command and its handler timeout, carrying
// the ownership marker.
func hookCommand(exePath, configPath, event string, timeoutSeconds int) (string, int) {
	command := ManagedHookMarker + " " + hookcmd.ShellQuote(exePath) +
		" hook --config " + hookcmd.ShellQuote(configPath) +
		" --agent workbuddy --event " + event
	if runtime.GOOS == "windows" {
		command = "set \"" + ManagedHookMarker + "\" && " + hookcmd.WindowsQuote(exePath) +
			" hook --config " + hookcmd.WindowsQuote(configPath) +
			" --agent workbuddy --event " + event
	}
	return command, timeoutSeconds
}

// isAxivowHookCommand identifies Axivow-owned WorkBuddy commands by the stable
// marker and the product argument, independent of the executable or config path.
func isAxivowHookCommand(command string) bool {
	return strings.Contains(command, ManagedHookMarker) &&
		strings.Contains(command, " hook ") &&
		strings.Contains(command, "--agent workbuddy")
}

// InstallSettings merges Axivow hooks into a single settings file.
func InstallSettings(path, exePath, configPath string, timeoutSeconds int) error {
	return manageHooks(path, exePath, configPath, timeoutSeconds, true)
}

// UninstallSettings removes only Axivow-owned hooks from a single settings file.
func UninstallSettings(path, exePath, configPath string) error {
	return manageHooks(path, exePath, configPath, 0, false)
}

// hookPolicyBlockReason reports whether the settings files disable hooks.
// WorkBuddy's official schema exposes disableAllHooks; allowManagedHooksOnly is
// not documented for WorkBuddy, so it is not invented here.
func hookPolicyBlockReason(settingsPath string) (string, bool) {
	paths := []string{settingsPath, filepath.Join(filepath.Dir(settingsPath), "settings.local.json")}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var root struct {
			DisableAllHooks *bool `json:"disableAllHooks"`
		}
		if json.Unmarshal(data, &root) != nil {
			continue
		}
		if root.DisableAllHooks != nil && *root.DisableAllHooks {
			return "Hook 已禁用（" + path + " 中 disableAllHooks=true）", true
		}
	}
	return "", false
}

// EnsureHooksAllowed reports an unsupported capability when hooks are disabled
// by the settings file or its sibling settings.local.json.
func EnsureHooksAllowed(settingsPath string) error {
	if reason, blocked := hookPolicyBlockReason(settingsPath); blocked {
		return &HooksDisabledError{Reason: reason}
	}
	return nil
}

// InstalledEvents returns the events that currently have an Axivow-managed
// handler in the settings file.
func InstalledEvents(settingsPath string) map[string]bool {
	installed := map[string]bool{}
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		return installed
	}
	var root struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if json.Unmarshal(data, &root) != nil {
		return installed
	}
	for event, groups := range root.Hooks {
		for _, group := range groups {
			for _, handler := range group.Hooks {
				if isAxivowHookCommand(handler.Command) {
					installed[event] = true
				}
			}
		}
	}
	return installed
}

func manageHooks(path, exePath, configPath string, timeoutSeconds int, install bool) error {
	return installfile.Update(path, func(data []byte) ([]byte, error) {
		if data == nil {
			if !install {
				return nil, nil // 无设置文件即无需卸载
			}
			data = []byte("{}")
		}
		root := map[string]json.RawMessage{}
		if err := json.Unmarshal(data, &root); err != nil {
			return nil, err
		}
		if root == nil {
			root = map[string]json.RawMessage{}
		}
		hooks := map[string][]json.RawMessage{}
		if raw, ok := root["hooks"]; ok && string(raw) != "null" {
			if err := json.Unmarshal(raw, &hooks); err != nil {
				return nil, err
			}
		}

		changed := false
		for _, event := range ManagedEvents {
			cmd, timeout := hookCommand(exePath, configPath, event, timeoutSeconds)
			groups, eventChanged, err := reconcileEvent(hooks[event], cmd, timeout, install)
			if err != nil {
				return nil, err
			}
			if eventChanged {
				changed = true
			}
			if len(groups) == 0 {
				delete(hooks, event)
			} else {
				hooks[event] = groups
			}
		}

		if !changed {
			return nil, nil
		}
		if len(hooks) == 0 {
			delete(root, "hooks")
		} else {
			b, err := json.Marshal(hooks)
			if err != nil {
				return nil, err
			}
			root["hooks"] = b
		}
		result, err := json.MarshalIndent(root, "", "  ")
		if err != nil {
			return nil, err
		}
		return append(result, '\n'), nil
	})
}

// reconcileEvent makes the event's managed hooks match exactly one command:
// existing Axivow handlers are updated in place (upgrade/config/timeout change),
// duplicates are removed, and uninstall drops them entirely. Other handlers and
// groups are preserved untouched.
func reconcileEvent(groups []json.RawMessage, want string, timeoutSeconds int, install bool) ([]json.RawMessage, bool, error) {
	out := make([]json.RawMessage, 0, len(groups))
	changed := false
	found := false

	for _, groupRaw := range groups {
		var group map[string]json.RawMessage
		if err := json.Unmarshal(groupRaw, &group); err != nil {
			return nil, false, err
		}
		var handlers []json.RawMessage
		if raw, ok := group["hooks"]; ok {
			if err := json.Unmarshal(raw, &handlers); err != nil {
				return nil, false, err
			}
		}
		kept := make([]json.RawMessage, 0, len(handlers))
		for _, h := range handlers {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(h, &fields); err != nil {
				return nil, false, err
			}
			var current string
			_ = json.Unmarshal(fields["command"], &current)
			if !isAxivowHookCommand(current) {
				kept = append(kept, h)
				continue
			}
			if !install {
				changed = true
				continue
			}
			if !found {
				found = true
				var currentTimeout int
				_ = json.Unmarshal(fields["timeout"], &currentTimeout)
				if current != want || currentTimeout != timeoutSeconds {
					fields["command"] = mustJSON(want)
					fields["timeout"] = mustJSON(timeoutSeconds)
					updated, err := json.Marshal(fields)
					if err != nil {
						return nil, false, err
					}
					kept = append(kept, updated)
					changed = true
				} else {
					kept = append(kept, h)
				}
				continue
			}
			changed = true // 删除重复的 Axivow 处理器
		}
		if len(kept) == 0 {
			changed = true
			continue
		}
		b, err := json.Marshal(kept)
		if err != nil {
			return nil, false, err
		}
		group["hooks"] = b
		groupRaw, err = json.Marshal(group)
		if err != nil {
			return nil, false, err
		}
		out = append(out, groupRaw)
	}

	if install && !found {
		newGroup := map[string]any{
			"matcher": "*",
			"hooks": []map[string]any{{
				"type": "command", "command": want, "timeout": timeoutSeconds,
			}},
		}
		b, err := json.Marshal(newGroup)
		if err != nil {
			return nil, false, err
		}
		out = append(out, b)
		changed = true
	}
	return out, changed, nil
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
