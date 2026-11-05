package cursor

import (
	"bytes"
	"encoding/json"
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

func writeDecisionJSON(t *testing.T, e HookEvent, d runtime.Decision) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := writeDecision(&buf, e, d); err != nil {
		t.Fatalf("writeDecision 返回错误: %v", err)
	}
	return buf.Bytes()
}

func assertEmptyOutput(t *testing.T, e HookEvent, d runtime.Decision) {
	t.Helper()
	if got := writeDecisionJSON(t, e, d); len(got) != 0 {
		t.Fatalf("%s 决策 %+v 应输出空，实际: %s", e.HookEventName, d, got)
	}
}

func TestWriteDecisionPreToolUse(t *testing.T) {
	e := loadFixture(t, "pre_tool_use")

	t.Run("allow-emits-nothing", func(t *testing.T) {
		assertEmptyOutput(t, e, runtime.Decision{})
	})
	t.Run("observe-deny-emits-nothing", func(t *testing.T) {
		assertEmptyOutput(t, e, runtime.Decision{
			Action:      runtime.ActionAllow,
			WouldAction: runtime.ActionDeny,
			Reason:      "Observe 模式，仅记录",
		})
	})
	t.Run("deny", func(t *testing.T) {
		out := decodeOutput(t, writeDecisionJSON(t, e,
			runtime.Decision{Action: runtime.ActionDeny, Reason: "命中策略规则：r1"}))
		assertOnlyKeys(t, out, "permission", "user_message")
		if out["permission"] != "deny" || out["user_message"] != "Axivow Security blocked: 命中策略规则：r1" {
			t.Fatalf("deny 输出错误: %v", out)
		}
	})
	t.Run("deny-without-reason-uses-fallback", func(t *testing.T) {
		out := decodeOutput(t, writeDecisionJSON(t, e, runtime.Decision{Action: runtime.ActionDeny}))
		if out["permission"] != "deny" {
			t.Fatalf("permission = %v", out["permission"])
		}
		if msg, _ := out["user_message"].(string); msg == "" {
			t.Fatal("deny 必须带 user_message")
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
				runtime.Decision{Action: runtime.ActionDeny, Reason: reason}))
			assertOnlyKeys(t, out, "permission", "user_message")
			if out["permission"] != "deny" || out["user_message"] != "Axivow Security blocked: "+reason {
				t.Fatalf("%s deny 输出错误: %v", tc.event, out)
			}
			assertEmptyOutput(t, e, runtime.Decision{Action: runtime.ActionAllow})
		})
	}
}

func TestWriteDecisionBeforeTabFileReadHasNoUserMessage(t *testing.T) {
	e := loadFixture(t, "before_tab_file_read")
	out := decodeOutput(t, writeDecisionJSON(t, e,
		runtime.Decision{Action: runtime.ActionDeny, Reason: "命中策略规则：tab"}))
	assertOnlyKeys(t, out, "permission")
	if out["permission"] != "deny" {
		t.Fatalf("permission = %v", out["permission"])
	}
	assertEmptyOutput(t, e, runtime.Decision{})
}

func TestWriteDecisionBeforeSubmitPrompt(t *testing.T) {
	e := loadFixture(t, "before_submit_prompt")
	out := decodeOutput(t, writeDecisionJSON(t, e,
		runtime.Decision{Action: runtime.ActionDeny, Reason: "命中策略规则：prompt"}))
	assertOnlyKeys(t, out, "continue", "user_message")
	if out["continue"] != false || out["user_message"] != "Axivow Security blocked: 命中策略规则：prompt" {
		t.Fatalf("continue:false 输出错误: %v", out)
	}
	if _, ok := out["permission"]; ok {
		t.Fatal("beforeSubmitPrompt 不应输出 permission")
	}

	noReason := decodeOutput(t, writeDecisionJSON(t, e, runtime.Decision{Action: runtime.ActionDeny}))
	if msg, _ := noReason["user_message"].(string); msg == "" {
		t.Fatal("beforeSubmitPrompt deny 必须带 user_message")
	}

	assertEmptyOutput(t, e, runtime.Decision{})
	assertEmptyOutput(t, e, runtime.Decision{Action: runtime.ActionAllow, WouldAction: runtime.ActionDeny})
}

func TestWriteDecisionObserveEventsAlwaysEmpty(t *testing.T) {
	for _, event := range observeEvents {
		t.Run(event, func(t *testing.T) {
			e := HookEvent{HookEventName: event}
			assertEmptyOutput(t, e, runtime.Decision{Action: runtime.ActionDeny, Reason: "rule"})
			assertEmptyOutput(t, e, runtime.Decision{})
		})
	}
}
