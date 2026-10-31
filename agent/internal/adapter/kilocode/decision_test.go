package kilocode

import (
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// TestObserveEventsProduceNoDecision 断言观察型事件不消费决策：stdout 为空，
// prepareDecision 返回 nil。chat.message/command.execute.before/event.*/plugin.loaded
// 都不应触发任何改写或阻断。
func TestObserveEventsProduceNoDecision(t *testing.T) {
	fixtures := []string{
		"plugin_loaded.json",
		"chat_message.json",
		"command_before.json",
		"experimental_compacting.json",
		"event_session_created.json",
		"event_session_status.json",
		"event_session_error.json",
		"event_session_compacted.json",
		"event_permission_asked.json",
		"event_permission_replied.json",
		"event_file_edited.json",
		"event_file_watcher.json",
		"event_command_executed.json",
	}
	for _, fixture := range fixtures {
		t.Run(fixture, func(t *testing.T) {
			event, err := ParseHookEvent(readFixture(t, fixture))
			if err != nil {
				t.Fatalf("ParseHookEvent: %v", err)
			}
			if _, out, _ := prepareDecision(event, runtime.Decision{}, runtime.DLPResult{}); out != nil {
				t.Fatalf("观察型事件 %s 不得产生决策: %+v", event.Event, *out)
			}
			spool := filepath.Join(t.TempDir(), "events.jsonl")
			stdout, err := runKiloHook(t, kiloObservePolicy(), readFixture(t, fixture), spool)
			if err != nil {
				t.Fatalf("HandleHook: %v", err)
			}
			if stdout != "" {
				t.Fatalf("观察型事件 %s 不得写 stdout 决策，实际 %q", event.Event, stdout)
			}
		})
	}
}

// TestDecisionEventsAlwaysReturnDecisionObject 断言两个决策型 hook 即使没有规则
// 也返回结构化 allow，插件据此明确“不改写”。
func TestDecisionEventsAlwaysReturnDecisionObject(t *testing.T) {
	for _, fixture := range []string{"tool_before.json", "tool_after.json"} {
		t.Run(fixture, func(t *testing.T) {
			spool := filepath.Join(t.TempDir(), "events.jsonl")
			stdout, err := runKiloHook(t, kiloObservePolicy(), readFixture(t, fixture), spool)
			if err != nil {
				t.Fatalf("HandleHook: %v", err)
			}
			decision := decodeDecision(t, stdout)
			if decision["decision"] != "allow" {
				t.Fatalf("无规则时应 allow: %v", decision)
			}
			if decision["args"] != nil || decision["output"] != nil {
				t.Fatalf("allow 的 args/output 必须为 null: %v", decision)
			}
			if decision["schema"] != decisionSchema {
				t.Fatalf("schema = %v", decision["schema"])
			}
		})
	}
}

// TestToolExecuteAfterRedactReturnsPayload 明确 tool.execute.after 虽然不是同步
// 阻断点，但属于可改写决策事件：命中 redact 时必须返回完整 output 替换对象。
func TestToolExecuteAfterRedactReturnsPayload(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	stdout, err := runKiloHook(t, kiloRedactPasswordPolicy(eventToolAfter, "tool_response"), readFixture(t, "tool_after.json"), spool)
	if err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	decision := decodeDecision(t, stdout)
	if decision["decision"] != "redact" {
		t.Fatalf("after 命中改写应返回 redact: %v", decision)
	}
	output, ok := decision["output"].(map[string]any)
	if !ok {
		t.Fatalf("redact 必须返回完整 output 替换对象: %v", decision["output"])
	}
	for _, key := range []string{"title", "output", "metadata"} {
		if _, exists := output[key]; !exists {
			t.Fatalf("替换 output 缺少 %s: %v", key, output)
		}
	}
	if decision["args"] != nil {
		t.Fatalf("after 决策的 args 必须为 null: %v", decision["args"])
	}
}
