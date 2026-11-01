package runtime

import (
	"testing"
)

func TestOpenClawCatalogRegistersP0Events(t *testing.T) {
	want := []string{
		"after_compaction", "after_tool_call", "agent_end", "before_agent_run",
		"before_compaction", "before_tool_call", "llm_input", "llm_output",
		"message_received", "message_sent", "session_end", "session_start",
		"subagent_ended", "subagent_spawned",
	}
	registered := registeredEvents(t, "openclaw")
	if len(registered) != len(want) {
		t.Fatalf("OpenClaw 事件目录应有 %d 个 P0 事件，得到 %d: %v", len(want), len(registered), registered)
	}
	seen := make(map[string]bool, len(registered))
	for _, name := range registered {
		seen[name] = true
	}
	for _, name := range want {
		if !seen[name] {
			t.Errorf("OpenClaw 事件目录缺少 %s", name)
		}
		if !knownEventForAnyProduct(name) {
			t.Errorf("OpenClaw 事件 %s 应可被策略引用", name)
		}
	}
	for _, unverified := range []string{
		"before_prompt_build", "agent_turn_prepare", "before_channel_ingress",
		"message_sending", "reply_payload_sending", "tool_result_persist",
		"before_message_write",
	} {
		if seen[unverified] {
			t.Errorf("未实机验证的事件 %s 不得进入 P0 事件目录", unverified)
		}
	}
}

func TestOpenClawSynchronousEvents(t *testing.T) {
	got := synchronousEvents(t, "openclaw")
	want := []string{"before_agent_run", "before_tool_call"}
	if len(got) != len(want) {
		t.Fatalf("OpenClaw 同步控制点应为 %v，得到 %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("OpenClaw 同步控制点应为 %v，得到 %v", want, got)
		}
	}
	for _, name := range []string{"after_tool_call", "llm_input", "message_received", "session_end"} {
		if synchronousEventForProduct("openclaw", name) {
			t.Errorf("OpenClaw 事件 %s 不是同步控制点", name)
		}
	}
}

func TestOpenClawRedactableEvents(t *testing.T) {
	if !redactableEventForProduct("openclaw", "before_tool_call") {
		t.Fatal("OpenClaw before_tool_call 应可改写参数")
	}
	for _, name := range []string{"before_agent_run", "after_tool_call", "llm_input", "message_sent"} {
		if redactableEventForProduct("openclaw", name) {
			t.Errorf("OpenClaw 事件 %s 不可改写", name)
		}
	}
}

func TestOpenClawPolicyScopeExposedRule(t *testing.T) {
	// R11：未限定 scope.products 的策略只按“暴露该事件的已注册产品”判定。
	// OpenClaw 专属同步点/可改写点因此无 scope 时可用；指针指向其他产品
	// （如 Codex）时仍不得继承。
	if !synchronousEventForScope("before_tool_call", nil) {
		t.Fatal("未限定 products 时 before_tool_call 应仅因 OpenClaw 暴露而可同步")
	}
	if !synchronousEventForScope("before_tool_call", []string{"openclaw"}) {
		t.Fatal("products: [openclaw] 时应允许 before_tool_call 阻断")
	}
	if synchronousEventForScope("before_tool_call", []string{"codex"}) {
		t.Fatal("Codex 不应继承 OpenClaw 的同步点")
	}
	if !redactableEventForScope("before_tool_call", nil) {
		t.Fatal("未限定 products 时 before_tool_call 应仅因 OpenClaw 暴露而可改写")
	}
	if !redactableEventForScope("before_tool_call", []string{"openclaw"}) {
		t.Fatal("products: [openclaw] 时应允许 before_tool_call 改写")
	}
	if redactableEventForScope("before_tool_call", []string{"codex"}) {
		t.Fatal("Codex 不应继承 OpenClaw 的可改写点")
	}
}

func TestOpenClawKnownFieldNames(t *testing.T) {
	names := KnownFieldNamesFor("openclaw")
	if len(names) == 0 {
		t.Fatal("OpenClaw 必须报告实际会产生的字段集合")
	}
	seen := make(map[string]bool, len(names))
	for _, name := range names {
		seen[name] = true
	}
	for _, want := range []string{
		"session_key", "agent_id", "run_id", "tool_name", "tool_call_id",
		"tool_input", "tool_result", "prompt", "system_prompt", "history",
		"content", "from", "to", "channel_id", "success", "error",
		"duration_ms", "reason", "message_count", "model", "provider",
		"usage", "workspace_dir", "trigger",
	} {
		if !seen[want] {
			t.Errorf("OpenClaw 字段表缺少 %s", want)
		}
	}
	for _, claudeOnly := range []string{"permission_mode", "transcript_path", "tool_use_id"} {
		if seen[claudeOnly] {
			t.Errorf("OpenClaw 字段表不应包含 Claude/Codex 专属字段 %s", claudeOnly)
		}
	}
}

func TestOpenClawSurfaceUnknownWithoutEvidence(t *testing.T) {
	if got := DetectSurfaceFor("openclaw"); got != "unknown" {
		t.Fatalf("没有运行表面证据时应返回 unknown，得到 %q", got)
	}
}

func TestOpenClawDecisionLabels(t *testing.T) {
	cases := []struct {
		name       string
		d          Decision
		wantAction string
		wantStatus string
	}{
		{"block", Decision{Action: ActionDeny}, "denied", "emitted_block"},
		{"rewrite", Decision{Action: ActionRedact}, "redacted", "emitted_rewrite"},
		{"would block", Decision{WouldAction: ActionDeny}, "would_block", "not_applied"},
		{"would rewrite", Decision{WouldAction: ActionRedact}, "would_redact", "not_applied"},
		{"无动作", Decision{}, "detected", "not_applied"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			action, status := DecisionLabelsFor("openclaw", tc.d)
			if action != tc.wantAction || status != tc.wantStatus {
				t.Fatalf("得到 (%q, %q)，期望 (%q, %q)", action, status, tc.wantAction, tc.wantStatus)
			}
			if status == "enforced" {
				t.Fatal("OpenClaw 不得声称 enforced")
			}
		})
	}
}
