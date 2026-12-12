package runtime

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// SelfProtectionRuleID is the always-on rule that stops an AI Agent from
// removing Axivow's own hooks, plugin, service or policy cache. It does not
// depend on the downloaded policy mode: an attacker must not be able to turn
// protection off by first rewriting the policy to observe.
const SelfProtectionRuleID = "self-protection"

// SelfProtectionDecision evaluates tampering attempts that are visible in the
// tool call itself. It is always on, independent of the downloaded policy mode,
// and is scoped per product: Claude Code keeps the settings/plugin/service
// protection from M1; Codex protects its own hooks/configuration files; Cursor,
// Kilo Code and Cline protect their Axivow-managed hooks/plugins/state files.
// Products without a verified mapping return false instead of guessing at their
// config paths.
func SelfProtectionDecision(e adapter.RuntimeEvent) (Decision, bool) {
	decision, hit := selfProtectionDecision(e)
	if !hit {
		return Decision{}, false
	}
	if decision.Action == ActionDeny {
		decision.Reason += selfProtectionGuidance
	}
	return decision, true
}

// selfProtectionGuidance lets the person or AI assistant behind a blocked
// command identify the product and find a deliberate way to inspect or remove
// it, instead of treating the denial as an unexplained obstacle.
const selfProtectionGuidance = "; Axivow is the installed endpoint security agent - read-only inspection is allowed. Run 'axivow-agent about' for identity, data handling and uninstall guidance."

func selfProtectionDecision(e adapter.RuntimeEvent) (Decision, bool) {
	switch string(e.Product) {
	case "claude-code":
		return claudeCodeSelfProtection(e)
	case "codex":
		return codexSelfProtection(e)
	case "cursor":
		return cursorSelfProtection(e)
	case "kilocode":
		return kiloCodeSelfProtection(e)
	case "cline":
		return clineSelfProtection(e)
	case "hermes":
		return hermesSelfProtection(e)
	case "openclaw":
		return openClawSelfProtection(e)
	case "qoder", "qoder-cn":
		return qoderSelfProtection(e)
	case "workbuddy":
		return workBuddySelfProtection(e)
	case "deepseek-harness":
		return deepseekHarnessSelfProtection(e)
	case "antigravity":
		return antigravitySelfProtection(e)
	default:
		return Decision{}, false
	}
}

// antigravitySelfProtection protects the installed Antigravity hook config
// from write/shell tampering on the verified synchronous tool gate.
func antigravitySelfProtection(e adapter.RuntimeEvent) (Decision, bool) {
	if e.NativeEventName == "PreToolUse" && stringField(e.Fields, "tool_name") == "run_command" {
		args, _ := e.Fields["tool_input"].(map[string]any)
		command := strings.ToLower(stringField(args, "CommandLine"))
		reason := axivowTamperReason(command, stringField(e.Fields, "cwd"))
		if reason == "" && strings.Contains(strings.ReplaceAll(command, "\\", "/"), ".gemini/config/hooks.json") {
			for _, verb := range []string{"rm ", "remove-item", "del ", "mv ", "move-item", "sed -i", ">", "set-content", "tee "} {
				if strings.Contains(command, verb) {
					reason = "attempted to modify the Antigravity hooks configuration"
					break
				}
			}
		}
		if reason != "" {
			return Decision{Action: ActionDeny, RuleID: SelfProtectionRuleID, Reason: reason}, true
		}
	}
	return Decision{}, false
}

// deepseekHarnessSelfProtection only uses the verified synchronous tool gate.
// It protects Axivow-owned state and the installed bundle from write/edit/shell
// tampering; it never blocks reads or unrelated .dsh configuration.
func deepseekHarnessSelfProtection(e adapter.RuntimeEvent) (Decision, bool) {
	// ruleexec 传入的是原生事件；DSH 的工具门禁名是 tools/pre-execute。
	// PreToolUse 仅用于直接调用/测试中的 canonical 视图。
	switch e.NativeEventName {
	case "tools/pre-execute", "PreToolUse":
	default:
		return Decision{}, false
	}
	if reason := preToolSelfProtection(e); reason != "" {
		return Decision{Action: ActionDeny, RuleID: SelfProtectionRuleID, Reason: reason}, true
	}
	return Decision{}, false
}

// claudeCodeSelfProtection is the M1 Claude Code mapping.
func claudeCodeSelfProtection(e adapter.RuntimeEvent) (Decision, bool) {
	switch e.NativeEventName {
	case "PreToolUse", "PreSkillShellCommand":
		if reason := preToolSelfProtection(e); reason != "" {
			return claudeCodeTamperDecision(reason), true
		}
	case "ConfigChange":
		if isAxivowOwnedPath(stringField(e.Fields, "file_path"), stringField(e.Fields, "cwd")) {
			return Decision{
				Action: ActionDeny,
				RuleID: SelfProtectionRuleID,
				Reason: "attempted to modify Axivow Security service, plugin, or configuration",
			}, true
		}
	}
	return Decision{}, false
}

// claudeCodeTamperDecision decides how a tamper hit is executed. Removing
// Axivow's own files, plugin or service is denied. The user's Claude Code
// settings file is only recorded: the probe re-installs its hook on the ensure
// interval, and ordinary settings work (permissions, model, other hooks) must
// not be blocked. The recorded decision keeps rule_id self-protection with
// would_action=deny, so it is stored as would_block and still raises a
// self-protection alert without stopping the tool call.
func claudeCodeTamperDecision(reason string) Decision {
	if claudeSettingsReason(reason) {
		return Decision{Action: ActionAllow, WouldAction: ActionDeny, RuleID: SelfProtectionRuleID, Reason: reason}
	}
	return Decision{Action: ActionDeny, RuleID: SelfProtectionRuleID, Reason: reason}
}

// claudeSettingsReason reports whether a tamper reason targets the user's
// Claude Code settings file rather than Axivow-owned files or the plugin.
func claudeSettingsReason(reason string) bool {
	switch reason {
	case claudeSettingsTamperReason, claudeSettingsRewriteReason, claudeHookEditReason:
		return true
	}
	return false
}

// Codex 破坏性命令与重定向目标。只把明确的写入/删除/卸载动作当作篡改：
// 读取 config.toml 或 grep 补丁文本不阻断。
var (
	codexDestructiveRE = regexp.MustCompile(`(?i)\b(?:rm|rmdir|mv|unlink|truncate|chmod|chown|tee|dd)\b|\bsed\s+-i|\bperl\s+-pi`)
	codexRedirectRE    = regexp.MustCompile(`(?:^|[^0-9&])>{1,2}\s*("[^"]*"|'[^']*'|[^\s;&|]+)`)
	// apply_patch 变更头：*** Update File: path / *** Add File / *** Delete File。
	applyPatchFileRE = regexp.MustCompile(`(?mi)^\*\*\*\s+(?:Update|Add|Delete)\s+File:\s*"?([^"\n]+)"?`)
	// apply_patch 移动目标：*** Move to: path。
	applyPatchMoveRE = regexp.MustCompile(`(?mi)^\*\*\*\s+Move\s+to:\s*"?([^"\n]+)"?`)
)

// codexSelfProtection 只处理 Codex 已验证的同步控制点 PreToolUse。Codex 没有
// ConfigChange 事件，其他观察事件不产生决策。
func codexSelfProtection(e adapter.RuntimeEvent) (Decision, bool) {
	if e.NativeEventName != "PreToolUse" {
		return Decision{}, false
	}
	reason := codexToolTamperReason(e)
	if reason == "" {
		return Decision{}, false
	}
	return Decision{Action: ActionDeny, RuleID: SelfProtectionRuleID, Reason: reason}, true
}

func codexToolTamperReason(e adapter.RuntimeEvent) string {
	input, _ := e.Fields["tool_input"].(map[string]any)
	if input == nil {
		return ""
	}
	cwd := stringField(e.Fields, "cwd")
	switch strings.ToLower(stringField(e.Fields, "tool_name")) {
	case "bash":
		return codexBashTamperReason(stringField(input, "command"), cwd)
	case "apply_patch":
		// Codex 契约把补丁文本放在 command；不同版本可能用 patch/input。
		return applyPatchTamperReason(firstStringField(input, "command", "patch", "input"), cwd)
	default:
		// MCP 或其他工具的 file_path 形状不固定，只对明确的 Codex/Axivow 自有
		// 路径拒绝，避免误判普通项目文件。
		if path := stringField(input, "file_path"); path != "" && isCodexProtectedPath(path, cwd) {
			return "attempted to modify Codex configuration or Axivow-managed Codex files"
		}
	}
	return ""
}

// codexBashTamperReason 捕获删除/改写 Codex 接入文件与运行 codex uninstall
// 的明确命令。普通读取（cat/grep/sed -n）不阻断。
func codexBashTamperReason(command, cwd string) string {
	lower := strings.ToLower(strings.TrimSpace(command))
	if lower == "" {
		return ""
	}
	if codexUninstallCommand(command) {
		return "attempted to uninstall Codex through its CLI"
	}
	if reason := axivowTamperReason(command, cwd); reason != "" {
		return reason
	}
	if !codexDestructiveRE.MatchString(lower) && !redirectsToCodexConfig(lower) {
		return ""
	}
	if mentionsCodexConfigTarget(lower) {
		return "attempted to modify or remove Codex hooks or configuration"
	}
	return ""
}

// codexUninstallCommand 只在真正的命令位置识别 codex uninstall/purge；
// heredoc 正文、引号文本或 grep 参数里的同名字样不算。
func codexUninstallCommand(command string) bool {
	for _, words := range shellSimpleCommands(command) {
		if filepath.Base(words[0]) != "codex" {
			continue
		}
		for _, word := range words[1:] {
			if word == "uninstall" || word == "purge" {
				return true
			}
		}
	}
	return false
}

// redirectsToCodexConfig 判断写重定向的目标是否是 Codex 配置路径。这样
// `cat ~/.codex/config.toml 2>/dev/null` 这类读取不会因为重定向符被误判。
func redirectsToCodexConfig(lower string) bool {
	for _, match := range codexRedirectRE.FindAllStringSubmatch(lower, -1) {
		if len(match) < 2 {
			continue
		}
		target := strings.Trim(strings.TrimSpace(match[1]), `"'`)
		if target == "" || target == "/dev/null" || target == "&1" || target == "&2" {
			continue
		}
		if mentionsCodexConfigTarget(target) {
			return true
		}
	}
	return false
}

// mentionsCodexConfigTarget 只把明确的 Codex 配置目标当作命中：
// .codex 目录、AGENTS.md，或同时提到 codex 的 hooks.json/config.toml。
func mentionsCodexConfigTarget(value string) bool {
	value = strings.ToLower(value)
	if strings.Contains(value, ".codex") || strings.Contains(value, "codex_home") || strings.Contains(value, "agents.md") {
		return true
	}
	return strings.Contains(value, "codex") &&
		(strings.Contains(value, "hooks.json") || strings.Contains(value, "config.toml"))
}

// applyPatchTamperReason 检查 apply_patch 补丁头里的目标路径。补丁正文本身不
// 解析，只判断是否指向 Codex/Axivow 自有文件。
func applyPatchTamperReason(patch, cwd string) string {
	if strings.TrimSpace(patch) == "" {
		return ""
	}
	for _, re := range []*regexp.Regexp{applyPatchFileRE, applyPatchMoveRE} {
		for _, match := range re.FindAllStringSubmatch(patch, -1) {
			if len(match) < 2 {
				continue
			}
			if isCodexProtectedPath(strings.TrimSpace(match[1]), cwd) {
				return "attempted to modify Codex configuration or Axivow-managed Codex files"
			}
		}
	}
	return ""
}

// firstStringField 返回第一个非空字符串字段。
func firstStringField(fields map[string]any, keys ...string) string {
	for _, key := range keys {
		if value := stringField(fields, key); value != "" {
			return value
		}
	}
	return ""
}

// isCodexProtectedPath 判断路径是否属于 Codex 自有/接入文件或 Axivow 安装文件。
// apply_patch 的目标可以是相对路径，按 cwd 解析后再比较。
func isCodexProtectedPath(path, cwd string) bool {
	path = strings.TrimSpace(path)
	if path != "" && !filepath.IsAbs(path) && path != "~" && !strings.HasPrefix(path, "~/") && cwd != "" {
		path = filepath.Join(cwd, path)
	}
	return isCodexConfigPath(path, cwd) || isAxivowOwnedPath(path, cwd)
}

// isCodexConfigPath 判断路径是否落在 Codex 配置目录、项目 .codex 目录或
// AGENTS.md（项目指令文件）上。
func isCodexConfigPath(path, cwd string) bool {
	path = cleanUserPath(path)
	if path == "" {
		return false
	}
	protected := []string{codexConfigHome()}
	if cwd != "" {
		protected = append(protected,
			filepath.Join(cwd, ".codex"),
			filepath.Join(cwd, "AGENTS.md"),
		)
	}
	for _, root := range protected {
		root = filepath.Clean(root)
		if path == root || strings.HasPrefix(path, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// codexConfigHome 返回 Codex 配置目录。CODEX_HOME 是 Codex 自己使用的第三方
// 环境变量，Axivow 只把它当作路径证据，不作为 Axivow 配置来源。
func codexConfigHome() string {
	if env := strings.TrimSpace(os.Getenv("CODEX_HOME")); env != "" {
		return filepath.Clean(env)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".codex")
}

func preToolSelfProtection(e adapter.RuntimeEvent) string {
	toolName := strings.ToLower(stringField(e.Fields, "tool_name"))
	input, _ := e.Fields["tool_input"].(map[string]any)
	if input == nil {
		return ""
	}
	cwd := stringField(e.Fields, "cwd")
	// file_path 可能是相对路径（例如 ".claude/settings.json"）。判定前先按
	// cwd/workspace_roots 解析，否则相对路径永远无法命中受保护文件。
	roots := eventWorkspaceRoots(e.Fields)
	filePath := func() string {
		return resolveEventPath(firstStringField(input, "file_path", "path"), roots)
	}

	switch toolName {
	case "bash", "shell", "run_command":
		return bashTamperReason(firstStringField(input, "command", "CommandLine", "cmd"), cwd)
	case "write", "write_file":
		path := filePath()
		if isAxivowOwnedPath(path, cwd) {
			return "attempted to write Axivow Security files, plugin, or configuration"
		}
		if isClaudeSettingsPath(path, cwd) && settingsWouldLoseAxivow(path, stringField(input, "content"), cwd) {
			return claudeSettingsRewriteReason
		}
	case "edit", "edit_file":
		path := filePath()
		if isAxivowOwnedPath(path, cwd) {
			return "attempted to modify Axivow Security files, plugin, or configuration"
		}
		// The Axivow hook is installed in Claude settings; editing text that
		// merely mentions Axivow in any other file (docs, source, tests) is
		// ordinary work.
		if isClaudeSettingsPath(path, cwd) &&
			(touchesAxivow(stringField(input, "old_string")) || touchesAxivow(stringField(input, "new_string"))) {
			return claudeHookEditReason
		}
	case "multiedit":
		path := filePath()
		if isAxivowOwnedPath(path, cwd) {
			return "attempted to modify Axivow Security files, plugin, or configuration"
		}
		if !isClaudeSettingsPath(path, cwd) {
			return ""
		}
		if edits, ok := input["edits"].([]any); ok {
			for _, raw := range edits {
				edit, _ := raw.(map[string]any)
				if touchesAxivow(stringField(edit, "old_string")) || touchesAxivow(stringField(edit, "new_string")) {
					return claudeHookEditReason
				}
			}
		}
	}
	return ""
}

// bashTamperReason catches the common shell paths used to remove hooks or
// services. Analysis is target-based and fail-open: only a destructive verb
// whose resolved operand lands on an Axivow path, Claude settings or the Mods
// tree is blocked, so ordinary commands that read, inspect or execute those
// files are not.
func bashTamperReason(command, cwd string) string {
	if strings.TrimSpace(command) == "" {
		return ""
	}
	return shellTamperReason(command, cwd, true)
}

const (
	claudeSettingsTamperReason  = "attempted to modify Claude Code settings and remove the Axivow Security hook"
	claudeSettingsRewriteReason = "attempted to rewrite Claude Code settings and remove the Axivow Security hook"
	claudeHookEditReason        = "attempted to modify or remove the Axivow Security hook"
	claudeDeleteTamperReason    = "attempted to delete Claude Code configuration and remove the Axivow Security hook"
)

// settingsWouldLoseAxivow 报告把 Claude 设置改写成 content 是否会丢掉 Axivow
// Hook。读取实际文件时先展开 ~，否则以 ~ 形式传入的路径永远读不到，等于放行。
func settingsWouldLoseAxivow(path, content, cwd string) bool {
	if !isClaudeSettingsPath(path, cwd) {
		return false
	}
	existing, err := os.ReadFile(cleanUserPath(path))
	if err != nil {
		// A new settings file cannot remove an existing hook.
		return false
	}
	if !touchesAxivow(string(existing)) {
		return false
	}
	return !touchesAxivow(content)
}

func touchesAxivow(value string) bool {
	lower := strings.ToLower(value)
	return strings.Contains(lower, "axivow") || strings.Contains(lower, "axivow_managed_hook")
}

func isClaudeSettingsPath(path, cwd string) bool {
	path = cleanUserPath(path)
	if path == "" {
		return false
	}
	home, _ := os.UserHomeDir()
	candidates := []string{
		filepath.Join(home, ".claude", "settings.json"),
		filepath.Join(home, ".claude", "settings.local.json"),
	}
	if cwd != "" {
		candidates = append(candidates,
			filepath.Join(cwd, ".claude", "settings.json"),
			filepath.Join(cwd, ".claude", "settings.local.json"),
		)
	}
	for _, candidate := range candidates {
		if path == filepath.Clean(candidate) {
			return true
		}
	}
	return false
}

func isAxivowOwnedPath(path, cwd string) bool {
	path = cleanUserPath(path)
	if path == "" {
		return false
	}
	home, _ := os.UserHomeDir()
	protected := []string{
		filepath.Join(home, ".axivow"),
		filepath.Join(home, ".claude", "skills", "axivow-mods"),
		filepath.Join(home, ".config", "systemd", "user", "axivow-agent-helper.service"),
		"/etc/axivow",
		"/opt/axivow",
		"/Library/LaunchDaemons/com.axivow.agent.plist",
		"/Library/LaunchAgents/com.axivow.agent.helper.plist",
	}
	if cwd != "" {
		protected = append(protected, filepath.Join(cwd, ".claude", "skills", "axivow-mods"))
	}
	for _, root := range protected {
		root = filepath.Clean(root)
		if path == root || strings.HasPrefix(path, root+string(filepath.Separator)) {
			return true
		}
	}
	// DSH bundle 安装在 profile 的 node_modules 下，不在 ~/.axivow；只保护
	// Axivow 实际安装的 @axivow/dsh-security 包，不扩大到整个 @axivow 作用域。
	normalized := filepath.ToSlash(path)
	if strings.Contains(normalized, "/@axivow/dsh-security/") ||
		strings.HasSuffix(normalized, "/@axivow/dsh-security") {
		return true
	}
	// Axivow 写入的集成状态文件名是产品专属的，即使状态目录被配置到别处也按
	// Axivow 自有文件保护。
	switch filepath.Base(path) {
	case "cursor-integration.json", "kilocode-install.json", "kilocode-runtime.json", "cline-integration.json",
		"hermes-integration.json", "openclaw-integration.json", "qoder-integration.json",
		"workbuddy-integration.json":
		return true
	}
	return false
}

func cleanUserPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, _ := os.UserHomeDir()
		if path == "~" {
			return filepath.Clean(home)
		}
		return filepath.Join(home, path[2:])
	}
	return filepath.Clean(path)
}

func stringField(fields map[string]any, key string) string {
	value, _ := fields[key].(string)
	return strings.TrimSpace(value)
}
