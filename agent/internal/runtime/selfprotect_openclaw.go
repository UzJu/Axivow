package runtime

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// OpenClaw 自保护：只保护 openclaw.json 中带 `axivow-security` 的 Axivow
// 插件条目/allowlist/load path，以及 Axivow 自有插件目录。
const openClawManagedMarker = "axivow-security"

// openClawSelfProtection 只处理 before_tool_call。
func openClawSelfProtection(e adapter.RuntimeEvent) (Decision, bool) {
	if e.NativeEventName != "before_tool_call" {
		return Decision{}, false
	}
	reason := openClawToolTamperReason(e)
	if reason == "" {
		return Decision{}, false
	}
	return Decision{Action: ActionDeny, RuleID: SelfProtectionRuleID, Reason: reason}, true
}

func openClawToolTamperReason(e adapter.RuntimeEvent) string {
	input, _ := e.Fields["tool_input"].(map[string]any)
	if input == nil {
		return ""
	}
	roots := eventWorkspaceRoots(e.Fields)
	tool := strings.ToLower(stringField(e.Fields, "tool_name"))
	path := resolveEventPath(firstStringField(input, "file_path", "filePath", "path"), roots)
	switch tool {
	case "exec", "shell", "bash":
		return openClawShellTamperReason(stringField(input, "command"), roots)
	}
	if path != "" && isAxivowOwnedPath(path, firstRoot(roots)) {
		return "attempted to modify Axivow Security files, plugin, or configuration"
	}
	if path == "" && tool == "apply_patch" {
		// apply_patch 用补丁文本提交变更；只对明确指向 openclaw.json 且配置含
		// Axivow 插件条目的补丁拒绝。
		patch := firstStringField(input, "patch", "patchText", "input", "content")
		config := openClawConfigPath()
		if strings.Contains(strings.ToLower(patch), "openclaw.json") &&
			fileContainsMarker(config, openClawManagedMarker) {
			return "attempted to modify OpenClaw configuration and remove the Axivow Security plugin"
		}
		return ""
	}
	if path == "" || !isOpenClawConfigPath(path) {
		return ""
	}
	if strings.EqualFold(tool, "delete") || strings.EqualFold(tool, "remove") {
		if fileContainsMarker(path, openClawManagedMarker) {
			return "attempted to delete the Axivow Security OpenClaw plugin entry"
		}
		return ""
	}
	if reason := managedConfigWriteReason(path, stringField(input, "content"), openClawManagedMarker,
		"attempted to rewrite OpenClaw configuration and remove the Axivow Security plugin"); reason != "" {
		return reason
	}
	return managedConfigEditReason(path, firstStringField(input, "old_string", "oldText"),
		firstStringField(input, "new_string", "newText"), openClawManagedMarker,
		"attempted to modify OpenClaw configuration and remove the Axivow Security plugin")
}

// openClawShellTamperReason 捕获删除/覆盖 openclaw.json 或运行明确移除
// axivow-security 的 OpenClaw CLI 命令。
func openClawShellTamperReason(command string, roots []string) string {
	original := strings.TrimSpace(command)
	if original == "" {
		return ""
	}
	if reason := axivowTamperReason(original, firstRoot(roots)); reason != "" {
		return reason
	}
	if openClawCLIRemovesPlugin(original) {
		return "attempted to remove the Axivow Security OpenClaw plugin through its CLI"
	}
	configs := []string{openClawConfigPath()}
	if shellWritesManagedPath(original, roots, configs, openClawManagedMarker) {
		return "attempted to modify OpenClaw configuration and remove the Axivow Security plugin"
	}
	if shellDeletesManagedDir(original, roots, openClawHomeDir(), configs, openClawManagedMarker) {
		return "attempted to delete OpenClaw configuration containing the Axivow Security plugin"
	}
	return ""
}

// openClawCLIRemovesPlugin 只在真正的命令位置识别 OpenClaw 破坏性 CLI 动作，
// heredoc 正文、引号文本或 grep 参数里的同名字样不算。读取（config get /
// plugins list）不阻断。
func openClawCLIRemovesPlugin(command string) bool {
	for _, words := range shellSimpleCommands(command) {
		if filepath.Base(words[0]) != "openclaw" {
			continue
		}
		action, plugin := false, false
		for _, word := range words[1:] {
			switch word {
			case "remove", "uninstall", "unset", "disable", "delete", "purge":
				action = true
			}
			if strings.Contains(word, "axivow-security") {
				plugin = true
			}
		}
		if action && plugin {
			return true
		}
	}
	return false
}

// openClawHomeDir 解析 OpenClaw 状态目录。OPENCLAW_STATE_DIR 是 OpenClaw 自己
// 的第三方环境变量，只作为路径证据，不作为 Axivow 配置来源。
func openClawHomeDir() string {
	if env := strings.TrimSpace(os.Getenv("OPENCLAW_STATE_DIR")); env != "" {
		return filepath.Clean(env)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".openclaw")
}

func openClawConfigPath() string {
	if env := strings.TrimSpace(os.Getenv("OPENCLAW_CONFIG_PATH")); env != "" {
		return filepath.Clean(env)
	}
	return filepath.Join(openClawHomeDir(), "openclaw.json")
}

func isOpenClawConfigPath(path string) bool {
	return path != "" && filepath.Clean(path) == filepath.Clean(openClawConfigPath())
}
