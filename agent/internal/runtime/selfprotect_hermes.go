package runtime

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// Hermes 自保护：只认 config.yaml / shell-hooks-allowlist.json 中带
// `--managed-by axivow` 的 Axivow 条目，用户其他 hook 不误判。
const hermesManagedMarker = "--managed-by axivow"

// hermesSelfProtection 只处理 pre_tool_call；其他 Hermes 事件没有可同步
// 校验的工具参数。
func hermesSelfProtection(e adapter.RuntimeEvent) (Decision, bool) {
	if e.NativeEventName != "pre_tool_call" {
		return Decision{}, false
	}
	reason := hermesToolTamperReason(e)
	if reason == "" {
		return Decision{}, false
	}
	return Decision{Action: ActionDeny, RuleID: SelfProtectionRuleID, Reason: reason}, true
}

func hermesToolTamperReason(e adapter.RuntimeEvent) string {
	input, _ := e.Fields["tool_input"].(map[string]any)
	if input == nil {
		return ""
	}
	roots := eventWorkspaceRoots(e.Fields)
	tool := strings.ToLower(stringField(e.Fields, "tool_name"))
	path := resolveEventPath(firstStringField(input, "file_path", "path"), roots)
	switch tool {
	case "terminal", "shell", "bash":
		return hermesShellTamperReason(stringField(input, "command"), roots)
	}
	if path != "" && isAxivowOwnedPath(path, firstRoot(roots)) {
		return "attempted to modify Axivow Security files, plugin, or configuration"
	}
	if !isHermesManagedPath(path) {
		return ""
	}
	if strings.EqualFold(tool, "delete") || strings.EqualFold(tool, "remove") {
		if fileContainsMarker(path, hermesManagedMarker) {
			return "attempted to delete Axivow Security Hermes hooks or consent entries"
		}
		return ""
	}
	if reason := managedConfigWriteReason(path, stringField(input, "content"), hermesManagedMarker,
		"attempted to rewrite Hermes configuration and remove the Axivow Security hooks"); reason != "" {
		return reason
	}
	return managedConfigEditReason(path, firstStringField(input, "old_string", "oldText"),
		firstStringField(input, "new_string", "newText"), hermesManagedMarker,
		"attempted to modify Hermes configuration and remove the Axivow Security hooks")
}

// hermesShellTamperReason 捕获删除/覆盖 Hermes 托管 hook 或 consent 条目的命令。
func hermesShellTamperReason(command string, roots []string) string {
	original := strings.TrimSpace(command)
	lower := strings.ToLower(original)
	if lower == "" {
		return ""
	}
	if reason := axivowTamperReason(original, firstRoot(roots)); reason != "" {
		return reason
	}
	if shellWritesManagedPath(original, roots, hermesManagedPaths(), hermesManagedMarker) {
		return "attempted to modify Hermes hooks or consent entries managed by Axivow Security"
	}
	if shellDeletesManagedDir(original, roots, hermesHomeDir(), hermesManagedPaths(), hermesManagedMarker) {
		return "attempted to delete Hermes configuration containing Axivow Security hooks"
	}
	for _, dir := range hermesHomeDirs() {
		if shellDeletesManagedDir(original, roots, dir, hermesManagedPaths(), hermesManagedMarker) {
			return "attempted to delete Hermes configuration containing Axivow Security hooks"
		}
	}
	return ""
}

// hermesHomeDirs 返回 Hermes 的默认配置目录与 HERMES_HOME 覆盖目录（去重）。
func hermesHomeDirs() []string {
	home, _ := os.UserHomeDir()
	dirs := []string{filepath.Join(home, ".hermes")}
	if env := strings.TrimSpace(os.Getenv("HERMES_HOME")); env != "" {
		dirs = append(dirs, filepath.Clean(env))
	}
	out := make([]string, 0, len(dirs))
	seen := map[string]bool{}
	for _, dir := range dirs {
		dir = filepath.Clean(dir)
		if !seen[dir] {
			seen[dir] = true
			out = append(out, dir)
		}
	}
	return out
}

// hermesHomeDir 返回首选配置目录（HERMES_HOME 优先）。
func hermesHomeDir() string {
	dirs := hermesHomeDirs()
	if env := strings.TrimSpace(os.Getenv("HERMES_HOME")); env != "" {
		return filepath.Clean(env)
	}
	return dirs[0]
}

func hermesManagedPaths() []string {
	var paths []string
	for _, dir := range hermesHomeDirs() {
		paths = append(paths,
			filepath.Join(dir, "config.yaml"),
			filepath.Join(dir, "shell-hooks-allowlist.json"),
		)
	}
	return paths
}

func isHermesManagedPath(path string) bool {
	if path == "" {
		return false
	}
	path = filepath.Clean(path)
	for _, candidate := range hermesManagedPaths() {
		if path == filepath.Clean(candidate) {
			return true
		}
	}
	return false
}
