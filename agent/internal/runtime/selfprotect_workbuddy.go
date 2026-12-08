package runtime

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// WorkBuddy 自保护：只保护 settings.json 中命令含 `AXIVOW_MANAGED_HOOK=1` 的
// Axivow handler；两个数据根（国内版/国际版）分开判断。
const workBuddyManagedMarker = "AXIVOW_MANAGED_HOOK=1"

// workBuddySelfProtection 只处理 PreToolUse。
func workBuddySelfProtection(e adapter.RuntimeEvent) (Decision, bool) {
	if e.NativeEventName != "PreToolUse" {
		return Decision{}, false
	}
	reason := workBuddyToolTamperReason(e)
	if reason == "" {
		return Decision{}, false
	}
	return Decision{Action: ActionDeny, RuleID: SelfProtectionRuleID, Reason: reason}, true
}

func workBuddyToolTamperReason(e adapter.RuntimeEvent) string {
	input, _ := e.Fields["tool_input"].(map[string]any)
	if input == nil {
		return ""
	}
	roots := eventWorkspaceRoots(e.Fields)
	tool := strings.ToLower(stringField(e.Fields, "tool_name"))
	path := resolveEventPath(firstStringField(input, "file_path", "path"), roots)
	switch tool {
	case "bash", "shell":
		return workBuddyShellTamperReason(stringField(input, "command"), roots)
	case "write":
		if path != "" && isAxivowOwnedPath(path, firstRoot(roots)) {
			return "attempted to write Axivow Security files, plugin, or configuration"
		}
		if isWorkBuddySettingsPath(path) {
			return managedConfigWriteReason(path, stringField(input, "content"), workBuddyManagedMarker,
				"attempted to rewrite WorkBuddy settings and remove the Axivow Security hook")
		}
	case "edit", "multiedit":
		if path != "" && isAxivowOwnedPath(path, firstRoot(roots)) {
			return "attempted to modify Axivow Security files, plugin, or configuration"
		}
		if isWorkBuddySettingsPath(path) {
			return managedConfigEditReason(path, firstStringField(input, "old_string", "oldText"),
				firstStringField(input, "new_string", "newText"), workBuddyManagedMarker,
				"attempted to modify WorkBuddy settings and remove the Axivow Security hook")
		}
	case "delete", "remove":
		if path != "" && isAxivowOwnedPath(path, firstRoot(roots)) {
			return "attempted to delete Axivow Security files, plugin, or configuration"
		}
		if isWorkBuddySettingsPath(path) && fileContainsMarker(path, workBuddyManagedMarker) {
			return "attempted to delete WorkBuddy settings containing the Axivow Security hook"
		}
	default:
		if path != "" && isAxivowOwnedPath(path, firstRoot(roots)) {
			return "attempted to modify Axivow Security files, plugin, or configuration"
		}
	}
	return ""
}

func workBuddyShellTamperReason(command string, roots []string) string {
	original := strings.TrimSpace(command)
	lower := strings.ToLower(original)
	if lower == "" {
		return ""
	}
	if reason := axivowTamperReason(original, firstRoot(roots)); reason != "" {
		return reason
	}
	paths := workBuddySettingsPaths()
	if shellWritesManagedPath(original, roots, paths, workBuddyManagedMarker) {
		return "attempted to modify WorkBuddy settings and remove the Axivow Security hook"
	}
	for _, path := range paths {
		if shellDeletesManagedDir(original, roots, filepath.Dir(path), []string{path}, workBuddyManagedMarker) {
			return "attempted to delete WorkBuddy configuration containing the Axivow Security hook"
		}
	}
	return ""
}

// workBuddySettingsPaths 返回两个发行版数据根下的 settings.json。
func workBuddySettingsPaths() []string {
	home, _ := os.UserHomeDir()
	return []string{
		filepath.Join(home, ".workbuddy", "settings.json"),
		filepath.Join(home, ".workbuddy-ai", "settings.json"),
	}
}

func isWorkBuddySettingsPath(path string) bool {
	if path == "" {
		return false
	}
	path = filepath.Clean(path)
	for _, candidate := range workBuddySettingsPaths() {
		if path == filepath.Clean(candidate) {
			return true
		}
	}
	return false
}
