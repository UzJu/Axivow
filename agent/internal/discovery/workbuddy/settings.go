package workbuddy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const (
	managedHookMarker = "AXIVOW_MANAGED_HOOK=1"
	maxHookCommands   = 10
	maxRuleSummaries  = 50
	maxSummaryRunes   = 200
)

type settingsSource struct {
	path  string
	scope string
}

// scanSettings 解析一套 WorkBuddy 数据根下的用户级 settings.json 与
// settings.local.json。
func scanSettings(root string) ([]inventory.Asset, bool) {
	return parseSettingsSources([]settingsSource{
		{path: filepath.Join(root, "settings.json"), scope: scopedScope("workbuddy-user-settings", root)},
		{path: filepath.Join(root, "settings.local.json"), scope: scopedScope("workbuddy-user-settings-local", root)},
	})
}

// scanProjectSettings 解析项目级 .workbuddy 与 .codebuddy 下的 settings 文件。
func scanProjectSettings(ws string) ([]inventory.Asset, bool) {
	var sources []settingsSource
	for _, dir := range []string{
		filepath.Join(ws, ".workbuddy"),
		filepath.Join(ws, ".codebuddy"),
	} {
		sources = append(sources,
			settingsSource{path: filepath.Join(dir, "settings.json"), scope: scopedScope("workbuddy-project-settings", dir)},
			settingsSource{path: filepath.Join(dir, "settings.local.json"), scope: scopedScope("workbuddy-project-settings-local", dir)},
		)
	}
	return parseSettingsSources(sources)
}

func parseSettingsSources(sources []settingsSource) ([]inventory.Asset, bool) {
	complete := true
	var assets []inventory.Asset
	for _, s := range sources {
		got, ok := parseSettings(s.path, s.scope)
		assets = append(assets, got...)
		if !ok {
			complete = false
		}
	}
	return assets, complete
}

// parseSettings 解析单个 Settings 文件：permissions、sandbox、Hook 与插件启用
// 事实。env 值不采集；Hook 命令只保留脱敏后的前 200 字符。
func parseSettings(path, scope string) ([]inventory.Asset, bool) {
	data, err := fsread.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return []inventory.Asset{
			brokenSettingsAsset(path, scope, inventory.PermissionDenied, readFailureReason("读取 WorkBuddy Settings", err)),
		}, false
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(data, &root); err != nil {
		return []inventory.Asset{
			brokenSettingsAsset(path, scope, inventory.PermissionUnsupported, "WorkBuddy Settings 解析失败，可能不是合法 JSON"),
		}, false
	}

	sourceHash := hashBytes(data)
	complete := true
	var fieldErrors []string

	settings := newAsset(inventory.AssetAgent, scope, "workbuddy:settings")
	settings.AssetID = assetID(inventory.AssetAgent, settings.SourceScope+":"+settings.SourceKey)
	settings.SourcePath = path
	settings.SourceHash = sourceHash
	meta := map[string]any{
		"kind":             "settings",
		"content_uploaded": false,
		// Settings 是配置证据，不是安装表面；只有 .app 才是安装点。
		"install_evidence": false,
	}

	if raw, ok := root["permissions"]; ok && !isJSONNull(raw) {
		var perms struct {
			DefaultMode string   `json:"defaultMode"`
			Allow       []string `json:"allow"`
			Ask         []string `json:"ask"`
			Deny        []string `json:"deny"`
		}
		if err := json.Unmarshal(raw, &perms); err != nil {
			fieldErrors = append(fieldErrors, "permissions")
		} else {
			info := map[string]any{
				"allow_count": len(perms.Allow),
				"ask_count":   len(perms.Ask),
				"deny_count":  len(perms.Deny),
			}
			if perms.DefaultMode != "" {
				info["default_mode"] = perms.DefaultMode
			}
			if len(perms.Allow) > 0 {
				info["allow_rules"] = summarizeRules(perms.Allow)
			}
			if len(perms.Ask) > 0 {
				info["ask_rules"] = summarizeRules(perms.Ask)
			}
			if len(perms.Deny) > 0 {
				info["deny_rules"] = summarizeRules(perms.Deny)
			}
			meta["permissions"] = info
		}
	}

	if raw, ok := root["sandbox"]; ok && !isJSONNull(raw) {
		var enabled bool
		if json.Unmarshal(raw, &enabled) == nil {
			meta["sandbox_enabled"] = enabled
		} else {
			var sandbox struct {
				Enabled *bool `json:"enabled"`
			}
			if err := json.Unmarshal(raw, &sandbox); err != nil {
				fieldErrors = append(fieldErrors, "sandbox")
			} else if sandbox.Enabled != nil {
				meta["sandbox_enabled"] = *sandbox.Enabled
			} else {
				meta["sandbox_configured"] = true
			}
		}
	}

	fieldErrors = readBoolField(meta, fieldErrors, root, "disableAllHooks", "disable_all_hooks")
	fieldErrors = readBoolField(meta, fieldErrors, root, "allowUntrustedFrontmatterHooks", "allow_untrusted_frontmatter_hooks")

	if raw, ok := root["enabledPlugins"]; ok && !isJSONNull(raw) {
		var plugins map[string]json.RawMessage
		if err := json.Unmarshal(raw, &plugins); err != nil {
			fieldErrors = append(fieldErrors, "enabledPlugins")
		} else {
			meta["enabled_plugin_keys"] = sortedMapKeys(plugins)
		}
	}

	var hookAssets []inventory.Asset
	if raw, ok := root["hooks"]; ok && !isJSONNull(raw) {
		var hooks map[string][]json.RawMessage
		if err := json.Unmarshal(raw, &hooks); err != nil {
			fieldErrors = append(fieldErrors, "hooks")
		} else {
			for _, event := range sortedMapKeys(hooks) {
				commands, malformed := userHookCommands(hooks[event])
				if malformed {
					fieldErrors = append(fieldErrors, "hooks:"+event)
				}
				if len(commands) == 0 {
					continue
				}
				h := newAsset(inventory.AssetHook, scope, "workbuddy:hook:"+event)
				h.AssetID = assetID(inventory.AssetHook, h.SourceScope+":"+h.SourceKey)
				h.SourcePath = path
				h.SourceHash = sourceHash
				hookMeta := map[string]any{
					"event":         event,
					"command_count": len(commands),
					"source":        "settings",
				}
				limit := len(commands)
				if limit > maxHookCommands {
					limit = maxHookCommands
					hookMeta["commands_truncated"] = true
				}
				hookMeta["commands"] = summarizeCommands(commands[:limit])
				h.Metadata = hookMeta
				hookAssets = append(hookAssets, h)
			}
		}
	}

	if len(fieldErrors) > 0 {
		meta["field_errors"] = fieldErrors
		complete = false
	}
	settings.Metadata = meta
	return append([]inventory.Asset{settings}, hookAssets...), complete
}

func brokenSettingsAsset(path, scope string, state inventory.PermissionState, reason string) inventory.Asset {
	a := newAsset(inventory.AssetAgent, scope, "workbuddy:settings")
	a.AssetID = assetID(inventory.AssetAgent, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = path
	a.PermissionState = state
	a.Confidence = 0.5
	a.Metadata = map[string]any{
		"kind":             "settings",
		"reason":           reason,
		"install_evidence": false,
	}
	return a
}

func isJSONNull(raw json.RawMessage) bool {
	return strings.TrimSpace(string(raw)) == "null"
}

func readBoolField(meta map[string]any, fieldErrors []string, root map[string]json.RawMessage, key, metaKey string) []string {
	raw, ok := root[key]
	if !ok || isJSONNull(raw) {
		return fieldErrors
	}
	var value bool
	if err := json.Unmarshal(raw, &value); err != nil {
		return append(fieldErrors, key)
	}
	meta[metaKey] = value
	return fieldErrors
}

// isAxivowManagedHookCommand 判断 Hook 命令是否由 Axivow 安装器注册。
func isAxivowManagedHookCommand(command string) bool {
	return strings.Contains(command, managedHookMarker)
}

// userHookCommands 提取一个事件下由用户自建的 Hook 命令。Axivow 自注册命令
// 不计入；非 command 类型（无命令文本）按潜在用户 Hook 记为空摘要。
func userHookCommands(groups []json.RawMessage) (commands []string, malformed bool) {
	for _, raw := range groups {
		var group struct {
			Hooks []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
			} `json:"hooks"`
		}
		if json.Unmarshal(raw, &group) != nil {
			// 无法解析的分组仍可能包含用户 Hook，标记不完整而不是静默丢弃。
			commands = append(commands, "")
			malformed = true
			continue
		}
		for _, hook := range group.Hooks {
			command := strings.TrimSpace(hook.Command)
			if command == "" {
				if hook.Type != "" && hook.Type != "command" {
					commands = append(commands, "")
				}
				continue
			}
			if isAxivowManagedHookCommand(command) {
				continue
			}
			commands = append(commands, command)
		}
	}
	return commands, malformed
}

func summarizeCommands(commands []string) []string {
	out := make([]string, 0, len(commands))
	for _, command := range commands {
		out = append(out, summarizeCommand(command))
	}
	return out
}

func summarizeRules(rules []string) []string {
	limit := len(rules)
	if limit > maxRuleSummaries {
		limit = maxRuleSummaries
	}
	out := make([]string, 0, limit)
	for _, rule := range rules[:limit] {
		out = append(out, summarizeCommand(rule))
	}
	return out
}

// summarizeCommand 对命令/规则做凭据脱敏并截断到 200 字符，避免把
// token、密码或超长正文写入资产元数据。
func summarizeCommand(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	return truncateRunes(redactSensitiveText(value), maxSummaryRunes)
}

var (
	bearerPattern = regexp.MustCompile(`(?i)(bearer\s+)([^\s"']+)`)
	// KEY=VALUE / Authorization: VALUE 形式的赋值。
	assignmentPattern = regexp.MustCompile(`(?i)([A-Za-z0-9_.-]*(?:api[_-]?key|token|secret|password|passwd|auth)[A-Za-z0-9_.-]*\s*(?:=|:)\s*)([^\s"']+)`)
	// --token VALUE / --api-key VALUE 形式的选项值。
	flagValuePattern = regexp.MustCompile(`(?i)(--?[A-Za-z0-9_.-]*(?:token|key|secret|password|passwd|auth)[A-Za-z0-9_.-]*\s+)([^\s"']+)`)
)

// redactSensitiveText 替换明显的凭证值；宁可多脱敏，也不把值写进资产。
func redactSensitiveText(value string) string {
	value = bearerPattern.ReplaceAllString(value, "${1}[已脱敏]")
	value = assignmentPattern.ReplaceAllString(value, "${1}[已脱敏]")
	value = flagValuePattern.ReplaceAllString(value, "${1}[已脱敏]")
	return value
}
