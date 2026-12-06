package runtime

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// ---------------------------------------------------------------------------
// Kilo Code

// kiloCodeSelfProtection 只处理 tool.execute.before；其余事件不是同步控制点。
func kiloCodeSelfProtection(e adapter.RuntimeEvent) (Decision, bool) {
	if e.NativeEventName != "tool.execute.before" {
		return Decision{}, false
	}
	reason := kiloToolTamperReason(e)
	if reason == "" {
		return Decision{}, false
	}
	return Decision{Action: ActionDeny, RuleID: SelfProtectionRuleID, Reason: reason}, true
}

func kiloToolTamperReason(e adapter.RuntimeEvent) string {
	input, _ := e.Fields["tool_input"].(map[string]any)
	if input == nil {
		return ""
	}
	roots := eventWorkspaceRoots(e.Fields)
	tool := strings.ToLower(stringField(e.Fields, "tool_name"))
	path := resolveEventPath(firstStringField(input, "file_path", "filePath", "path"), roots)
	switch tool {
	case "bash":
		return kiloShellTamperReason(stringField(input, "command"), roots)
	case "write", "edit", "patch":
		if path != "" && isKiloPluginPath(path) {
			return "attempted to modify the Axivow Kilo Code plugin"
		}
		if path != "" && isAxivowOwnedPath(path, firstRoot(roots)) {
			return "attempted to modify Axivow Security files, plugin, or configuration"
		}
	default:
		if path != "" && (isKiloPluginPath(path) || isAxivowOwnedPath(path, firstRoot(roots))) {
			return "attempted to modify Axivow Security files, plugin, or configuration"
		}
	}
	return ""
}

// kiloShellTamperReason 只阻断删除/覆盖 Axivow 自有插件或服务，不干涉用户
// 插件与 Kilo 自身配置。
func kiloShellTamperReason(command string, roots []string) string {
	original := strings.TrimSpace(command)
	lower := strings.ToLower(original)
	if lower == "" {
		return ""
	}
	if reason := axivowTamperReason(original, firstRoot(roots)); reason != "" {
		return reason
	}
	if !codexDestructiveRE.MatchString(lower) && !hasRedirectToKiloPlugin(original) {
		return ""
	}
	if strings.Contains(lower, "axivow.js") &&
		(strings.Contains(lower, "kilo") || strings.Contains(lower, "/plugin/") || strings.Contains(lower, `\plugin\`)) {
		return "attempted to modify or remove the Axivow Kilo Code plugin"
	}
	for _, token := range shellPathTokens(original) {
		path := resolveEventPath(token, nil)
		if path == "" {
			continue
		}
		if isKiloPluginPath(path) {
			return "attempted to modify or remove the Axivow Kilo Code plugin"
		}
		if isKiloConfigDir(path) && kiloPluginInstalled() {
			return "attempted to delete Kilo configuration containing the Axivow plugin"
		}
	}
	return ""
}

func hasRedirectToKiloPlugin(lower string) bool {
	for _, match := range codexRedirectRE.FindAllStringSubmatch(lower, -1) {
		if len(match) < 2 {
			continue
		}
		target := strings.Trim(strings.TrimSpace(match[1]), `"'`)
		if target == "" || target == "/dev/null" {
			continue
		}
		if isKiloPluginPath(resolveEventPath(target, nil)) {
			return true
		}
	}
	return false
}

// isKiloPluginPath 识别 Axivow 自有插件：默认全局路径，或任意 plugin/plugins
// 目录下的 axivow.js（覆盖显式 plugin_dir）。其他 Kilo 用户插件不匹配。
func isKiloPluginPath(path string) bool {
	path = filepath.Clean(path)
	home, _ := os.UserHomeDir()
	candidates := []string{filepath.Join(home, ".config", "kilo", "plugin", "axivow.js")}
	if dir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(dir) != "" {
		candidates = append(candidates, filepath.Join(dir, "kilo", "plugin", "axivow.js"))
	}
	for _, candidate := range candidates {
		if path == filepath.Clean(candidate) {
			return true
		}
	}
	parent := filepath.Base(filepath.Dir(path))
	return filepath.Base(path) == "axivow.js" && (parent == "plugin" || parent == "plugins")
}

func isKiloConfigDir(path string) bool {
	home, _ := os.UserHomeDir()
	return filepath.Clean(path) == filepath.Join(home, ".config", "kilo")
}

func kiloPluginInstalled() bool {
	home, _ := os.UserHomeDir()
	info, err := os.Stat(filepath.Join(home, ".config", "kilo", "plugin", "axivow.js"))
	return err == nil && !info.IsDir()
}
