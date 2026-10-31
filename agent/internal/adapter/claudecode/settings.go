// Package claudecode 的 Settings 安装器。
//
// 所有权识别基于命令中的稳定 marker `AXIVOW_MANAGED_HOOK=1`，不依赖可执行文件路径：
// 版本槽位切换或配置路径变化时，安装器会原地更新已有 Hook，卸载器仍能识别并删除，
// 不会产生重复 Hook。写入前备份，临时文件 + rename 原子替换，并以锁文件串行化
// 与用户/其他插件的并发修改。
package claudecode

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// ManagedHookMarker identifies Axivow-owned hook commands across upgrades.
const ManagedHookMarker = "AXIVOW_MANAGED_HOOK=1"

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

// HooksDisabledError reports that the platform or an enterprise managed
// setting forbids hooks; the caller must surface this as unsupported.
type HooksDisabledError struct {
	Reason string
}

func (e *HooksDisabledError) Error() string { return e.Reason }

// hookCommand builds the registered command, carrying the ownership marker.
func hookCommand(exePath, configPath, event string) string {
	if runtime.GOOS == "windows" {
		return "set \"" + ManagedHookMarker + "\" && " + windowsQuote(exePath) +
			" hook --config " + windowsQuote(configPath) +
			" --agent claude-code --event " + event
	}
	return ManagedHookMarker + " " + shellQuote(exePath) +
		" hook --config " + shellQuote(configPath) +
		" --agent claude-code --event " + event
}

// isAxivowHookCommand identifies Axivow-owned commands by the stable marker,
// independent of the executable or config path.
func isAxivowHookCommand(command string) bool {
	return strings.Contains(command, ManagedHookMarker) && strings.Contains(command, " hook ")
}

// Install merges Axivow hooks into the settings file. It fails with
// *HooksDisabledError when hooks are disabled by settings or managed policy.
func Install(settingsPath, exePath, configPath string) error {
	if err := ensureHooksAllowed(settingsPath); err != nil {
		return err
	}
	return manageHooks(settingsPath, exePath, configPath, true)
}

// Uninstall removes only Axivow-owned hooks and the backups it created.
func Uninstall(settingsPath, exePath, configPath string) error {
	if err := manageHooks(settingsPath, exePath, configPath, false); err != nil {
		return err
	}
	removeOwnBackups(settingsPath)
	return nil
}

// managedSettingsPaths returns the platform managed-settings locations.
func managedSettingsPaths() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"/Library/Application Support/ClaudeCode/managed-settings.json"}
	case "windows":
		return []string{`C:\ProgramData\ClaudeCode\managed-settings.json`}
	default:
		return []string{"/etc/claude-code/managed-settings.json"}
	}
}

// ensureHooksAllowed reports an unsupported capability when hooks are disabled
// by the user's settings or an enterprise managed policy.
func ensureHooksAllowed(settingsPath string) error {
	for _, path := range append(managedSettingsPaths(), settingsPath) {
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
			return &HooksDisabledError{Reason: fmt.Sprintf("Hook 已禁用（%s 中 disableAllHooks=true）", path)}
		}
	}
	return nil
}

func manageHooks(path, exePath, configPath string, install bool) error {
	unlock, err := acquireLock(path + ".axivow.lock")
	if err != nil {
		return err
	}
	defer unlock()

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
		cmd := hookCommand(exePath, configPath, event)
		groups, eventChanged, err := reconcileEvent(hooks[event], cmd, event, install)
		if err != nil {
			return err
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

// reconcileEvent makes the event's managed hooks match exactly one command:
// existing Axivow handlers are updated in place (upgrade/config change),
// duplicates are removed, and uninstall drops them entirely. Other handlers
// and groups are preserved untouched.
func reconcileEvent(groups []json.RawMessage, want string, event string, install bool) ([]json.RawMessage, bool, error) {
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
				if current != want {
					fields["command"] = mustJSON(want)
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
		newGroup := map[string]any{"hooks": []map[string]string{{"type": "command", "command": want}}}
		if event == "PreToolUse" || event == "PostToolUse" {
			newGroup["matcher"] = "*"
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

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func windowsQuote(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// acquireLock serializes settings writes against user/plugin edits.
func acquireLock(path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	for i := 0; i < 40; i++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_ = f.Close()
			return func() { _ = os.Remove(path) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil, errors.New("等待设置文件锁超时")
}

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
		tmp.Close()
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

// removeOwnBackups deletes only the backups this installer created.
func removeOwnBackups(settingsPath string) {
	matches, _ := filepath.Glob(settingsPath + ".axivow.*.bak")
	for _, m := range matches {
		_ = os.Remove(m)
	}
}
