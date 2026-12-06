// Package claudecode 的 Settings 安装器。
//
// 所有权识别基于命令中的稳定 marker，不依赖可执行文件路径：Unix 使用
// `AXIVOW_MANAGED_HOOK=1`，Windows 使用 `--managed-by axivow`（纯参数命令，
// 兼容 Git Bash / PowerShell / cmd.exe）。版本槽位切换或配置路径变化时，
// 安装器会原地更新已有 Hook，卸载器仍能识别并删除，不会产生重复 Hook。
// 写入前备份，临时文件 + rename 原子替换，并以锁文件串行化与用户/其他插件
// 的并发修改。
package claudecode

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter/hookcmd"
	"github.com/UzJu/Axivow/agent/internal/adapter/installfile"
)

// ManagedHookMarker identifies Axivow-owned hook commands across upgrades.
const ManagedHookMarker = "AXIVOW_MANAGED_HOOK=1"

// fileChangedMatcher lists the literal filenames Claude Code's FileChanged
// matcher supports. FileChanged only accepts literal names separated by `|`
// (not regexes); an omitted matcher would never receive these changes.
const fileChangedMatcher = "settings.json|settings.local.json|.mcp.json|CLAUDE.md"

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
		return windowsHookCommand(exePath, configPath, event)
	}
	return ManagedHookMarker + " " + hookcmd.ShellQuote(exePath) +
		" hook --config " + hookcmd.ShellQuote(configPath) +
		" --agent claude-code --event " + event
}

// windowsHookCommand 不依赖 cmd.exe 语法。Claude Code 在 Windows 上以
// shell 形式执行 Hook：有 Git Bash 时走 bash，没有时走 PowerShell 5.1。
// 旧的 `set "AXIVOW_MANAGED_HOOK=1" && ...` 在 PowerShell 5.1 会因 `&&`
// 直接报解析错误；但只去掉 cmd 语法仍不够——以引号包裹的可执行文件路径
// 开头在 PowerShell 中同样不是合法命令（「表达式或语句中包含意外的标记」）。
// 两种 shell 没有共同形式：PowerShell 必须用调用运算符 `&` 前缀，而 bash
// 会把行首 `&` 当作后台运算符。因此按本机是否安装 Git Bash 选择命令形式。
func windowsHookCommand(exePath, configPath, event string) string {
	command := hookcmd.WindowsQuote(exePath) +
		" hook --config " + hookcmd.WindowsQuote(configPath) +
		" --agent claude-code --event " + event +
		" --managed-by axivow"
	if !gitBashInstalled() {
		return "& " + command
	}
	return command
}

// gitBashPaths 是 Git for Windows 的默认安装位置。Claude Code 还支持
// CLAUDE_CODE_GIT_BASH_PATH 自定义路径，但安装器运行在其他用户的进程外，
// 看不到目标用户的环境变量，只能按默认位置判断。
var gitBashPaths = []string{
	`C:\Program Files\Git\bin\bash.exe`,
	`C:\Program Files (x86)\Git\bin\bash.exe`,
}

func gitBashInstalled() bool {
	for _, path := range gitBashPaths {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return true
		}
	}
	return false
}

// isAxivowHookCommand identifies Axivow-owned commands by the stable marker,
// independent of the executable or config path. The legacy env-var marker is
// still recognized so existing installs can be upgraded in place.
func isAxivowHookCommand(command string) bool {
	if !strings.Contains(command, " hook ") {
		return false
	}
	return strings.Contains(command, ManagedHookMarker) ||
		strings.Contains(command, "--managed-by axivow")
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
	installfile.RemoveOwnedBackups(settingsPath)
	return nil
}

// managedSettingsPaths returns the platform managed-settings locations.
// Windows now reads C:\Program Files\ClaudeCode (the legacy ProgramData path
// is no longer read by Claude Code). The legacy path is kept only as a
// conservative fallback so an old enterprise policy still prevents Axivow from
// claiming hooks work; it is checked after the current location.
func managedSettingsPaths() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"/Library/Application Support/ClaudeCode/managed-settings.json"}
	case "windows":
		return []string{
			`C:\Program Files\ClaudeCode\managed-settings.json`,
			`C:\ProgramData\ClaudeCode\managed-settings.json`, // legacy fallback
		}
	default:
		return []string{"/etc/claude-code/managed-settings.json"}
	}
}

// hookPolicyBlockReason reports whether disableAllHooks or
// allowManagedHooksOnly is enabled in the managed policy or the user settings
// files. allowManagedHooksOnly blocks user/project/local hooks, so Axivow must
// not claim hooks are usable when any inspected layer enables it.
func hookPolicyBlockReason(settingsPath string) (string, bool) {
	paths := append([]string{}, managedSettingsPaths()...)
	if settingsPath != "" {
		paths = append(paths, settingsPath)
		// settings.local.json sits above settings.json and can also carry the
		// lock; project-level files are not known at install time.
		local := filepath.Join(filepath.Dir(settingsPath), "settings.local.json")
		if local != settingsPath {
			paths = append(paths, local)
		}
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var root struct {
			DisableAllHooks       *bool `json:"disableAllHooks"`
			AllowManagedHooksOnly *bool `json:"allowManagedHooksOnly"`
		}
		if json.Unmarshal(data, &root) != nil {
			continue
		}
		if root.DisableAllHooks != nil && *root.DisableAllHooks {
			return fmt.Sprintf("Hook 已禁用（%s 中 disableAllHooks=true）", path), true
		}
		if root.AllowManagedHooksOnly != nil && *root.AllowManagedHooksOnly {
			return fmt.Sprintf("只允许托管 Hook（%s 中 allowManagedHooksOnly=true）", path), true
		}
	}
	return "", false
}

// ensureHooksAllowed reports an unsupported capability when hooks are disabled
// by the user's settings or an enterprise managed policy.
func ensureHooksAllowed(settingsPath string) error {
	if reason, blocked := hookPolicyBlockReason(settingsPath); blocked {
		return &HooksDisabledError{Reason: reason}
	}
	return nil
}

// isAxivowCommand recognizes an Axivow-managed command for capability
// reporting. Install/uninstall ownership still requires the stable marker; the
// looser executable-name check only prevents claiming an uninstalled hook.
func isAxivowCommand(command string) bool {
	return isAxivowHookCommand(command) || strings.Contains(strings.ToLower(command), "axivow-agent")
}

// installedHookEvents returns the events that currently have an
// Axivow-managed handler in the settings file.
func installedHookEvents(settingsPath string) map[string]bool {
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
				if isAxivowCommand(handler.Command) {
					installed[event] = true
				}
			}
		}
	}
	return installed
}

// HooksNeedInstall reports whether the settings file is missing any managed
// hook command, or holds a stale command/path after an upgrade or config move.
// It is read-only and returns true on any parse or read error so callers fall
// back to the idempotent Install instead of assuming the integration is intact.
func HooksNeedInstall(settingsPath, exePath, configPath string) bool {
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		return true
	}
	var root struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if json.Unmarshal(data, &root) != nil {
		return true
	}
	for _, event := range managedEvents {
		want := hookCommand(exePath, configPath, event)
		found := false
		for _, group := range root.Hooks[event] {
			if event == "FileChanged" && group.Matcher != fileChangedMatcher {
				continue
			}
			for _, handler := range group.Hooks {
				if handler.Command == want {
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if !found {
			return true
		}
	}
	return false
}

func manageHooks(path, exePath, configPath string, install bool) error {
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
		for _, event := range managedEvents {
			cmd := hookCommand(exePath, configPath, event)
			groups, eventChanged, err := reconcileEvent(hooks[event], cmd, event, install)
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
// existing Axivow handlers are updated in place (upgrade/config change),
// duplicates are removed, and uninstall drops them entirely. Other handlers
// and groups are preserved untouched.
func reconcileEvent(groups []json.RawMessage, want string, event string, install bool) ([]json.RawMessage, bool, error) {
	if event == "FileChanged" {
		// FileChanged needs a literal filename matcher; rebuilding the group
		// avoids leaving an old no-matcher handler that would never fire.
		return reconcileMatchedEvent(groups, want, fileChangedMatcher, install)
	}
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

// reconcileMatchedEvent rebuilds a single Axivow group with the required
// literal matcher while preserving every non-Axivow handler and group. It
// reuses an already-correct group so repeat installs stay idempotent.
func reconcileMatchedEvent(groups []json.RawMessage, want, matcher string, install bool) ([]json.RawMessage, bool, error) {
	out := make([]json.RawMessage, 0, len(groups)+1)
	changed := false
	reused := false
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
		if install && !reused && len(handlers) == 1 {
			var groupMatcher string
			if raw, ok := group["matcher"]; ok {
				_ = json.Unmarshal(raw, &groupMatcher)
			}
			var fields map[string]json.RawMessage
			var current string
			if groupMatcher == matcher && json.Unmarshal(handlers[0], &fields) == nil {
				_ = json.Unmarshal(fields["command"], &current)
			}
			if current == want && isAxivowHookCommand(current) {
				out = append(out, groupRaw)
				reused = true
				continue
			}
		}

		kept := make([]json.RawMessage, 0, len(handlers))
		removed := false
		for _, h := range handlers {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(h, &fields); err != nil {
				return nil, false, err
			}
			var current string
			_ = json.Unmarshal(fields["command"], &current)
			if isAxivowHookCommand(current) {
				removed = true
				continue
			}
			kept = append(kept, h)
		}
		if removed {
			changed = true
		}
		if len(kept) == 0 {
			continue
		}
		if len(kept) == len(handlers) {
			out = append(out, groupRaw)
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

	if install && !reused {
		b, err := json.Marshal(map[string]any{
			"matcher": matcher,
			"hooks":   []map[string]string{{"type": "command", "command": want}},
		})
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
