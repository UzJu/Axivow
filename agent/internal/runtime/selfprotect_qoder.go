package runtime

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// Qoder 自保护：只保护 settings.json 中命令含 `--managed-by axivow` 的 group，
// 用户其他 hook 不误判。
const qoderManagedMarker = "--managed-by axivow"

// qoderSelfProtection 只处理 PreToolUse；PermissionRequest/UserPromptSubmit
// 不携带可校验的工具路径。
func qoderSelfProtection(e adapter.RuntimeEvent) (Decision, bool) {
	if e.NativeEventName != "PreToolUse" {
		return Decision{}, false
	}
	reason := qoderToolTamperReason(e)
	if reason == "" {
		return Decision{}, false
	}
	return Decision{Action: ActionDeny, RuleID: SelfProtectionRuleID, Reason: reason}, true
}

func qoderToolTamperReason(e adapter.RuntimeEvent) string {
	input, _ := e.Fields["tool_input"].(map[string]any)
	if input == nil {
		return ""
	}
	roots := eventWorkspaceRoots(e.Fields)
	tool := strings.ToLower(stringField(e.Fields, "tool_name"))
	path := resolveEventPath(firstStringField(input, "file_path", "path"), roots)
	switch tool {
	case "bash", "shell":
		return qoderShellTamperReason(stringField(input, "command"), string(e.Product), roots)
	case "write":
		if path != "" && isAxivowOwnedPath(path, firstRoot(roots)) {
			return "attempted to write Axivow Security files, plugin, or configuration"
		}
		if isQoderSettingsPath(path, string(e.Product)) {
			return managedConfigWriteReason(path, stringField(input, "content"), qoderManagedMarker,
				"attempted to rewrite Qoder settings and remove the Axivow Security hook")
		}
	case "edit", "multiedit":
		if path != "" && isAxivowOwnedPath(path, firstRoot(roots)) {
			return "attempted to modify Axivow Security files, plugin, or configuration"
		}
		if isQoderSettingsPath(path, string(e.Product)) {
			return managedConfigEditReason(path, firstStringField(input, "old_string", "oldText"),
				firstStringField(input, "new_string", "newText"), qoderManagedMarker,
				"attempted to modify Qoder settings and remove the Axivow Security hook")
		}
	case "delete", "remove":
		if path != "" && isAxivowOwnedPath(path, firstRoot(roots)) {
			return "attempted to delete Axivow Security files, plugin, or configuration"
		}
		if isQoderSettingsPath(path, string(e.Product)) && fileContainsMarker(path, qoderManagedMarker) {
			return "attempted to delete Qoder settings containing the Axivow Security hook"
		}
	default:
		if path != "" && isAxivowOwnedPath(path, firstRoot(roots)) {
			return "attempted to modify Axivow Security files, plugin, or configuration"
		}
	}
	return ""
}

func qoderShellTamperReason(command, product string, roots []string) string {
	original := strings.TrimSpace(command)
	lower := strings.ToLower(original)
	if lower == "" {
		return ""
	}
	if reason := axivowTamperReason(original, firstRoot(roots)); reason != "" {
		return reason
	}
	settings := qoderSettingsPath(product)
	if shellWritesManagedPath(original, roots, []string{settings}, qoderManagedMarker) {
		return "attempted to modify Qoder settings and remove the Axivow Security hook"
	}
	if shellDeletesManagedDir(original, roots, filepath.Dir(settings), []string{settings}, qoderManagedMarker) {
		return "attempted to delete Qoder configuration containing the Axivow Security hook"
	}
	return ""
}

// qoderConfigDir 返回产品变体对应的配置目录。
func qoderConfigDir(product string) string {
	home, _ := os.UserHomeDir()
	if product == "qoder-cn" {
		return filepath.Join(home, ".qoder-cn")
	}
	return filepath.Join(home, ".qoder")
}

func qoderSettingsPath(product string) string {
	return filepath.Join(qoderConfigDir(product), "settings.json")
}

func isQoderSettingsPath(path, product string) bool {
	return path != "" && filepath.Clean(path) == filepath.Clean(qoderSettingsPath(product))
}
