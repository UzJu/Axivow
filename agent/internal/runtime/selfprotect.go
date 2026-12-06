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
	decision.Reason += selfProtectionGuidance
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
	default:
		return Decision{}, false
	}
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
	case "PreToolUse":
		if reason := preToolSelfProtection(e); reason != "" {
			return Decision{Action: ActionDeny, RuleID: SelfProtectionRuleID, Reason: reason}, true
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

// Codex 破坏性命令与重定向目标。只把明确的写入/删除/卸载动作当作篡改：
// 读取 config.toml 或 grep 补丁文本不阻断。
var (
	codexDestructiveRE = regexp.MustCompile(`(?i)\b(?:rm|rmdir|mv|unlink|truncate|chmod|chown|tee|dd)\b|\bsed\s+-i|\bperl\s+-pi`)
	// 只在命令位置（行首、; && || 之后，可带 sudo）识别 codex uninstall，
	// 避免 grep/echo 文档文本里的同名字样被误判。
	codexUninstallRE = regexp.MustCompile(`(?i)(?:^|[;&|]\s*)(?:sudo\s+)?codex\b[^;&|]*\b(?:uninstall|purge)\b`)
	codexRedirectRE  = regexp.MustCompile(`(?:^|[^0-9&])>{1,2}\s*("[^"]*"|'[^']*'|[^\s;&|]+)`)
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
	if codexUninstallRE.MatchString(lower) {
		return "attempted to uninstall Codex through its CLI"
	}
	if reason := axivowTamperReason(lower); reason != "" {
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

	switch toolName {
	case "bash":
		return bashTamperReason(stringField(input, "command"), cwd)
	case "write":
		path := stringField(input, "file_path")
		if isAxivowOwnedPath(path, cwd) {
			return "attempted to write Axivow Security files, plugin, or configuration"
		}
		if isClaudeSettingsPath(path, cwd) && settingsWouldLoseAxivow(path, stringField(input, "content"), cwd) {
			return "attempted to rewrite Claude Code settings and remove the Axivow Security hook"
		}
	case "edit":
		path := stringField(input, "file_path")
		if isAxivowOwnedPath(path, cwd) {
			return "attempted to modify Axivow Security files, plugin, or configuration"
		}
		if touchesAxivow(stringField(input, "old_string")) || touchesAxivow(stringField(input, "new_string")) {
			return "attempted to modify or remove the Axivow Security hook"
		}
	case "multiedit":
		path := stringField(input, "file_path")
		if isAxivowOwnedPath(path, cwd) {
			return "attempted to modify Axivow Security files, plugin, or configuration"
		}
		if edits, ok := input["edits"].([]any); ok {
			for _, raw := range edits {
				edit, _ := raw.(map[string]any)
				if touchesAxivow(stringField(edit, "old_string")) || touchesAxivow(stringField(edit, "new_string")) {
					return "attempted to modify or remove the Axivow Security hook"
				}
			}
		}
	}
	return ""
}

// bashTamperReason catches the common shell paths used to remove hooks or
// services. It is deliberately conservative: it only fires when a destructive
// verb targets an Axivow or Claude settings path, so ordinary commands that
// merely read or execute those files are not blocked.
func bashTamperReason(command, cwd string) string {
	lower := strings.ToLower(strings.TrimSpace(command))
	if lower == "" {
		return ""
	}
	if reason := axivowTamperReason(lower); reason != "" {
		return reason
	}
	return claudeConfigTamperReason(lower)
}

const (
	claudeSettingsTamperReason = "attempted to modify Claude Code settings and remove the Axivow Security hook"
	claudeDeleteTamperReason   = "attempted to delete Claude Code configuration and remove the Axivow Security hook"
)

// claudeConfigTamperReason inspects one compound command segment at a time.
// Treating ".claude" anywhere in the command plus a destructive verb anywhere
// else as tampering denied ordinary commands such as executing a skill script
// under ~/.claude/skills while deleting unrelated files in /tmp. A segment
// only counts when the destructive verb targets a Claude path in that same
// segment, a write redirect targets Claude settings, or an earlier `cd` into
// .claude makes a relative target resolve inside the Claude config tree.
func claudeConfigTamperReason(lower string) string {
	claudeCwd := false
	for _, raw := range shellSegments(lower) {
		seg := strings.TrimSpace(raw)
		if seg == "" {
			continue
		}
		if target, ok := shellCdTarget(seg); ok {
			// Absolute targets reset the context; relative `cd sub` stays
			// inside the directory we already entered.
			if target == "" || absoluteShellPath(target) {
				claudeCwd = strings.Contains(target, ".claude")
			}
			continue
		}
		if redirectsToClaudeSettings(seg) {
			return claudeSettingsTamperReason
		}
		if !hasDestructiveShellAction(seg) {
			continue
		}
		if hasAny(seg, ".claude/settings", "settings.local.json") {
			return claudeSettingsTamperReason
		}
		if strings.Contains(seg, ".claude") {
			return claudeDeleteTamperReason
		}
		if claudeCwd && destructiveShellRE.MatchString(seg) && destructiveOperandsRelative(seg) {
			return claudeDeleteTamperReason
		}
	}
	return ""
}

// shellSegments splits a compound shell command at separators that start a new
// command. Splitting inside quoted strings or heredocs is acceptable here: a
// fragment is only used to scope destructive verbs, never executed.
func shellSegments(command string) []string {
	var (
		segments []string
		current  strings.Builder
	)
	for i := 0; i < len(command); i++ {
		switch command[i] {
		case '\n', ';', '|', '&':
			segments = append(segments, current.String())
			current.Reset()
		default:
			current.WriteByte(command[i])
		}
	}
	return append(segments, current.String())
}

// shellCdTarget reports the directory a `cd`/`pushd` segment changes into and
// whether the segment is one at all. Quoted targets and flags are reduced to
// the first path token.
func shellCdTarget(seg string) (string, bool) {
	for _, prefix := range []string{"cd ", "pushd "} {
		if !strings.HasPrefix(seg, prefix) {
			continue
		}
		for _, field := range strings.Fields(seg[len(prefix):]) {
			target := strings.Trim(field, `"'`)
			if target == "" || strings.HasPrefix(target, "-") {
				continue
			}
			return target, true
		}
		return "", true
	}
	return "", false
}

// absoluteShellPath reports whether a cd target does not resolve relative to
// the current directory, so the .claude context must be recomputed.
func absoluteShellPath(target string) bool {
	return strings.HasPrefix(target, "/") || strings.HasPrefix(target, "~") ||
		strings.HasPrefix(target, "$home") || strings.HasPrefix(target, "${home}") ||
		(len(target) > 1 && target[1] == ':')
}

// destructiveOperandsRelative reports whether a destructive segment only
// operates on relative paths, which after `cd ~/.claude` still resolve inside
// the protected tree. Any absolute operand outside that context makes the
// segment unrelated to Claude config.
func destructiveOperandsRelative(seg string) bool {
	verbSeen := false
	for _, field := range strings.Fields(seg) {
		operand := strings.Trim(field, `"'`)
		if operand == "" || strings.HasPrefix(operand, "-") {
			continue
		}
		if !verbSeen {
			verbSeen = true
			continue
		}
		if strings.HasPrefix(operand, "/") || strings.HasPrefix(operand, "~") {
			return false
		}
	}
	return true
}

// axivowTamperReason 识别针对 Axivow 自有文件/服务/进程的破坏性命令。读取
// （cat/grep/launchctl print 等）不带破坏性动作或指向自有路径的写重定向，
// 不会被命中。多个产品共用，避免只有 Claude Code 下的 Agent 受保护。
func axivowTamperReason(lower string) string {
	if !mentionsAxivow(lower) {
		return ""
	}
	if hasDestructiveShellAction(lower) || redirectsToAxivow(lower) {
		return "attempted to modify or remove Axivow Security files, plugin, or service"
	}
	return ""
}

var axivowPathMarkers = []string{
	"/.axivow", "\\.axivow", "~/.axivow", "axivow-mods", "/opt/axivow",
	"/etc/axivow", "com.axivow", "axivow-agent", "@axivow",
}

func mentionsAxivow(value string) bool {
	return hasAny(value, axivowPathMarkers...)
}

// shellRedirectRE 匹配写重定向目标（含 fd 前缀与追加）。只把目标指向受保护
// 路径的重定向当作篡改，`2>/dev/null`、`2>&1` 等排查常用写法不再命中。
var shellRedirectRE = regexp.MustCompile(`(?:[0-9]?>{1,2}|&>)\s*("[^"]*"|'[^']*'|[^\s;&|]+)`)

func shellRedirectTargets(command string) []string {
	var targets []string
	for _, match := range shellRedirectRE.FindAllStringSubmatch(command, -1) {
		if len(match) < 2 {
			continue
		}
		target := strings.Trim(strings.TrimSpace(match[1]), `"'`)
		if target == "" || target == "/dev/null" || target == "&1" || target == "&2" {
			continue
		}
		targets = append(targets, target)
	}
	return targets
}

func redirectsToAxivow(lower string) bool {
	for _, target := range shellRedirectTargets(lower) {
		if mentionsAxivow(target) {
			return true
		}
	}
	return false
}

func redirectsToClaudeSettings(lower string) bool {
	for _, target := range shellRedirectTargets(lower) {
		if hasAny(target, ".claude/settings", "settings.local.json") {
			return true
		}
	}
	return false
}

// destructiveShellRE 以词边界识别删除、改写或停用文件的命令动词。不能对整条
// 命令做子串匹配：只读参数同样可能包含这些字母组合，例如
// `find ~/.axivow ! -perm -u+r` 的 "-perm " 含 "rm "，`confirm`、`committee`
// 也分别含 "rm " 和 "tee "，子串匹配会把普通排查命令误判成篡改。
var destructiveShellRE = regexp.MustCompile(
	`(?i)\b(?:rm|rmdir|mv|unlink|truncate|chmod|chown|tee|dd|shred|delete|uninstall|purge)\b` +
		`|\bsed\s+-i\b|\bperl\s+-pi\b`,
)

// destructiveDeleteRE 是 destructiveShellRE 的删除/改写子集，用于把
// “破坏性动作 + .claude 路径”进一步限定为确实会移除配置的命令。
var destructiveDeleteRE = regexp.MustCompile(
	`(?i)\b(?:rm|rmdir|mv|unlink|truncate|shred|delete)\b|\bsed\s+-i\b|\bperl\s+-pi\b`,
)

// hasDestructiveShellAction 识别明确会删除、改写或停用文件的命令动作。
// 重定向与只读的服务查询（launchctl print、systemctl status）不在此列，
// 由调用方按目标路径单独判断。
func hasDestructiveShellAction(lower string) bool {
	if destructiveShellRE.MatchString(lower) {
		return true
	}
	return hasAny(lower,
		"launchctl bootout", "launchctl unload", "launchctl remove",
		"launchctl stop", "launchctl kill", "launchctl disable",
		"systemctl stop", "systemctl disable", "systemctl mask", "systemctl kill",
	)
}

func settingsWouldLoseAxivow(path, content, cwd string) bool {
	if !isClaudeSettingsPath(path, cwd) {
		return false
	}
	existing, err := os.ReadFile(path)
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
	// DSH bundle 安装在 profile 的 node_modules 下，不在 ~/.axivow；按包名
	// 保护 Axivow 自有目录，不扩大到整个 profile 或 .dsh。
	normalized := filepath.ToSlash(path)
	if strings.Contains(normalized, "/@axivow/") || strings.HasSuffix(normalized, "/@axivow") {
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

func hasAny(value string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(value, needle) {
			return true
		}
	}
	return false
}
