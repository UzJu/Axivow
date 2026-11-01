package workbuddy

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func TestSettingsRecordsPermissionsAndHooks(t *testing.T) {
	home := t.TempDir()
	writeFixture(t, filepath.Join(home, ".workbuddy", "settings.json"), `{
  "permissions": {
    "defaultMode": "plan",
    "deny": ["Bash(rm)"],
    "ask": ["Edit(*)"],
    "allow": ["Read(*)"]
  },
  "sandbox": {"enabled": true},
  "disableAllHooks": true,
  "allowUntrustedFrontmatterHooks": true,
  "enabledPlugins": {"beta@market": false, "alpha@market": true},
  "hooks": {
    "PreToolUse": [
      {"matcher": "*", "hooks": [{"type": "command", "command": "AXIVOW_MANAGED_HOOK=1 axivow hook --agent workbuddy"}]},
      {"matcher": "Bash", "hooks": [{"type": "command", "command": "/usr/bin/lint"}]}
    ],
    "Stop": [
      {"matcher": "*", "hooks": [{"type": "command", "command": "AXIVOW_MANAGED_HOOK=1 axivow hook --agent workbuddy"}]}
    ]
  }
}`)

	snap := Discover(context.Background(), testOptions(home))
	if !snap.Complete {
		t.Fatal("合法 Settings 不应使快照不完整")
	}
	settings := findAsset(t, snap, inventory.AssetAgent, "workbuddy:settings")
	permissions, ok := settings.Metadata["permissions"].(map[string]any)
	if !ok {
		t.Fatalf("permissions 元数据缺失: %+v", settings.Metadata)
	}
	if permissions["default_mode"] != "plan" {
		t.Fatalf("default_mode = %+v", permissions["default_mode"])
	}
	if permissions["deny_count"] != 1 || permissions["ask_count"] != 1 || permissions["allow_count"] != 1 {
		t.Fatalf("权限计数错误: %+v", permissions)
	}
	if settings.Metadata["sandbox_enabled"] != true {
		t.Fatalf("sandbox_enabled = %+v", settings.Metadata["sandbox_enabled"])
	}
	// Settings 是配置证据，不是安装表面；前端只应把 .app 算作安装位置。
	if settings.Metadata["install_evidence"] != false {
		t.Fatalf("Settings 不得作为安装表面: %+v", settings.Metadata)
	}
	if settings.Metadata["disable_all_hooks"] != true {
		t.Fatalf("disable_all_hooks = %+v", settings.Metadata["disable_all_hooks"])
	}
	if settings.Metadata["allow_untrusted_frontmatter_hooks"] != true {
		t.Fatalf("allow_untrusted_frontmatter_hooks = %+v", settings.Metadata["allow_untrusted_frontmatter_hooks"])
	}
	keys, ok := settings.Metadata["enabled_plugin_keys"].([]string)
	if !ok || len(keys) != 2 || keys[0] != "alpha@market" || keys[1] != "beta@market" {
		t.Fatalf("enabled_plugin_keys = %#v", settings.Metadata["enabled_plugin_keys"])
	}

	pre := findAsset(t, snap, inventory.AssetHook, "workbuddy:hook:PreToolUse")
	if pre.Metadata["command_count"] != 1 {
		t.Fatalf("command_count = %+v，期望只统计用户 Hook", pre.Metadata["command_count"])
	}
	commands, ok := pre.Metadata["commands"].([]string)
	if !ok || len(commands) != 1 || commands[0] != "/usr/bin/lint" {
		t.Fatalf("commands = %#v", pre.Metadata["commands"])
	}
	for _, a := range snap.Assets {
		if a.AssetType == inventory.AssetHook && a.SourceKey == "workbuddy:hook:Stop" {
			t.Fatal("仅包含 Axivow 自注册 Hook 的事件不应产生资产")
		}
	}
}

func TestSettingsRedactsAndTruncatesHookCommand(t *testing.T) {
	home := t.TempDir()
	command := strings.Repeat("x", 260) + " --token hook-secret"
	writeFixture(t, filepath.Join(home, ".workbuddy", "settings.json"), `{
  "hooks": {"PreToolUse": [{"matcher": "*", "hooks": [{"type": "command", "command": "`+command+`"}]}]}
}`)

	snap := Discover(context.Background(), testOptions(home))
	hook := findAsset(t, snap, inventory.AssetHook, "workbuddy:hook:PreToolUse")
	commands, ok := hook.Metadata["commands"].([]string)
	if !ok || len(commands) != 1 {
		t.Fatalf("commands = %#v", hook.Metadata["commands"])
	}
	if strings.Contains(commands[0], "hook-secret") {
		t.Fatalf("Hook 命令未脱敏: %q", commands[0])
	}
	if utf8.RuneCountInString(commands[0]) > maxSummaryRunes {
		t.Fatalf("Hook 命令摘要超过 %d 字符: %d", maxSummaryRunes, utf8.RuneCountInString(commands[0]))
	}
}

func TestProjectSettingsScanned(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	configDir := filepath.Join(ws, ".codebuddy")
	writeFixture(t, filepath.Join(configDir, "settings.json"), `{"permissions":{"defaultMode":"acceptEdits"}}`)

	snap := Discover(context.Background(), testOptions(home, ws))
	scope := scopedScope("workbuddy-project-settings", configDir)
	for _, a := range snap.Assets {
		if a.AssetType != inventory.AssetAgent || a.SourceScope != scope {
			continue
		}
		permissions, ok := a.Metadata["permissions"].(map[string]any)
		if !ok || permissions["default_mode"] != "acceptEdits" {
			t.Fatalf("项目 Settings 权限错误: %+v", a.Metadata)
		}
		return
	}
	t.Fatalf("未发现项目 Settings 资产，scope=%s", scope)
}
