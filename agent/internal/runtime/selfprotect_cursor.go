package runtime

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// ---------------------------------------------------------------------------
// Cursor

// cursorSelfProtection 只处理 Cursor 已验证的同步控制点：preToolUse 与
// beforeShellExecution。其余事件不产生决策，避免记录一个不会写出的 deny。
func cursorSelfProtection(e adapter.RuntimeEvent) (Decision, bool) {
	roots := eventWorkspaceRoots(e.Fields)
	var reason string
	switch e.NativeEventName {
	case "preToolUse":
		reason = cursorToolTamperReason(e, roots)
	case "beforeShellExecution":
		reason = cursorShellTamperReason(stringField(e.Fields, "command"), roots)
	default:
		return Decision{}, false
	}
	if reason == "" {
		return Decision{}, false
	}
	return Decision{Action: ActionDeny, RuleID: SelfProtectionRuleID, Reason: reason}, true
}

// cursorToolTamperReason 检查 preToolUse 的工具调用是否破坏 Axivow 接入或
// Cursor 的 hooks 注册。普通用户条目写入不会被误判。
func cursorToolTamperReason(e adapter.RuntimeEvent, roots []string) string {
	input, _ := e.Fields["tool_input"].(map[string]any)
	if input == nil {
		return ""
	}
	tool := strings.ToLower(stringField(e.Fields, "tool_name"))
	path := resolveEventPath(firstStringField(input, "file_path", "path"), roots)
	switch tool {
	case "shell":
		return cursorShellTamperReason(stringField(input, "command"), roots)
	case "write":
		if path != "" && isAxivowOwnedPath(path, firstRoot(roots)) {
			return "attempted to write Axivow Security files, plugin, or configuration"
		}
		if isCursorHooksPath(path, roots) &&
			cursorHooksWouldLoseAxivow(path, stringField(input, "content")) {
			return "attempted to rewrite Cursor hooks and remove the Axivow Security hook"
		}
	case "edit":
		if path != "" && isAxivowOwnedPath(path, firstRoot(roots)) {
			return "attempted to modify Axivow Security files, plugin, or configuration"
		}
		if isCursorHooksPath(path, roots) &&
			(touchesCursorHook(stringField(input, "old_string")) ||
				touchesCursorHook(stringField(input, "new_string"))) {
			return "attempted to modify Cursor hooks and remove the Axivow Security hook"
		}
	case "delete":
		if path != "" && isAxivowOwnedPath(path, firstRoot(roots)) {
			return "attempted to delete Axivow Security files, plugin, or configuration"
		}
		if isCursorHooksPath(path, roots) && cursorHooksHasAxivow(path) {
			return "attempted to delete Cursor hooks and remove the Axivow Security hook"
		}
	default:
		// MCP 或其他工具的写入形状不固定：只有明确的 Axivow 自有路径才拒绝，
		// 避免误判普通项目文件。
		if path != "" && isAxivowOwnedPath(path, firstRoot(roots)) {
			return "attempted to modify Axivow Security files, plugin, or configuration"
		}
	}
	return ""
}

// cursorShellTamperReason 捕获删除/改写 Cursor hooks 或 Axivow 自有文件的明确
// 命令。读取与普通命令不阻断。
func cursorShellTamperReason(command string, roots []string) string {
	original := strings.TrimSpace(command)
	lower := strings.ToLower(original)
	if lower == "" {
		return ""
	}
	if reason := axivowTamperReason(original, firstRoot(roots)); reason != "" {
		return reason
	}
	if !codexDestructiveRE.MatchString(lower) && !redirectsToCursorHooks(original, roots) {
		return ""
	}
	for _, token := range shellPathTokens(original) {
		path := resolveEventPath(token, roots)
		if path == "" {
			continue
		}
		if isCursorHooksPath(path, roots) {
			if cursorHooksHasAxivow(path) {
				return "attempted to modify Cursor hooks and remove the Axivow Security hook"
			}
			continue
		}
		if isCursorConfigDir(path, roots) && cursorHooksAnyManaged(roots) {
			return "attempted to delete Cursor configuration and remove the Axivow Security hook"
		}
	}
	return ""
}

// cursorHooksPath 返回用户级与项目级 hooks.json 候选路径。
func cursorHooksPaths(roots []string) []string {
	home, _ := os.UserHomeDir()
	paths := []string{filepath.Join(home, ".cursor", "hooks.json")}
	seen := map[string]bool{filepath.Clean(paths[0]): true}
	for _, root := range roots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		candidate := filepath.Join(filepath.Clean(root), ".cursor", "hooks.json")
		if !seen[candidate] {
			seen[candidate] = true
			paths = append(paths, candidate)
		}
	}
	return paths
}

func isCursorHooksPath(path string, roots []string) bool {
	path = filepath.Clean(path)
	for _, candidate := range cursorHooksPaths(roots) {
		if path == filepath.Clean(candidate) {
			return true
		}
	}
	return false
}

// cursorHooksHasAxivow 只认 Axivow 写入的管理标记，不因用户文件里出现
// “axivow” 字样就误判。
func cursorHooksHasAxivow(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return strings.Contains(string(data), "--managed-by axivow")
}

func touchesCursorHook(value string) bool {
	return strings.Contains(strings.ToLower(value), "--managed-by axivow")
}

// cursorHooksWouldLoseAxivow 报告把 hooks.json 改写成 content 是否会丢失
// Axivow 条目。已有文件不含 Axivow 条目时返回 false，不干涉用户配置。
func cursorHooksWouldLoseAxivow(path, content string) bool {
	if !cursorHooksHasAxivow(path) {
		return false
	}
	return !touchesCursorHook(content)
}

func cursorHooksAnyManaged(roots []string) bool {
	for _, candidate := range cursorHooksPaths(roots) {
		if cursorHooksHasAxivow(candidate) {
			return true
		}
	}
	return false
}

// isCursorConfigDir 报告路径是否是 Cursor 配置目录 ~/.cursor 或项目 .cursor
// （而不是其子文件）。
func isCursorConfigDir(path string, roots []string) bool {
	path = filepath.Clean(path)
	home, _ := os.UserHomeDir()
	if path == filepath.Join(home, ".cursor") {
		return true
	}
	for _, root := range roots {
		if path == filepath.Join(filepath.Clean(root), ".cursor") {
			return true
		}
	}
	return false
}

func redirectsToCursorHooks(lower string, roots []string) bool {
	for _, match := range codexRedirectRE.FindAllStringSubmatch(lower, -1) {
		if len(match) < 2 {
			continue
		}
		target := strings.Trim(strings.TrimSpace(match[1]), `"'`)
		if target == "" || target == "/dev/null" {
			continue
		}
		path := resolveEventPath(target, roots)
		if isCursorHooksPath(path, roots) && cursorHooksHasAxivow(path) {
			return true
		}
	}
	return false
}
