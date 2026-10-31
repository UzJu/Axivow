// Package claudecode 的 Settings 安装器：以所有权标记（exe 路径 + hook 子命令）增量管理
// Claude Code Settings Hook，只增删 Axivow 自己的 Hook，不覆盖其他设置或 Hook。
package claudecode

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// managedEvents 是安装时注册的 Claude Code Settings Hook 事件。
var managedEvents = []string{
	"SessionStart", "Setup", "InstructionsLoaded", "UserPromptSubmit",
	"UserPromptExpansion", "MessageDisplay", "PreToolUse", "PermissionRequest",
	"PostToolUse", "PostToolUseFailure", "PostToolBatch", "PermissionDenied",
	"Notification", "SubagentStart", "SubagentStop", "TaskCreated",
	"TaskCompleted", "Stop", "StopFailure", "TeammateIdle",
	"ConfigChange", "CwdChanged", "DirectoryAdded", "FileChanged",
	"WorktreeCreate", "WorktreeRemove", "PreCompact", "PostCompact",
	"PreModelSwitch", "PostModelSwitch", "SessionEnd",
	"Elicitation", "ElicitationResult",
}

// hookCommand 是注册到 Settings 的 Hook 命令，带所有权标记（可执行文件路径 +
// hook 子命令 + 固定配置文件路径）。
func hookCommand(exePath, configPath, event string) string {
	return shellQuote(exePath) + " hook --config " + shellQuote(configPath) + " --agent claude-code --event " + event
}

// isAxivowHookCommand 判断命令是否由本 Agent 注册（按 exe 路径 + hook 子命令识别）。
func isAxivowHookCommand(command, exePath string) bool {
	// 命令形如: '"/abs/axivow-agent"' hook --config '...' --agent claude-code --event X
	return strings.Contains(command, exePath) &&
		strings.Contains(command, " hook ") &&
		strings.Contains(command, "--agent claude-code")
}

// Install 把 Hook 合并到指定 settings 文件。文件缺失时创建空对象。
func Install(settingsPath, exePath, configPath string) error {
	return manageHooks(settingsPath, exePath, configPath, true)
}

// Uninstall 只移除本 Agent 注册的 Hook；保留其他设置与 Hook。
func Uninstall(settingsPath, exePath, configPath string) error {
	return manageHooks(settingsPath, exePath, configPath, false)
}

func manageHooks(path, exePath, configPath string, install bool) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if !install {
			return nil // 无设置文件即无需卸载
		}
		data = []byte("{}")
	} else if err != nil {
		return err
	}
	root := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &root); err != nil {
		return err
	}
	if root == nil {
		root = map[string]json.RawMessage{}
	}
	hooks := map[string][]json.RawMessage{}
	if raw, ok := root["hooks"]; ok && string(raw) != "null" {
		if err := json.Unmarshal(raw, &hooks); err != nil {
			return err
		}
	}

	changed := false
	for _, event := range managedEvents {
		groups, keepGroup, err := processEvent(hooks[event], exePath, install)
		if err != nil {
			return err
		}
		cmd := hookCommand(exePath, configPath, event)
		if install {
			// 若该事件尚无本 Agent 的 hook，则新增一个 command 组。
			groups, keepGroup, err = ensureInstalled(groups, cmd, event)
			if err != nil {
				return err
			}
		}
		if keepGroup {
			changed = true
		}
		if len(groups) == 0 {
			delete(hooks, event)
		} else {
			hooks[event] = groups
		}
	}

	if !changed {
		return nil
	}
	if len(hooks) == 0 {
		delete(root, "hooks")
	} else {
		b, err := json.Marshal(hooks)
		if err != nil {
			return err
		}
		root["hooks"] = b
	}
	result, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	result = append(result, '\n')
	return writeSettingsAtomic(path, data, result)
}

// processEvent 在事件下移除本 Agent 注册的 handler，返回剩余组与是否有变化。
func processEvent(groups []json.RawMessage, exePath string, install bool) ([]json.RawMessage, bool, error) {
	out := make([]json.RawMessage, 0, len(groups))
	changed := false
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
			if isAxivowHookCommand(current, exePath) {
				if install {
					// 安装时若已存在，保留一个即可。
					kept = append(kept, h)
				} else {
					changed = true
				}
				continue
			}
			kept = append(kept, h)
		}
		if len(kept) == 0 {
			changed = true
			continue // 丢弃空组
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
	return out, changed, nil
}

// ensureInstalled 在安装时确保事件下存在本 Agent 的 command 组。
func ensureInstalled(groups []json.RawMessage, cmd, event string) ([]json.RawMessage, bool, error) {
	for _, g := range groups {
		var group map[string]json.RawMessage
		if err := json.Unmarshal(g, &group); err != nil {
			return nil, false, err
		}
		var handlers []json.RawMessage
		if raw, ok := group["hooks"]; ok {
			_ = json.Unmarshal(raw, &handlers)
		}
		for _, h := range handlers {
			var fields map[string]json.RawMessage
			_ = json.Unmarshal(h, &fields)
			var current string
			_ = json.Unmarshal(fields["command"], &current)
			if current == cmd {
				return groups, false, nil // 已安装，无变化
			}
		}
	}
	newGroup := map[string]any{"hooks": []map[string]string{{"type": "command", "command": cmd}}}
	if event == "PreToolUse" || event == "PostToolUse" {
		newGroup["matcher"] = "*"
	}
	b, err := json.Marshal(newGroup)
	if err != nil {
		return nil, false, err
	}
	return append(groups, b), true, nil
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// writeSettingsAtomic 写前备份，通过临时文件 + rename 原子写入。
func writeSettingsAtomic(path string, original, updated []byte) error {
	mode := os.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if _, err := os.Stat(path); err == nil {
		backup := path + ".axivow." + time.Now().UTC().Format("20060102T150405.000000000") + ".bak"
		if err := os.WriteFile(backup, original, mode); err != nil {
			return err
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".axivow-settings-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(mode); err != nil {
		return err
	}
	if _, err := tmp.Write(updated); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
