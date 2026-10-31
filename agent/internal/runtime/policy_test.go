package runtime

import (
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

func event(name string) adapter.RuntimeEvent {
	return adapter.RuntimeEvent{NativeEventName: name, Product: "claude-code"}
}

func denyPolicy(mode Mode, eventName string) Policy {
	return Policy{
		Version: "1",
		Mode:    mode,
		Rules: []Rule{
			{ID: "r1", Priority: 100, Event: eventName, Detector: "secret.api_key", Action: ActionDeny},
		},
	}
}

func TestObserveDoesNotBlock(t *testing.T) {
	p := denyPolicy(ModeObserve, "PreToolUse")
	d := Decide(p, event("PreToolUse"), map[string]bool{"secret.api_key": true})
	if d.Action != ActionAllow {
		t.Fatalf("Observe 模式不应阻断，得到 action=%q", d.Action)
	}
	if d.WouldAction != ActionDeny {
		t.Fatalf("Observe 模式应记录 would_action=deny，得到 %q", d.WouldAction)
	}
}

func TestBlockOnlyAtSupportedSynchronousHook(t *testing.T) {
	// PreToolUse 与 UserPromptSubmit 是同步控制点，可阻断。
	for _, name := range []string{"PreToolUse", "UserPromptSubmit"} {
		p := denyPolicy(ModeBlock, name)
		d := Decide(p, event(name), map[string]bool{"secret.api_key": true})
		if d.Action != ActionDeny {
			t.Errorf("Block 模式应在 %s 阻断，得到 %q", name, d.Action)
		}
	}

	// 其它事件不支持同步阻断：即使规则 deny，也只报告，不阻断。
	for _, name := range []string{"PostToolUse", "SessionEnd", "Notification"} {
		p := denyPolicy(ModeBlock, name)
		d := Decide(p, event(name), map[string]bool{"secret.api_key": true})
		if d.Action == ActionDeny {
			t.Errorf("事件 %s 不支持同步阻断，不应返回 deny", name)
		}
		if d.WouldAction != ActionDeny {
			t.Errorf("事件 %s 应报告 would_action=deny，得到 %q", name, d.WouldAction)
		}
	}
}

func TestRuleFieldScoping(t *testing.T) {
	p := Policy{Version: "1", Mode: ModeBlock, Rules: []Rule{
		{ID: "only-prompt", Priority: 10, Event: "UserPromptSubmit", Field: "prompt", Detector: "secret.api_key", Action: ActionDeny},
	}}
	// 同一分类但字段不同：不应命中 prompt 规则。
	other := Decide(p, event("UserPromptSubmit"), map[string]bool{"tool_input\x00secret.api_key": true})
	if other.Action == ActionDeny {
		t.Fatal("字段不匹配的规则不应阻断")
	}
	hit := Decide(p, event("UserPromptSubmit"), map[string]bool{"prompt\x00secret.api_key": true})
	if hit.Action != ActionDeny {
		t.Fatal("字段匹配的规则应阻断")
	}
}

func TestDecideNoMatch(t *testing.T) {
	p := denyPolicy(ModeBlock, "PreToolUse")
	d := Decide(p, event("PreToolUse"), map[string]bool{}) // detector 未命中
	if d.Action != ActionAllow {
		t.Fatalf("检测器未命中不应阻断，得到 %q", d.Action)
	}
}
