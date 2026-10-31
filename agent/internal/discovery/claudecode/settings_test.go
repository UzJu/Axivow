package claudecode

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// TestDiscoveryHooksExcludeAxivowManaged 验证 Axivow 自注册 Hook 不计入 Hook 资产：
// 仅 Axivow Hook 的事件无资产，用户与 Axivow 混合的事件只保留一条用户 Hook 资产。
func TestDiscoveryHooksExcludeAxivowManaged(t *testing.T) {
	home := t.TempDir()
	writeFixture(t, filepath.Join(home, ".claude", "settings.json"), `{
  "hooks": {
    "PreToolUse": [
      {"matcher": "*", "hooks": [
        {"type": "command", "command": "AXIVOW_MANAGED_HOOK=1 /usr/local/bin/axivow-agent hook --config /etc/axivow.yaml"}
      ]},
      {"matcher": "Bash", "hooks": [
        {"type": "command", "command": "/usr/local/bin/user-linter"}
      ]}
    ],
    "PostToolUse": [
      {"matcher": "*", "hooks": [
        {"type": "command", "command": "AXIVOW_MANAGED_HOOK=1 /usr/local/bin/axivow-agent hook"}
      ]}
    ],
    "Stop": [
      {"matcher": "*", "hooks": [
        {"type": "command", "command": "/usr/local/bin/notify-user"}
      ]}
    ]
  }
}`)

	snapshot := Discover(context.Background(), testOptions(home))
	hooks := findAssets(snapshot, inventory.AssetHook)
	keys := map[string]bool{}
	for _, h := range hooks {
		keys[h.SourceKey] = true
	}
	if len(hooks) != 2 {
		t.Fatalf("Hook 资产数 = %d，期望 2（用户+Axivow 混合与纯用户各一条）：%#v", len(hooks), hooks)
	}
	if !keys["hook:PreToolUse"] || !keys["hook:Stop"] {
		t.Fatalf("缺少用户 Hook 资产：%#v", keys)
	}
	if keys["hook:PostToolUse"] {
		t.Fatal("仅包含 Axivow 自注册 Hook 的事件不应产生资产")
	}
	pre := findAsset(t, snapshot, inventory.AssetHook, "hook:PreToolUse")
	if pre.Metadata["user_hook_count"] != 1 {
		t.Fatalf("user_hook_count = %#v，期望 1", pre.Metadata["user_hook_count"])
	}
}

// TestDiscoveryModelEndpoints 验证 settings model 字段、settings.env 与进程环境端点。
func TestDiscoveryModelEndpoints(t *testing.T) {
	home := t.TempDir()
	writeFixture(t, filepath.Join(home, ".claude", "settings.json"), `{
  "model": "claude-sonnet-4-5",
  "env": {
    "ANTHROPIC_BASE_URL": "https://api.example.com/v1?token=secret-query#frag",
    "ANTHROPIC_API_KEY": "secret-api-key"
  }
}`)
	opts := testOptions(home)
	opts.lookupEnv = func(name string) (string, bool) {
		if name == "ANTHROPIC_API_URL" {
			return "https://user:pass@env.example.com/llm?x=1#frag", true
		}
		return "", false
	}

	snapshot := Discover(context.Background(), opts)
	data, _ := json.Marshal(snapshot)
	text := string(data)
	for _, secret := range []string{"secret-query", "secret-api-key", "user:pass"} {
		if strings.Contains(text, secret) {
			t.Fatalf("模型端点资产泄漏了 %q", secret)
		}
	}

	endpoints := findAssets(snapshot, inventory.AssetModelEndpoint)
	var settingsEndpoint, processEndpoint, modelDeclared bool
	for _, e := range endpoints {
		switch {
		case e.SourceScope == scopedScope("user-settings", home) && e.SourceKey == "endpoint:ANTHROPIC_BASE_URL":
			settingsEndpoint = e.Metadata["endpoint"] == "https://api.example.com/v1"
		case e.SourceScope == "process-env" && e.SourceKey == "endpoint:ANTHROPIC_API_URL":
			processEndpoint = e.Metadata["endpoint"] == "https://env.example.com/llm"
		case e.Metadata["model"] == "claude-sonnet-4-5":
			modelDeclared = true
		}
	}
	if !settingsEndpoint || !processEndpoint || !modelDeclared {
		t.Fatalf("模型端点发现不完整：settings=%v process=%v model=%v", settingsEndpoint, processEndpoint, modelDeclared)
	}
}
