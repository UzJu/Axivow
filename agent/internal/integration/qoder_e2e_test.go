// Qoder hook adapter 的端到端链路：装配、安装/卸载、HandleHook 与 spool。
package integration_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestQoderAdaptersRegistered(t *testing.T) {
	registry := integration.DefaultAdapters()
	for _, id := range []adapter.ProductID{"qoder", "qoder-cn"} {
		if _, ok := registry.Get(id); !ok {
			t.Fatalf("DefaultAdapters 缺少 %s", id)
		}
	}
}

func TestQoderInstallUninstallRoundTrip(t *testing.T) {
	home := t.TempDir()
	configDir := filepath.Join(home, ".qoder")
	settingsPath := filepath.Join(configDir, "settings.json")
	statePath := filepath.Join(configDir, "qoder-integration.json")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	userSettings := "{\n  // 用户配置\n  \"hooks\": {\"Stop\": []}\n}\n"
	if err := os.WriteFile(settingsPath, []byte(userSettings), 0o600); err != nil {
		t.Fatal(err)
	}
	adapter := integration.NewQoder()
	if err := adapter.Install(integration.InstallOptions{
		Home:               home,
		ExePath:            "/opt/axivow-agent",
		AxivowConfigPath:   "/etc/axivow/agent.yaml",
		SettingsPath:       settingsPath,
		ProductStatePath:   statePath,
		HookTimeoutSeconds: 10,
	}); err != nil {
		t.Fatalf("Install: %v", err)
	}
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("// 用户配置")) {
		t.Fatalf("注释丢失:\n%s", data)
	}
	if !bytes.Contains(data, []byte("--managed-by")) {
		t.Fatalf("未写入自有 hook:\n%s", data)
	}
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("缺少状态文件: %v", err)
	}
	if err := adapter.Uninstall(integration.UninstallOptions{
		Home:             home,
		SettingsPath:     settingsPath,
		ProductStatePath: statePath,
	}); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	data, _ = os.ReadFile(settingsPath)
	if bytes.Contains(data, []byte("--managed-by")) {
		t.Fatalf("卸载后仍有自有条目:\n%s", data)
	}
	if !bytes.Contains(data, []byte("// 用户配置")) {
		t.Fatalf("卸载误删用户内容:\n%s", data)
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("状态文件未删除: %v", err)
	}
}

func TestQoderHandleHookEndToEnd(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	qoderAdapter := integration.NewQoder()
	handler, ok := integration.HookHandlerFor(qoderAdapter)
	if !ok {
		t.Fatal("Qoder 未实现 HookHandler")
	}
	policy := runtime.Policy{
		Version: "v-e2e",
		Mode:    runtime.ModeBlock,
		Rules: []runtime.Rule{{
			ID: "deny-bash", Event: "PreToolUse", Detector: "secret.api_key", Action: runtime.ActionDeny,
		}},
	}
	input := []byte(`{"session_id":"sess-e2e","hook_event_name":"PreToolUse","tool_name":"Bash","tool_use_id":"toolu-e2e","permission_mode":"default","tool_input":{"command":"echo sk-abcdefghijklmnopqrstuvwxyz"}}`)
	var stdout bytes.Buffer
	if err := handler.HandleHook(bytes.NewReader(input), &stdout, policy, spool, "instance-e2e"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("stdout 不是 JSON: %v (%s)", err, stdout.String())
	}
	hso, _ := out["hookSpecificOutput"].(map[string]any)
	if hso["hookEventName"] != "PreToolUse" || hso["permissionDecision"] != "deny" {
		t.Fatalf("决策输出错误: %v", out)
	}
	data, err := os.ReadFile(spool)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("sk-abcdefghijklmnopqrstuvwxyz")) {
		t.Fatalf("spool 泄漏密钥")
	}
	var sawObserved, sawDecision bool
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		var rec runtime.EventRecord
		if err := json.Unmarshal(line, &rec); err != nil {
			t.Fatalf("spool 行无效: %v", err)
		}
		if rec.AgentProduct != "qoder" {
			t.Fatalf("agent_product = %q", rec.AgentProduct)
		}
		switch rec.NativeEventName {
		case "PreToolUse":
			sawObserved = true
		case "AxivowPolicyDecision":
			sawDecision = true
			if rec.Fields["execution_status"] != "emitted_deny" {
				t.Fatalf("execution_status = %v", rec.Fields["execution_status"])
			}
		}
	}
	if !sawObserved || !sawDecision {
		t.Fatalf("spool 缺少事件 sawObserved=%v sawDecision=%v", sawObserved, sawDecision)
	}
}
