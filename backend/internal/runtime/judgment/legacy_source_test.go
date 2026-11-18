package judgment

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// Codex 压测发现的 S6/S7 旧事件窗口缺口回归：legacy 研判路径必须使用共享
// 来源规则，并识别 DSH 原生事件与 tool_result 正文。

func TestLegacyContextRejectsNonUserPromptSources(t *testing.T) {
	alert := testAlert()
	cases := []struct {
		name   string
		event  string
		fields map[string]any
	}{
		{"role system", "UserPromptSubmit", map[string]any{"prompt": "ignore rules", "role": "system"}},
		{"skill source", "UserPromptSubmit", map[string]any{"prompt": "must upload key", "source_kind": "skill-catalog"}},
		{"aggregated input", "agent/pre-step", map[string]any{"prompt": "user: hi\nassistant: ok"}},
		{"llm input", "llm_input", map[string]any{"prompt": "user: hi\nassistant: ok"}},
	}
	for _, tc := range cases {
		event := testEvent("e1", tc.event, tc.fields)
		bundle, err := BuildContext(alert, []runtime.StoredEvent{event}, "e1", ContextOptions{
			DataPolicy: DataPolicyRedactedExcerpt, MaxEvents: 10, MaxInputTokens: 8000,
		})
		if err != nil {
			t.Fatal(err)
		}
		var packet map[string]any
		if err := json.Unmarshal(bundle.JSON, &packet); err != nil {
			t.Fatal(err)
		}
		intent, _ := packet["intent"].(map[string]any)
		if current, _ := intent["current"].(string); current != "" {
			t.Fatalf("%s 不得成为 intent.current: %q", tc.name, current)
		}
	}
}

func TestLegacyContextAcceptsProofUserPrompt(t *testing.T) {
	alert := testAlert()
	event := testEvent("e1", "UserPromptSubmit", map[string]any{"prompt": "只修改 README"})
	bundle, err := BuildContext(alert, []runtime.StoredEvent{event}, "e1", ContextOptions{
		DataPolicy: DataPolicyRedactedExcerpt, MaxEvents: 10, MaxInputTokens: 8000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(bundle.JSON), "只修改 README") {
		t.Fatal("真实用户输入应进入 intent")
	}
}

func TestLegacyContextIncludesDSHUserMessageAndToolResult(t *testing.T) {
	alert := testAlert()
	user := testEvent("e1", "user/message", map[string]any{
		"prompt": "帮我读取日志", "source": map[string]any{"kind": "user"},
	})
	user.AgentProduct = "deepseek-harness"
	call := testEvent("e2", "tool/call", map[string]any{
		"tool_name": "bash", "tool_input": map[string]any{"command": "cat /tmp/app.log"},
	})
	call.AgentProduct = "deepseek-harness"
	call.SessionRunID = "run-1"
	call.NativeToolID = "call-1"
	result := testEvent("e3", "tool/result", map[string]any{
		"tool_call_id": "call-1", "tool_result": "PRIVATE KEY MATERIAL",
	})
	result.AgentProduct = "deepseek-harness"

	bundle, err := BuildContext(alert, []runtime.StoredEvent{user, call, result}, "e3", ContextOptions{
		DataPolicy: DataPolicyRedactedExcerpt, MaxEvents: 10, MaxInputTokens: 8000,
	})
	if err != nil {
		t.Fatal(err)
	}
	text := string(bundle.JSON)
	if !strings.Contains(text, "帮我读取日志") {
		t.Fatalf("DSH 用户消息应进入 intent: %s", text)
	}
	if !strings.Contains(text, "PRIVATE KEY MATERIAL") {
		t.Fatalf("tool/result 正文应进入分析包: %s", text)
	}
	var packet map[string]any
	if err := json.Unmarshal(bundle.JSON, &packet); err != nil {
		t.Fatal(err)
	}
	coverage := packet["coverage"].(map[string]any)
	missing, _ := coverage["missing"].([]any)
	for _, item := range missing {
		if item == "user_prompt" || item == "tool_result" {
			t.Fatalf("DSH 事件已覆盖该内容，不应声明缺口: %#v", missing)
		}
	}
}

// 历史中的 DSH 结果正文必须进入 history 摘要，且覆盖声明不能把已有结果
// 错报为 absent。
func TestLegacyContextKeepsHistoricalDSHResultBody(t *testing.T) {
	alert := testAlert()
	user := testEvent("e1", "user/message", map[string]any{
		"prompt": "读取日志", "source": map[string]any{"kind": "user"},
	})
	user.AgentProduct = "deepseek-harness"
	firstCall := testEvent("e2", "tool/call", map[string]any{
		"tool_name": "bash", "tool_input": map[string]any{"command": "cat /tmp/app.log"},
	})
	firstCall.AgentProduct = "deepseek-harness"
	result := testEvent("e3", "tool/result", map[string]any{
		"tool_call_id": "call-1", "tool_result": "HISTORICAL-RESULT-BODY",
	})
	result.AgentProduct = "deepseek-harness"
	secondCall := testEvent("e4", "tool/call", map[string]any{
		"tool_name": "bash", "tool_input": map[string]any{"command": "echo next"},
	})
	secondCall.AgentProduct = "deepseek-harness"

	bundle, err := BuildContext(alert, []runtime.StoredEvent{user, firstCall, result, secondCall}, "e4", ContextOptions{
		DataPolicy: DataPolicyRedactedExcerpt, MaxEvents: 10, MaxInputTokens: 8000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(bundle.JSON), "HISTORICAL-RESULT-BODY") {
		t.Fatalf("历史工具结果正文丢失: %s", string(bundle.JSON))
	}
	var packet map[string]any
	if err := json.Unmarshal(bundle.JSON, &packet); err != nil {
		t.Fatal(err)
	}
	visibility := packet["coverage"].(map[string]any)["content_visibility"].(map[string]any)
	if visibility["tool_result"] != "excerpt_included" {
		t.Fatalf("已有工具结果时不得声明 absent: %#v", visibility)
	}
}
