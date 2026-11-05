package modsbridge

import (
	"encoding/json"
	"os"
	"path/filepath"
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

func TestParseEventIdentity(t *testing.T) {
	home := t.TempDir()
	body, err := json.Marshal(map[string]any{
		"schema":    "axivow.claudecode.mods/v2",
		"event":     "session.start",
		"sessionId": "session-1",
		"identity":  map[string]any{"home": home, "os_user_id": "501"},
		"payload":   map[string]any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	parsed := ParseEvent("session.start", body)
	if !parsed.Identity.Present {
		t.Fatal("identity 块存在时 Present 应为 true")
	}
	if parsed.Identity.Home != filepath.Clean(home) {
		t.Fatalf("home = %q，期望 %q", parsed.Identity.Home, filepath.Clean(home))
	}
	if parsed.Identity.OSUserID != "501" {
		t.Fatalf("os_user_id = %q", parsed.Identity.OSUserID)
	}
	if parsed.Identity.HomeInvalid || parsed.Identity.OSUserIDInvalid {
		t.Fatalf("合法身份不应标记 invalid: %+v", parsed.Identity)
	}
}

func TestParseEventLegacyEnvelopeHasNoIdentity(t *testing.T) {
	body := []byte(`{"schema":"axivow.claudecode.mods/v1","event":"tool.call","sessionId":"s-1","payload":{"tool":"Bash"}}`)
	parsed := ParseEvent("tool.call", body)
	if parsed.Identity.Present {
		t.Fatalf("旧版信封不应有 identity 块: %+v", parsed.Identity)
	}
	if parsed.Identity.Home != "" || parsed.Identity.OSUserID != "" {
		t.Fatalf("旧版信封不得推导身份: %+v", parsed.Identity)
	}
}

func TestParseEventIdentityEmptyMeansNotObserved(t *testing.T) {
	body := []byte(`{"event":"tool.call","identity":{"home":null,"os_user_id":null},"payload":{}}`)
	parsed := ParseEvent("tool.call", body)
	if !parsed.Identity.Present {
		t.Fatal("显式 identity 块（即使值为 null）应标记 Present")
	}
	if parsed.Identity.Home != "" || parsed.Identity.OSUserID != "" {
		t.Fatalf("null 身份字段不应变成空串以外的值: %+v", parsed.Identity)
	}
	if parsed.Identity.HomeInvalid || parsed.Identity.OSUserIDInvalid {
		t.Fatalf("null 表示未观察，不是非法值: %+v", parsed.Identity)
	}
}

func TestParseEventIdentityRejectsInvalidValues(t *testing.T) {
	cases := []struct {
		name     string
		identity map[string]any
		check    func(t *testing.T, identity Identity)
	}{
		{
			name:     "relative home",
			identity: map[string]any{"home": "relative/home"},
			check: func(t *testing.T, identity Identity) {
				if !identity.HomeInvalid || identity.Home != "" {
					t.Fatalf("相对路径 home 应标 invalid: %+v", identity)
				}
			},
		},
		{
			name:     "oversize home",
			identity: map[string]any{"home": "/" + strings.Repeat("a", MaxHomePathChars)},
			check: func(t *testing.T, identity Identity) {
				if !identity.HomeInvalid {
					t.Fatalf("超长 home 应标 invalid: %+v", identity)
				}
			},
		},
		{
			name:     "oversize uid",
			identity: map[string]any{"os_user_id": strings.Repeat("1", 65)},
			check: func(t *testing.T, identity Identity) {
				if !identity.OSUserIDInvalid || identity.OSUserID != "" {
					t.Fatalf("超长 os_user_id 应标 invalid: %+v", identity)
				}
			},
		},
		{
			name:     "uid with spaces",
			identity: map[string]any{"os_user_id": "501 root"},
			check: func(t *testing.T, identity Identity) {
				if !identity.OSUserIDInvalid {
					t.Fatalf("含空格的 os_user_id 应标 invalid: %+v", identity)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body, err := json.Marshal(map[string]any{
				"event":    "tool.call",
				"identity": tc.identity,
				"payload":  map[string]any{},
			})
			if err != nil {
				t.Fatal(err)
			}
			parsed := ParseEvent("tool.call", body)
			if !parsed.Identity.Present {
				t.Fatal("identity 块存在时 Present 应为 true")
			}
			tc.check(t, parsed.Identity)
		})
	}
}

func TestParseEventIdentityWrongShapeIsPresent(t *testing.T) {
	// 键存在但形状不对时应视为新信封的身份缺口，而不是 legacy。
	for _, body := range []string{
		`{"event":"tool.call","identity":"unknown","payload":{}}`,
		`{"event":"tool.call","identity":null,"payload":{}}`,
	} {
		parsed := ParseEvent("tool.call", []byte(body))
		if !parsed.Identity.Present {
			t.Fatalf("%s 应保留 identity 键存在的事实", body)
		}
		if parsed.Identity.Home != "" || parsed.Identity.OSUserID != "" {
			t.Fatalf("%s 不应推导身份: %+v", body, parsed.Identity)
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
