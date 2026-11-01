package cursor

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// observeEvents 是契约中只观察、任何决策都必须输出空白的 14 个事件。
var observeEvents = []string{
	eventSessionStart, eventSessionEnd, eventPostToolUse,
	eventPostToolUseFailure, eventSubagentStop, eventAfterShellExecution,
	eventAfterMCPExecution, eventAfterFileEdit, eventPreCompact, eventStop,
	eventAfterAgentResponse, eventAfterAgentThought, eventAfterTabFileEdit,
	eventWorkspaceOpen,
}

func decodeOutput(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	if len(raw) == 0 {
		t.Fatal("期望有决策输出，实际 stdout 为空")
	}
	var out map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		t.Fatalf("决策输出不是有效 JSON: %v (%s)", err, raw)
	}
	return out
}

// assertOnlyKeys 断言对象只包含给定键，防止输出官方未提供的字段。
func assertOnlyKeys(t *testing.T, m map[string]any, keys ...string) {
	t.Helper()
	allowed := make(map[string]bool, len(keys))
	for _, k := range keys {
		allowed[k] = true
	}
	for k := range m {
		if !allowed[k] {
			t.Fatalf("输出包含非预期字段 %q: %v", k, m)
		}
	}
}

func writeDecisionJSON(t *testing.T, e HookEvent, d runtime.Decision, redacted json.RawMessage) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := writeDecision(&buf, e, d, redacted); err != nil {
		t.Fatalf("writeDecision 返回错误: %v", err)
	}
	return buf.Bytes()
}

func assertEmptyOutput(t *testing.T, e HookEvent, d runtime.Decision, redacted json.RawMessage) {
	t.Helper()
	if got := writeDecisionJSON(t, e, d, redacted); len(got) != 0 {
		t.Fatalf("%s 决策 %+v 应输出空，实际: %s", e.HookEventName, d, got)
	}
}

func TestWriteDecisionPreToolUse(t *testing.T) {
	e := loadFixture(t, "pre_tool_use")

	t.Run("allow-emits-nothing", func(t *testing.T) {
		assertEmptyOutput(t, e, runtime.Decision{}, nil)
	})
	t.Run("observe-redact-emits-nothing", func(t *testing.T) {
		assertEmptyOutput(t, e, runtime.Decision{
			Action:      runtime.ActionAllow,
			WouldAction: runtime.ActionRedact,
			Reason:      "Observe 模式，仅记录 would_redact",
		}, nil)
	})
	t.Run("observe-deny-emits-nothing", func(t *testing.T) {
		assertEmptyOutput(t, e, runtime.Decision{
			Action:      runtime.ActionAllow,
			WouldAction: runtime.ActionDeny,
			Reason:      "Observe 模式，仅记录",
		}, nil)
	})
	t.Run("deny", func(t *testing.T) {
		out := decodeOutput(t, writeDecisionJSON(t, e,
			runtime.Decision{Action: runtime.ActionDeny, Reason: "命中策略规则：r1"}, nil))
		assertOnlyKeys(t, out, "permission", "user_message")
		if out["permission"] != "deny" || out["user_message"] != "Axivow Security blocked: 命中策略规则：r1" {
			t.Fatalf("deny 输出错误: %v", out)
		}
	})
	t.Run("deny-without-reason-uses-fallback", func(t *testing.T) {
		out := decodeOutput(t, writeDecisionJSON(t, e, runtime.Decision{Action: runtime.ActionDeny}, nil))
		if out["permission"] != "deny" {
			t.Fatalf("permission = %v", out["permission"])
		}
		if msg, _ := out["user_message"].(string); msg == "" {
			t.Fatal("deny 必须带 user_message")
		}
	})
	t.Run("redact-allow-retains-complete-input", func(t *testing.T) {
		redacted := redactedToolInput(map[string]any{
			"command":     `grep -rn "[已脱敏:secret.api_key]" src/`,
			"description": "Search tracked sources for API keys",
			"timeout_ms":  json.Number("120000"),
		}, "")
		out := decodeOutput(t, writeDecisionJSON(t, e,
			runtime.Decision{Action: runtime.ActionRedact, Reason: "命中策略规则并执行脱敏：r1"}, redacted))
		assertOnlyKeys(t, out, "permission", "updated_input")
		if out["permission"] != "allow" {
			t.Fatalf("permission = %v", out["permission"])
		}
		updated, ok := out["updated_input"].(map[string]any)
		if !ok {
			t.Fatalf("updated_input = %#v", out["updated_input"])
		}
		if updated["command"] != `grep -rn "[已脱敏:secret.api_key]" src/` {
			t.Fatalf("command = %#v", updated["command"])
		}
		if updated["description"] != "Search tracked sources for API keys" {
			t.Fatalf("未改写字段 description 丢失: %#v", updated)
		}
		numberField(t, updated, "timeout_ms", "120000")
	})
	t.Run("redact-mcp-object-allowed", func(t *testing.T) {
		mcp := e
		mcp.ToolName = "mcp__github__search_code"
		mcp.ToolInput = json.RawMessage(`{"query":"repo:acme/api sk-","limit":10}`)
		redacted := redactedToolInput(map[string]any{
			"query": "repo:acme/api [已脱敏:secret.api_key]",
			"limit": json.Number("10"),
		}, "")
		out := decodeOutput(t, writeDecisionJSON(t, mcp, runtime.Decision{Action: runtime.ActionRedact}, redacted))
		if out["permission"] != "allow" {
			t.Fatalf("MCP 对象改写应 allow: %v", out)
		}
	})

	failures := []struct {
		name     string
		mutate   func(*HookEvent)
		redacted json.RawMessage
		marker   string
	}{
		{"nil-redacted", func(*HookEvent) {}, nil, "序列化"},
		{"empty-redacted", func(*HookEvent) {}, json.RawMessage(``), "序列化"},
		{"invalid-json", func(*HookEvent) {}, json.RawMessage(`{"command":`), "序列化"},
		{"non-object", func(*HookEvent) {}, json.RawMessage(`"allow-me"`), "对象"},
		{"missing-field", func(*HookEvent) {}, json.RawMessage(`{"command":"grep x"}`), "缺少"},
		{"shell-command-number", func(e *HookEvent) {}, json.RawMessage(`{"command":42,"description":"d","timeout_ms":1}`), "command"},
		{"missing-tool-name", func(e *HookEvent) { e.ToolName = "" }, json.RawMessage(`{"command":"grep x","description":"d","timeout_ms":1}`), "tool_name"},
		{"tool-input-not-object", func(e *HookEvent) { e.ToolInput = json.RawMessage(`"text"`) }, json.RawMessage(`{"command":"grep x","description":"d","timeout_ms":1}`), "对象"},
		{"tool-input-null", func(e *HookEvent) { e.ToolInput = json.RawMessage(`null`) }, json.RawMessage(`{"command":"grep x","description":"d","timeout_ms":1}`), "对象"},
	}
	for _, tc := range failures {
		t.Run(tc.name, func(t *testing.T) {
			ev := e
			tc.mutate(&ev)
			out := decodeOutput(t, writeDecisionJSON(t, ev,
				runtime.Decision{Action: runtime.ActionRedact, Reason: "rule-1"}, tc.redacted))
			assertOnlyKeys(t, out, "permission", "user_message")
			if out["permission"] != "deny" {
				t.Fatalf("redact 无法安全改写时必须 deny: %v", out)
			}
			msg, _ := out["user_message"].(string)
			if !strings.Contains(msg, tc.marker) {
				t.Fatalf("user_message 应说明无法改写 (%q): %q", tc.marker, msg)
			}
		})
	}

	t.Run("serialization-failure-denies", func(t *testing.T) {
		redacted := redactedToolInput(map[string]any{"command": func() {}}, "")
		if redacted != nil {
			t.Fatalf("不可序列化的输入应返回 nil: %s", redacted)
		}
		out := decodeOutput(t, writeDecisionJSON(t, e, runtime.Decision{Action: runtime.ActionRedact}, redacted))
		if out["permission"] != "deny" {
			t.Fatalf("序列化失败必须显式 deny: %v", out)
		}
	})
}

func TestWriteDecisionPermissionEvents(t *testing.T) {
	reason := "命中策略规则：block-subagent"
	cases := []struct {
		fixture string
		event   string
	}{
		{"subagent_start", eventSubagentStart},
		{"before_shell_execution", eventBeforeShellExecution},
		{"before_mcp_execution", eventBeforeMCPExecution},
		{"before_read_file", eventBeforeReadFile},
	}
	for _, tc := range cases {
		t.Run(tc.event, func(t *testing.T) {
			e := loadFixture(t, tc.fixture)
			out := decodeOutput(t, writeDecisionJSON(t, e,
				runtime.Decision{Action: runtime.ActionDeny, Reason: reason}, nil))
			assertOnlyKeys(t, out, "permission", "user_message")
			if out["permission"] != "deny" || out["user_message"] != "Axivow Security blocked: "+reason {
				t.Fatalf("%s deny 输出错误: %v", tc.event, out)
			}
			assertEmptyOutput(t, e, runtime.Decision{Action: runtime.ActionAllow}, nil)
		})
	}
}

func TestWriteDecisionBeforeTabFileReadHasNoUserMessage(t *testing.T) {
	e := loadFixture(t, "before_tab_file_read")
	out := decodeOutput(t, writeDecisionJSON(t, e,
		runtime.Decision{Action: runtime.ActionDeny, Reason: "命中策略规则：tab"}, nil))
	assertOnlyKeys(t, out, "permission")
	if out["permission"] != "deny" {
		t.Fatalf("permission = %v", out["permission"])
	}
	assertEmptyOutput(t, e, runtime.Decision{}, nil)
}

func TestWriteDecisionBeforeSubmitPrompt(t *testing.T) {
	e := loadFixture(t, "before_submit_prompt")
	out := decodeOutput(t, writeDecisionJSON(t, e,
		runtime.Decision{Action: runtime.ActionDeny, Reason: "命中策略规则：prompt"}, nil))
	assertOnlyKeys(t, out, "continue", "user_message")
	if out["continue"] != false || out["user_message"] != "Axivow Security blocked: 命中策略规则：prompt" {
		t.Fatalf("continue:false 输出错误: %v", out)
	}
	if _, ok := out["permission"]; ok {
		t.Fatal("beforeSubmitPrompt 不应输出 permission")
	}

	noReason := decodeOutput(t, writeDecisionJSON(t, e, runtime.Decision{Action: runtime.ActionDeny}, nil))
	if msg, _ := noReason["user_message"].(string); msg == "" {
		t.Fatal("beforeSubmitPrompt deny 必须带 user_message")
	}

	assertEmptyOutput(t, e, runtime.Decision{}, nil)
	assertEmptyOutput(t, e, runtime.Decision{Action: runtime.ActionAllow, WouldAction: runtime.ActionDeny}, nil)
}

func TestWriteDecisionObserveEventsAlwaysEmpty(t *testing.T) {
	for _, event := range observeEvents {
		t.Run(event, func(t *testing.T) {
			e := HookEvent{HookEventName: event}
			assertEmptyOutput(t, e, runtime.Decision{Action: runtime.ActionDeny, Reason: "rule"}, nil)
			assertEmptyOutput(t, e, runtime.Decision{Action: runtime.ActionRedact, Reason: "rule"},
				json.RawMessage(`{"command":"x"}`))
			assertEmptyOutput(t, e, runtime.Decision{}, nil)
		})
	}
}

func TestRedactedToolInput(t *testing.T) {
	t.Run("keeps-all-keys", func(t *testing.T) {
		input := map[string]any{
			"command":     `grep -rn "[已脱敏:secret.api_key]" src/`,
			"description": "Search tracked sources for API keys",
			"timeout_ms":  json.Number("120000"),
		}
		got := redactedToolInput(input, "***")
		var decoded map[string]any
		decodeUseNumber(t, got, &decoded)
		if len(decoded) != 3 {
			t.Fatalf("updated_input 必须保留全部未改写字段: %v", decoded)
		}
		if decoded["command"] != `grep -rn "***" src/` {
			t.Fatalf("replacement 未生效: %v", decoded["command"])
		}
		if decoded["description"] != "Search tracked sources for API keys" {
			t.Fatalf("description 被改写: %v", decoded)
		}
		numberField(t, decoded, "timeout_ms", "120000")
	})
	t.Run("rejects-non-object", func(t *testing.T) {
		for _, value := range []any{nil, "text", []any{"a"}, json.RawMessage(`{}`)} {
			if got := redactedToolInput(value, ""); got != nil {
				t.Fatalf("非对象 %T 应返回 nil: %s", value, got)
			}
		}
	})
	t.Run("marshal-failure-returns-nil", func(t *testing.T) {
		if got := redactedToolInput(map[string]any{"bad": func() {}}, ""); got != nil {
			t.Fatalf("不可序列化应返回 nil: %s", got)
		}
	})
}

// TestPreToolUseRedactAfterDLP 验证 redact 基于 DLP 脱敏后的完整 tool_input：
// 被改写的键替换为占位符，未命中的字段原样保留。
func TestPreToolUseRedactAfterDLP(t *testing.T) {
	data := readFixture(t, "pre_tool_use")
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil {
		t.Fatalf("准备夹具失败: %v", err)
	}
	obj["tool_input"] = map[string]any{
		"command":     `grep -rn "sk-0123456789abcdefghij" src/`,
		"description": "Search tracked sources for API keys",
		"timeout_ms":  120000,
	}
	data, err := json.Marshal(obj)
	if err != nil {
		t.Fatalf("编码夹具失败: %v", err)
	}
	e, err := parseHookEvent(data)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	ev := normalize(e)
	dlp := runtime.ScrubFieldsWithFor(runtime.DefaultDetectorSet(), productID, ev.Fields)
	if !dlp.Matches["secret.api_key"] {
		t.Fatalf("夹具应命中 secret.api_key: %v", dlp.Matches)
	}
	input, ok := dlp.Fields["tool_input"].(map[string]any)
	if !ok {
		t.Fatalf("脱敏后的 tool_input = %#v", dlp.Fields["tool_input"])
	}
	redacted := redactedToolInput(input, "")
	out := decodeOutput(t, writeDecisionJSON(t, e,
		runtime.Decision{Action: runtime.ActionRedact, Reason: "rule-1"}, redacted))
	if out["permission"] != "allow" {
		t.Fatalf("permission = %v", out["permission"])
	}
	updated, _ := out["updated_input"].(map[string]any)
	command, _ := updated["command"].(string)
	if strings.Contains(command, "sk-0123456789abcdefghij") {
		t.Fatalf("command 仍含原始密钥: %q", command)
	}
	if !strings.Contains(command, "[已脱敏:") {
		t.Fatalf("command 未写入脱敏占位符: %q", command)
	}
	if updated["description"] != "Search tracked sources for API keys" {
		t.Fatalf("未改写字段 description 丢失: %#v", updated)
	}
	numberField(t, updated, "timeout_ms", "120000")
}
