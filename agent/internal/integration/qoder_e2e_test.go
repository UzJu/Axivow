// Qoder hook adapter 的端到端链路：装配、安装/卸载、HandleHook 与 spool。
package integration_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
		Mode:    runtime.ModeObserve,
	}
	input := []byte(`{"session_id":"sess-e2e","hook_event_name":"PreToolUse","tool_name":"Bash","tool_use_id":"toolu-e2e","permission_mode":"default","tool_input":{"command":"echo sk-abcdefghijklmnopqrstuvwxyz"}}`)
	var stdout bytes.Buffer
	if err := handler.HandleHook(bytes.NewReader(input), &stdout, policy, spool, "instance-e2e"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if strings.TrimSpace(stdout.String()) != "" {
		t.Fatalf("未实机验证时不得输出 deny，实际 %q", stdout.String())
	}
	data, err := os.ReadFile(spool)
	if err != nil {
		t.Fatal(err)
	}
	// 产品默认会在 _axivow_dlp.detections[].original 保存命中原文样本，供授权
	// 查看；字段与 raw 正文必须完全脱敏。检查泄漏前先去掉该元数据。
	if bytes.Contains(spoolWithoutDLPSamples(t, data), []byte("sk-abcdefghijklmnopqrstuvwxyz")) {
		t.Fatalf("spool 正文泄漏密钥")
	}
	if !bytes.Contains(data, []byte("[已脱敏:secret.api_key]")) {
		t.Fatalf("spool 未见脱敏占位符")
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
			if rec.Fields["execution_status"] != "not_applied" {
				t.Fatalf("execution_status = %v", rec.Fields["execution_status"])
			}
		}
	}
	if !sawObserved {
		t.Fatal("spool 缺少观测事件")
	}
	if sawDecision {
		t.Fatal("本地规则已移除，不应产生策略决定事件")
	}
}

// spoolWithoutDLPSamples 删除每行 fields._axivow_dlp 后重新编码，用于断言
// 字段与 raw 正文没有未脱敏内容；命中原文样本本身按产品默认保留在该元数据中。
func spoolWithoutDLPSamples(t *testing.T, data []byte) []byte {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("spool 行不是有效 JSON: %v", err)
		}
		if fields, ok := record["fields"].(map[string]any); ok {
			delete(fields, "_axivow_dlp")
		}
		encoded, err := json.Marshal(record)
		if err != nil {
			t.Fatalf("重新编码 spool 行失败: %v", err)
		}
		out = append(out, string(encoded))
	}
	return []byte(strings.Join(out, "\n"))
}
