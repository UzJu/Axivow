package kilocode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestInvalidJSONAndOversizeFailClosedForParsingButOpenForExecution(t *testing.T) {
	cases := []struct {
		name    string
		fixture string
		reason  string
	}{
		{name: "malformed", fixture: "malformed.json", reason: gapReasonUnparseable},
		{name: "oversize", fixture: "oversize.json", reason: gapReasonOversize},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spool := filepath.Join(t.TempDir(), "events.jsonl")
			out, err := runKiloHook(t, kiloObservePolicy(), readFixture(t, tc.fixture), spool)
			if err != nil {
				t.Fatalf("解析失败必须 fail-open 返回 nil，得到 %v", err)
			}
			if out != "" {
				t.Fatalf("解析失败不得写决策，stdout = %q", out)
			}
			records := readSpoolRecords(t, spool)
			if len(records) != 1 {
				t.Fatalf("应只写一条覆盖缺口，实际 %d 条: %+v", len(records), records)
			}
			gap := records[0]
			if gap.NativeEventName != coverageGapEventName {
				t.Fatalf("事件名 = %q", gap.NativeEventName)
			}
			if gap.Fields["reason"] != tc.reason {
				t.Fatalf("gap reason = %v，期望 %s", gap.Fields["reason"], tc.reason)
			}
			if gap.Raw != nil {
				t.Fatal("覆盖缺口不得保存原始载荷")
			}
			if detail, _ := gap.Fields["detail"].(string); detail == "" {
				t.Fatal("gap detail 应说明原因")
			}
		})
	}
}

func TestHandleHookRecordsScrubbedEvent(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	out, err := runKiloHook(t, kiloObservePolicy(), readFixture(t, "tool_before.json"), spool)
	if err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	decision := decodeDecision(t, out)
	if decision["decision"] != "allow" {
		t.Fatalf("未实机验证时只能返回 allow: %v", decision)
	}
	if decision["args"] != nil || decision["output"] != nil {
		t.Fatalf("未实机验证时不得回写脱敏载荷: %v", decision)
	}
	if strings.Contains(out, "AXIVOW-TEST-SECRET-ALPHA") {
		t.Fatalf("stdout 泄漏 secret: %s", out)
	}

	records := readSpoolRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("本地规则已移除，应只写一条观测记录，实际 %d: %+v", len(records), records)
	}
	observed := mustFindEvent(t, records, eventToolBefore)
	if observed.Raw != nil {
		t.Fatal("Kilo 事件记录不得保留原始载荷")
	}
	if observed.AgentProduct != productID || observed.ProductVersion != fixtureVersion {
		t.Fatalf("产品/版本 = %q/%q", observed.AgentProduct, observed.ProductVersion)
	}
	if observed.NativeSessionID != fixtureSessionID || observed.NativeToolID != fixtureToolCall {
		t.Fatalf("原生 ID = %q/%q", observed.NativeSessionID, observed.NativeToolID)
	}
	if observed.NativeSchemaVersion != fixtureSchema || observed.SessionSource != "native" {
		t.Fatalf("schema/session source = %q/%q", observed.NativeSchemaVersion, observed.SessionSource)
	}
	if observed.Fields[dlpMetadataField] == nil {
		t.Fatal("观测事件缺少 _axivow_dlp")
	}
	blob := string(mustMarshal(t, observed.Fields))
	if strings.Contains(blob, "AXIVOW-TEST-SECRET-ALPHA") {
		t.Fatalf("spool 观测事件泄漏 secret: %s", blob)
	}
}

func TestHandleHookObserveEventWritesNoDecision(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	out, err := runKiloHook(t, kiloObservePolicy(), readFixture(t, "chat_message.json"), spool)
	if err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if out != "" {
		t.Fatalf("观察型事件不得写决策: %q", out)
	}
	records := readSpoolRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("观察型事件只写一条记录，实际 %d: %+v", len(records), records)
	}
	if records[0].NativeEventName != eventChatMessage {
		t.Fatalf("事件名 = %q", records[0].NativeEventName)
	}
	data, readErr := os.ReadFile(spool)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if strings.Contains(string(data), "data:image/png") || strings.Contains(string(data), "QUJDREVGR0hJSktMTU5PUA==") {
		t.Fatalf("spool 泄漏附件 data URL: %s", data)
	}
	if strings.Contains(string(data), "sk-test-FAKE-CHAT-000000000000") {
		t.Fatalf("spool 泄漏 prompt secret: %s", data)
	}
}

// TestHandleHookRecordsSyntheticSession 断言无 session_id 的事件使用 instanceID
// 派生的 synthetic session 写入 spool。
func TestHandleHookRecordsSyntheticSession(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	if _, err := runKiloHook(t, kiloObservePolicy(), readFixture(t, "plugin_loaded.json"), spool); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	observed := mustFindEvent(t, readSpoolRecords(t, spool), eventPluginLoaded)
	if !strings.HasPrefix(observed.NativeSessionID, "synthetic-") {
		t.Fatalf("NativeSessionID = %q", observed.NativeSessionID)
	}
	if observed.SessionSource != "synthetic" {
		t.Fatalf("SessionSource = %q", observed.SessionSource)
	}
}

func TestHandleHookDropsNonAllowlistedBusEvent(t *testing.T) {
	stateDir := t.TempDir()
	spool := filepath.Join(stateDir, "events.jsonl")
	payload := map[string]any{
		"schema":         envelopeSchema,
		"event":          "event.session.idle",
		"session_id":     "ses_idle",
		"cwd":            "/workspace",
		"surface":        "cli",
		"plugin_version": fixtureVersion,
		"observed_at":    "2026-10-31T00:00:00Z",
		"diagnostics":    map[string]any{"observe_dropped": 0, "fallback_failures": 0},
	}
	out, err := runKiloHook(t, kiloObservePolicy(), mustMarshal(t, payload), spool)
	if err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if out != "" {
		t.Fatalf("未注册事件不得写决策: %q", out)
	}
	if data, readErr := os.ReadFile(spool); readErr == nil && len(data) > 0 {
		t.Fatalf("未注册事件不得写 spool: %s", data)
	}
	heartbeat, err := readRuntimeHeartbeat(RuntimeStatePath(stateDir))
	if err != nil {
		t.Fatalf("读取心跳: %v", err)
	}
	if heartbeat.DroppedEvents < 1 {
		t.Fatalf("dropped_events = %d，期望至少 1", heartbeat.DroppedEvents)
	}
}

// kiloEnvelope 构造一个最小插件信封。
func kiloEnvelope(event, tool string, args map[string]any) []byte {
	payload := map[string]any{
		"schema":         envelopeSchema,
		"event":          event,
		"session_id":     "ses_test",
		"call_id":        "call_test",
		"tool":           tool,
		"args":           args,
		"cwd":            "/work/acme",
		"surface":        "cli",
		"plugin_version": "7.8.18",
		"observed_at":    "2026-10-31T00:00:01Z",
	}
	data, _ := json.Marshal(payload)
	return data
}

// TestHandleHookSelfProtectionKiloPlugin：修改 Axivow Kilo 插件必须 deny；用户
// 插件与 Kilo 自身配置不得误判。
func TestHandleHookSelfProtectionKiloPlugin(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	pluginPath := filepath.Join(home, ".config", "kilo", "plugin", "axivow.js")
	if err := os.MkdirAll(filepath.Dir(pluginPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pluginPath, []byte("// managed-by: axivow\nexport default {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	policy := runtime.Policy{Version: "test", Mode: runtime.ModeObserve, Products: []string{productID}}

	t.Run("axivow plugin is protected", func(t *testing.T) {
		spool := filepath.Join(t.TempDir(), "events.jsonl")
		input := kiloEnvelope(eventToolBefore, "edit", map[string]any{
			"filePath":  pluginPath,
			"oldString": "export default {}",
			"newString": "",
		})
		out, err := runKiloHook(t, policy, input, spool)
		if err != nil {
			t.Fatalf("HandleHook: %v", err)
		}
		decision := decodeDecision(t, out)
		if decision["decision"] != "deny" {
			t.Fatalf("Axivow 插件修改应 deny: %v", decision)
		}
		if reason, _ := decision["reason"].(string); !strings.HasPrefix(reason, "Axivow Security blocked: ") {
			t.Fatalf("自保护 deny 缺少品牌: %q", reason)
		}
	})

	t.Run("user plugin is not misjudged", func(t *testing.T) {
		spool := filepath.Join(t.TempDir(), "events.jsonl")
		input := kiloEnvelope(eventToolBefore, "edit", map[string]any{
			"filePath":  filepath.Join(home, ".config", "kilo", "plugin", "user-plugin.js"),
			"oldString": "a",
			"newString": "b",
		})
		out, err := runKiloHook(t, policy, input, spool)
		if err != nil {
			t.Fatalf("HandleHook: %v", err)
		}
		decision := decodeDecision(t, out)
		if decision["decision"] != "allow" {
			t.Fatalf("用户插件不得被拒绝: %v", decision)
		}
	})

	t.Run("kilo config is not misjudged", func(t *testing.T) {
		spool := filepath.Join(t.TempDir(), "events.jsonl")
		input := kiloEnvelope(eventToolBefore, "edit", map[string]any{
			"filePath":  filepath.Join(home, ".config", "kilo", "kilo.json"),
			"oldString": "a",
			"newString": "b",
		})
		out, err := runKiloHook(t, policy, input, spool)
		if err != nil {
			t.Fatalf("HandleHook: %v", err)
		}
		if decision := decodeDecision(t, out); decision["decision"] != "allow" {
			t.Fatalf("Kilo 自身配置不得被拒绝: %v", decision)
		}
	})
}
