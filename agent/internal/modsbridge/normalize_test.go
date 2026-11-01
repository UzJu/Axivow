package modsbridge

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestNormalizedEventName(t *testing.T) {
	cases := map[string]string{
		"tool.describe": EventToolDescribe,
		"tool.call":     EventToolCall,
		"tool.check":    EventToolCheck,
		"turn.start":    EventTurnStart,
		"turn.step":     EventTurnStep,
		"turn.complete": EventTurnComplete,
		"agent.spawn":   EventAgentSpawn,
		"session.usage": EventSessionUsage,
		"prompt.submit": "ModsPromptSubmit",
		"prompt.read":   "ModsPromptRead",
		"session.start": "session.start",
		"tool.register": "tool.register",
		"prompt.":       "prompt.",
		"prompt.a.b":    "prompt.a.b",
	}
	for input, want := range cases {
		if got := NormalizedEventName(input); got != want {
			t.Errorf("NormalizedEventName(%q) = %q，期望 %q", input, got, want)
		}
	}
}

func TestParseEventEnvelope(t *testing.T) {
	body, err := json.Marshal(map[string]any{
		"schema":       "axivow.claudecode.mods/v1",
		"event":        "tool.describe",
		"sessionId":    "session-1",
		"observedAt":   "2026-11-01T12:00:00Z",
		"payload":      map[string]any{"tool": "mcp__github__search", "provider": "github", "unknown": "kept"},
		"diagnostics":  []any{"ok"},
		"truncated":    true,
		"payloadChars": 12345,
		"coalesced":    2,
	})
	if err != nil {
		t.Fatal(err)
	}
	parsed := ParseEvent("tool.describe", body)
	if !parsed.Valid || parsed.SessionID != "session-1" {
		t.Fatalf("解析结果 = %+v", parsed)
	}
	if parsed.Payload["tool"] != "mcp__github__search" || parsed.Payload["unknown"] != "kept" {
		t.Fatalf("payload 未保留: %+v", parsed.Payload)
	}
	if len(parsed.Diagnostics) != 1 || !parsed.Truncated || parsed.PayloadChars != 12345 || parsed.Coalesced != 2 {
		t.Fatalf("信封元数据 = %+v", parsed)
	}
	if parsed.Envelope["schema"] != "axivow.claudecode.mods/v1" {
		t.Fatalf("完整信封未保留: %+v", parsed.Envelope)
	}
}

func TestParseEventFallsBackToTopLevel(t *testing.T) {
	body := []byte(`{"event":"tool.call","session_id":"s-2","tool":"Bash","unknown":{"x":1}}`)
	parsed := ParseEvent("tool.call", body)
	if !parsed.Valid || parsed.SessionID != "s-2" {
		t.Fatalf("解析结果 = %+v", parsed)
	}
	if parsed.Payload["tool"] != "Bash" {
		t.Fatalf("无 payload 时应回退顶层: %+v", parsed.Payload)
	}
	if _, ok := parsed.Payload["unknown"]; !ok {
		t.Fatal("未知字段不应丢弃")
	}
}

func TestParseEventInvalid(t *testing.T) {
	for _, body := range []string{``, `{`, `null`, `[]`} {
		parsed := ParseEvent("tool.call", []byte(body))
		if parsed.Valid {
			t.Fatalf("%q 不应解析为有效信封", body)
		}
		if parsed.Envelope == nil || parsed.Payload == nil {
			t.Fatalf("%q 应返回空映射而不是 nil", body)
		}
	}
}

func TestRegisterJSToolDescribeDedupesByTool(t *testing.T) {
	source, err := os.ReadFile("../../mods/claude-code/hooks/register.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(source)
	for _, want := range []string{
		"toolDescribeKey",
		"toolDescribeFingerprint",
		"MAX_TOOL_DESCRIBE_KEYS",
		"on('tool.describe', async ($, e, next) => { sendToolDescribe($, e); return next(e); })",
	} {
		if !strings.Contains(js, want) {
			t.Fatalf("register.js 缺少 tool.describe 去重实现 %q", want)
		}
	}
	if strings.Contains(js, "sendThrottled($, 'tool.describe'") {
		t.Fatal("tool.describe 不得按事件名整体节流（会丢同批工具）")
	}
}
