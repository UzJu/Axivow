package runtime

import (
	"strings"
	"testing"
	"time"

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

// field-only 规则（不带 Detector）必须同时匹配「字段\x00分类」和该字段下的
// 嵌套路径，例如 field: tool_input 命中 tool_input.command 中的 secret。
func TestRuleFieldOnlyMatchesNestedPath(t *testing.T) {
	p := Policy{Version: "1", Mode: ModeBlock, Rules: []Rule{
		{ID: "tool-input-any", Priority: 10, Event: "PreToolUse", Field: "tool_input", Action: ActionDeny},
	}}
	hit := Decide(p, event("PreToolUse"), map[string]bool{"tool_input.command\x00secret.api_key": true})
	if hit.Action != ActionDeny {
		t.Fatalf("嵌套路径 tool_input.command 命中应阻断，得到 %q", hit.Action)
	}
	direct := Decide(p, event("PreToolUse"), map[string]bool{"tool_input\x00secret.api_key": true})
	if direct.Action != ActionDeny {
		t.Fatal("字段本身的分类命中应阻断")
	}
	for _, other := range []string{
		"tool_inputs.command\x00secret.api_key", // 更长的同名前缀不是该字段
		"tool_input_extra\x00secret.api_key",
		"prompt\x00secret.api_key",
	} {
		if d := Decide(p, event("PreToolUse"), map[string]bool{other: true}); d.Action == ActionDeny {
			t.Fatalf("键 %q 不属于 tool_input，不应阻断", other)
		}
	}
}

func TestDecideNoMatch(t *testing.T) {
	p := denyPolicy(ModeBlock, "PreToolUse")
	d := Decide(p, event("PreToolUse"), map[string]bool{}) // detector 未命中
	if d.Action != ActionAllow {
		t.Fatalf("检测器未命中不应阻断，得到 %q", d.Action)
	}
}

func redactPolicy(mode Mode) Policy {
	return Policy{
		Version:     "1",
		Mode:        mode,
		FailureMode: FailureModeOpen,
		Rules: []Rule{{
			ID: "r1", Priority: 100, Event: "PreToolUse", Field: "tool_input",
			Detector: "secret.api_key", Action: ActionRedact, Replacement: "[已脱敏:API_KEY]",
		}},
	}
}

func TestDecideRedact(t *testing.T) {
	// Observe：只记录 would_redact，不改写。
	d := Decide(redactPolicy(ModeObserve), event("PreToolUse"), map[string]bool{"tool_input\x00secret.api_key": true})
	if d.Action != ActionAllow || d.WouldAction != ActionRedact {
		t.Fatalf("Observe 下应为 allow+would_redact，得到 action=%q would=%q", d.Action, d.WouldAction)
	}
	if !strings.Contains(d.Reason, "未执行脱敏") {
		t.Fatalf("Observe 下 reason 应说明未执行脱敏: %q", d.Reason)
	}

	// Block + PreToolUse：唯一已验证的改写控制点，应返回 redact。
	d = Decide(redactPolicy(ModeBlock), event("PreToolUse"), map[string]bool{"tool_input.command\x00secret.api_key": true})
	if d.Action != ActionRedact {
		t.Fatalf("Block+PreToolUse 应执行 redact，得到 %q", d.Action)
	}
	if d.Replacement != "[已脱敏:API_KEY]" {
		t.Fatalf("应携带 replacement，得到 %q", d.Replacement)
	}

	// Block + 非 PreToolUse：即使策略绕过校验，也不得声称改写。
	p := Policy{Version: "1", Mode: ModeBlock, Rules: []Rule{{
		ID: "r1", Priority: 100, Event: "UserPromptSubmit",
		Detector: "secret.api_key", Action: ActionRedact, Replacement: "x",
	}}}
	d = Decide(p, event("UserPromptSubmit"), map[string]bool{
		"secret.api_key":           true,
		"prompt\x00secret.api_key": true,
	})
	if d.Action != ActionAllow || d.WouldAction != ActionRedact {
		t.Fatalf("非 PreToolUse 的 redact 应降级为 allow+would_redact，得到 action=%q would=%q", d.Action, d.WouldAction)
	}
}

func TestDecideExpiredPolicyFailOpen(t *testing.T) {
	// 过期 + failureMode=open：即使规则 deny 也必须降级为 Observe，不得阻断。
	p := denyPolicy(ModeBlock, "UserPromptSubmit")
	p.ExpiresAtUnixNano = time.Now().Add(-time.Minute).UnixNano()
	p.FailureMode = FailureModeOpen

	d := Decide(p, event("UserPromptSubmit"), map[string]bool{"secret.api_key": true})
	if d.Action != ActionAllow {
		t.Fatalf("过期策略 fail open 不应阻断，得到 %q", d.Action)
	}
	if d.WouldAction != "" {
		t.Fatalf("过期 fail open 不应评估原规则，得到 would_action=%q", d.WouldAction)
	}
	if !strings.Contains(d.Reason, "过期") || !strings.Contains(d.Reason, "open") {
		t.Fatalf("reason 应说明过期并 fail open，得到 %q", d.Reason)
	}
}

func TestDecideExpiredPolicyFailClosed(t *testing.T) {
	p := denyPolicy(ModeBlock, "UserPromptSubmit")
	p.ExpiresAtUnixNano = time.Now().Add(-time.Minute).UnixNano()
	p.FailureMode = FailureModeClosed

	for _, name := range []string{"UserPromptSubmit", "PreToolUse"} {
		d := Decide(p, event(name), map[string]bool{}) // 规则未命中也必须拒绝
		if d.Action != ActionDeny {
			t.Errorf("过期策略 fail closed 应在 %s 拒绝，得到 %q", name, d.Action)
		}
		if !strings.Contains(d.Reason, "策略已过期且 failureMode=closed") {
			t.Errorf("%s 的 reason 应明确过期与 closed，得到 %q", name, d.Reason)
		}
	}

	// 非同步控制点无法阻断，只能报告。
	d := Decide(p, event("PostToolUse"), map[string]bool{})
	if d.Action == ActionDeny {
		t.Fatal("PostToolUse 不支持同步阻断，不应返回 deny")
	}
	if d.WouldAction != ActionDeny {
		t.Fatalf("非同步控制点应报告 would_action=deny，得到 %q", d.WouldAction)
	}
}

func productEvent(name, product string) adapter.RuntimeEvent {
	return adapter.RuntimeEvent{NativeEventName: name, Product: adapter.ProductID(product)}
}

func TestPolicyProductsFilterEvents(t *testing.T) {
	p := denyPolicy(ModeBlock, "PreToolUse")
	p.Products = []string{"claude-code"}
	matches := map[string]bool{"secret.api_key": true}

	if d := Decide(p, productEvent("PreToolUse", "codex"), matches); d.Action == ActionDeny || d.WouldAction != "" {
		t.Fatalf("scope 外的产品不应评估规则，得到 %+v", d)
	}
	if d := Decide(p, productEvent("PreToolUse", "claude-code"), matches); d.Action != ActionDeny {
		t.Fatalf("scope 内的产品应正常阻断，得到 %+v", d)
	}
}

func TestCodexSynchronousControlIsProductScoped(t *testing.T) {
	// Codex PreToolUse 是 Codex adapter 已注册的同步控制点：可以返回 deny。
	p := denyPolicy(ModeBlock, "PreToolUse")
	p.Products = []string{"codex"}
	if d := Decide(p, productEvent("PreToolUse", "codex"), map[string]bool{"secret.api_key": true}); d.Action != ActionDeny {
		t.Fatalf("Codex PreToolUse 应可阻断，得到 %+v", d)
	}

	// Codex 的 Observe 事件（PostToolUse）仍不得阻断，只能报告。
	observe := denyPolicy(ModeBlock, "PostToolUse")
	observe.Products = []string{"codex"}
	d := Decide(observe, productEvent("PostToolUse", "codex"), map[string]bool{"secret.api_key": true})
	if d.Action == ActionDeny {
		t.Fatal("Codex PostToolUse 不支持同步阻断，不应返回 deny")
	}
	if d.WouldAction != ActionDeny {
		t.Fatalf("应报告 would_action=deny，得到 %+v", d)
	}
}

func TestCodexSynchronousControlPoints(t *testing.T) {
	// Codex 的 PermissionRequest 与 UserPromptSubmit 也是已验证的同步点。
	for _, name := range []string{"UserPromptSubmit", "PermissionRequest"} {
		p := denyPolicy(ModeBlock, name)
		p.Products = []string{"codex"}
		if d := Decide(p, productEvent(name, "codex"), map[string]bool{"secret.api_key": true}); d.Action != ActionDeny {
			t.Errorf("Codex %s 应可阻断，得到 %+v", name, d)
		}
		// 没有规则命中时不得产生决策，更不能阻断。
		d := Decide(p, productEvent(name, "codex"), map[string]bool{})
		if d.Action != ActionAllow || d.WouldAction != "" || d.RuleID != "" {
			t.Errorf("无规则命中时 Codex %s 不应产生决策，得到 %+v", name, d)
		}
	}
}

func TestCodexRedactOnlyAtPreToolUse(t *testing.T) {
	p := Policy{Version: "1", Mode: ModeBlock, Products: []string{"codex"}, Rules: []Rule{{
		ID: "r1", Priority: 100, Event: "PreToolUse", Field: "tool_input",
		Detector: "secret.api_key", Action: ActionRedact, Replacement: "x",
	}}}
	d := Decide(p, productEvent("PreToolUse", "codex"), map[string]bool{"tool_input\x00secret.api_key": true})
	if d.Action != ActionRedact {
		t.Fatalf("Codex PreToolUse 的 updatedInput 应可改写，得到 %+v", d)
	}

	// PostToolUse 只会替换工具结果、不撤销副作用，Axivow 不在此改写。
	post := p
	post.Rules = []Rule{{
		ID: "r2", Priority: 100, Event: "PostToolUse", Field: "tool_input",
		Detector: "secret.api_key", Action: ActionRedact, Replacement: "x",
	}}
	d = Decide(post, productEvent("PostToolUse", "codex"), map[string]bool{"tool_input\x00secret.api_key": true})
	if d.Action != ActionAllow || d.WouldAction != ActionRedact {
		t.Fatalf("Codex PostToolUse 不可改写，应为 allow+would_redact，得到 %+v", d)
	}
}

func TestDecideUnexpiredPolicyStillBlocks(t *testing.T) {
	p := denyPolicy(ModeBlock, "PreToolUse")
	p.ExpiresAtUnixNano = time.Now().Add(time.Hour).UnixNano()
	p.FailureMode = FailureModeClosed

	d := Decide(p, event("PreToolUse"), map[string]bool{"secret.api_key": true})
	if d.Action != ActionDeny {
		t.Fatalf("未过期策略应正常阻断，得到 %q", d.Action)
	}
}
