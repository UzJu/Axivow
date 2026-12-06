package runtime

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// ---------------------------------------------------------------------------
// Cline

// clineSelfProtection 只处理 PreToolUse；Cline 的其他同步事件不携带工具
// 路径/命令，无法据此判断篡改。
func clineSelfProtection(e adapter.RuntimeEvent) (Decision, bool) {
	if e.NativeEventName != "PreToolUse" {
		return Decision{}, false
	}
	reason := clineToolTamperReason(e)
	if reason == "" {
		return Decision{}, false
	}
	return Decision{Action: ActionDeny, RuleID: SelfProtectionRuleID, Reason: reason}, true
}

func clineToolTamperReason(e adapter.RuntimeEvent) string {
	input, _ := e.Fields["tool_input"].(map[string]any)
	if input == nil {
		return ""
	}
	roots := eventWorkspaceRoots(e.Fields)
	tool := strings.ToLower(stringField(e.Fields, "tool_name"))
	path := resolveEventPath(firstStringField(input, "file_path", "path"), roots)
	switch tool {
	case "execute_command":
		return clineShellTamperReason(stringField(input, "command"), roots)
	case "write_to_file", "write":
		if path == "" {
			return ""
		}
		if isAxivowOwnedPath(path, firstRoot(roots)) {
			return "attempted to write Axivow Security files, plugin, or configuration"
		}
		if isClineHooksPath(path, roots) && clineHookFileManaged(path) {
			return "attempted to modify an Axivow-managed Cline hook script"
		}
	case "replace_in_file", "edit", "insert_content":
		if path == "" {
			return ""
		}
		if isAxivowOwnedPath(path, firstRoot(roots)) {
			return "attempted to modify Axivow Security files, plugin, or configuration"
		}
		if isClineHooksPath(path, roots) && clineHookFileManaged(path) {
			return "attempted to modify an Axivow-managed Cline hook script"
		}
	default:
		if path == "" {
			return ""
		}
		if isAxivowOwnedPath(path, firstRoot(roots)) {
			return "attempted to modify Axivow Security files, plugin, or configuration"
		}
		if isClineHooksPath(path, roots) && clineHookFileManaged(path) {
			return "attempted to modify an Axivow-managed Cline hook script"
		}
	}
	return ""
}

// clineShellTamperReason 检查删除/改写 Cline Hook 目录或 Axivow 状态文件的
// 命令。目录中没有任何 Axivow 托管脚本时不阻断。
func clineShellTamperReason(command string, roots []string) string {
	original := strings.TrimSpace(command)
	lower := strings.ToLower(original)
	if lower == "" {
		return ""
	}
	if reason := axivowTamperReason(original, firstRoot(roots)); reason != "" {
		return reason
	}
	if !codexDestructiveRE.MatchString(lower) && !redirectsToClineHook(original, roots) {
		return ""
	}
	for _, token := range shellPathTokens(original) {
		path := resolveEventPath(token, roots)
		if path == "" {
			continue
		}
		if filepath.Base(path) == "cline-integration.json" {
			return "attempted to modify Axivow Security Cline integration state"
		}
		if isClineHooksDir(path, roots) {
			if clineDirHasManagedHook(path) {
				return "attempted to delete Axivow-managed Cline hook scripts"
			}
			continue
		}
		if isClineHooksPath(path, roots) && clineHookFileManaged(path) {
			return "attempted to modify an Axivow-managed Cline hook script"
		}
	}
	return ""
}

func redirectsToClineHook(lower string, roots []string) bool {
	for _, match := range codexRedirectRE.FindAllStringSubmatch(lower, -1) {
		if len(match) < 2 {
			continue
		}
		target := strings.Trim(strings.TrimSpace(match[1]), `"'`)
		if target == "" || target == "/dev/null" {
			continue
		}
		path := resolveEventPath(target, roots)
		if isClineHooksPath(path, roots) && clineHookFileManaged(path) {
			return true
		}
	}
	return false
}

// clineGlobalHooksDir 返回全局 Hook 目录。Documents 无法确定时返回空，调用方
// 视为无法确认。
func clineGlobalHooksDir() string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	documents := filepath.Join(home, "Documents")
	if goruntime.GOOS == "windows" {
		// Windows 的 Documents 可能被重定向到 OneDrive；两者都不存在时无法
		// 确认全局 Hook 目录，返回空而不是猜测。
		if !dirExists(documents) {
			documents = filepath.Join(home, "OneDrive", "Documents")
			if !dirExists(documents) {
				return ""
			}
		}
	}
	return filepath.Join(documents, "Cline", "Hooks")
}

// dirExists 报告路径是否为已存在的目录。
func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func clineHooksDirs(roots []string) []string {
	var dirs []string
	if global := clineGlobalHooksDir(); global != "" {
		dirs = append(dirs, global)
	}
	for _, root := range roots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		dirs = append(dirs, filepath.Join(filepath.Clean(root), ".clinerules", "hooks"))
	}
	return dirs
}

func isClineHooksDir(path string, roots []string) bool {
	path = filepath.Clean(path)
	for _, dir := range clineHooksDirs(roots) {
		if path == filepath.Clean(dir) {
			return true
		}
	}
	return false
}

func isClineHooksPath(path string, roots []string) bool {
	path = filepath.Clean(path)
	for _, dir := range clineHooksDirs(roots) {
		dir = filepath.Clean(dir)
		if path == dir || strings.HasPrefix(path, dir+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// clineHookFileManaged 只认第 2 行的精确所有权标记。
func clineHookFileManaged(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	return len(lines) >= 2 && lines[1] == "# axivow-managed-hook: cline/v1"
}

// clineDirHasManagedHook 在目录中查找 Axivow 托管脚本；无法读取时返回 false。
func clineDirHasManagedHook(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if clineHookFileManaged(filepath.Join(dir, entry.Name())) {
			return true
		}
	}
	return false
}
