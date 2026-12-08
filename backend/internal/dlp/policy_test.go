package dlp

import (
	"slices"
	"testing"
)

func testDetectors(t *testing.T) []Detector {
	t.Helper()
	merged, err := MergeBuiltins(nil)
	if err != nil {
		t.Fatalf("MergeBuiltins: %v", err)
	}
	return merged
}

func TestKnownEventsForProduct(t *testing.T) {
	cases := []struct {
		product     string
		events      int
		synchronous int
	}{
		{"claude-code", 33, 5},
		{"codex", 12, 3},
		{"cursor", 21, 7},
		{"deepseek-harness", 17, 2},
	}
	for _, tc := range cases {
		if got := len(KnownEventsFor(tc.product)); got != tc.events {
			t.Fatalf("%s 事件数量 = %d，期望 %d", tc.product, got, tc.events)
		}
		if got := len(SynchronousEventsFor(tc.product)); got != tc.synchronous {
			t.Fatalf("%s 同步事件数量 = %d，期望 %d", tc.product, got, tc.synchronous)
		}
	}

	cursor := KnownEventsFor("cursor")
	for _, event := range cursor {
		if event == "PreToolUse" {
			t.Fatal("cursor 目录不应包含其他产品的 PascalCase 名称")
		}
	}
	if cursor[0] != "sessionStart" {
		t.Fatalf("cursor 目录首项 = %q，期望 sessionStart", cursor[0])
	}
	cursor[0] = "mutated"
	if KnownEventsFor("cursor")[0] == "mutated" {
		t.Fatal("KnownEventsFor 应返回副本")
	}

	if got := KnownEventsFor("not-a-product"); got != nil {
		t.Fatalf("未知产品事件目录 = %v，期望 nil", got)
	}
	if got := SynchronousEventsFor("not-a-product"); got != nil {
		t.Fatalf("未知产品同步目录 = %v，期望 nil", got)
	}
}

func TestLegacyKnownEventsRemainClaudeCode(t *testing.T) {
	legacy := KnownEvents()
	want := KnownEventsFor("claude-code")
	if len(legacy) != len(want) {
		t.Fatalf("KnownEvents 长度 = %d，期望 %d", len(legacy), len(want))
	}
	for i := range want {
		if legacy[i] != want[i] {
			t.Fatalf("KnownEvents[%d] = %q，期望 %q", i, legacy[i], want[i])
		}
	}
	sync := SynchronousEvents()
	wantSync := SynchronousEventsFor("claude-code")
	if len(sync) != len(wantSync) {
		t.Fatalf("SynchronousEvents 长度 = %d，期望 %d", len(sync), len(wantSync))
	}
}

// TestProductCatalogsMatchAgent pins the exact catalog contents registered by
// agent/internal/runtime/catalog.go so a change on either side fails loudly.
// 两端目录必须逐项一致，数量相同但名称漂移同样视为回归。
func TestProductCatalogsMatchAgent(t *testing.T) {
	cases := []struct {
		product     string
		events      []string
		synchronous []string
	}{
		{
			product: "cursor",
			events: []string{
				"sessionStart", "sessionEnd", "preToolUse", "postToolUse",
				"postToolUseFailure", "subagentStart", "subagentStop",
				"beforeShellExecution", "afterShellExecution",
				"beforeMCPExecution", "afterMCPExecution",
				"beforeReadFile", "afterFileEdit", "beforeSubmitPrompt",
				"preCompact", "stop", "afterAgentResponse", "afterAgentThought",
				"beforeTabFileRead", "afterTabFileEdit", "workspaceOpen",
			},
			synchronous: []string{
				"preToolUse", "subagentStart", "beforeShellExecution",
				"beforeMCPExecution", "beforeReadFile", "beforeTabFileRead",
				"beforeSubmitPrompt",
			},
		},
		{
			product: "claude-code",
			events: []string{
				"SessionStart", "Setup", "InstructionsLoaded",
				"UserPromptSubmit", "UserPromptExpansion", "MessageDisplay",
				"PreToolUse", "PermissionRequest", "PostToolUse",
				"PostToolUseFailure", "PostToolBatch", "PermissionDenied",
				"Notification", "SubagentStart", "SubagentStop",
				"TaskCreated", "TaskCompleted", "Stop",
				"StopFailure", "TeammateIdle", "ConfigChange",
				"CwdChanged", "DirectoryAdded", "FileChanged",
				"WorktreeCreate", "WorktreeRemove", "PreCompact",
				"PostCompact", "PreModelSwitch", "PostModelSwitch",
				"SessionEnd", "Elicitation", "ElicitationResult",
			},
			synchronous: []string{
				"UserPromptSubmit", "PreToolUse", "PermissionRequest",
				"ConfigChange", "PostToolBatch",
			},
		},
		{
			product: "codex",
			events: []string{
				"SessionStart", "SessionEnd", "SubagentStart", "SubagentStop",
				"PreToolUse", "PostToolUse", "PermissionRequest",
				"PreCompact", "PostCompact", "UserPromptSubmit", "Stop", "Interrupt",
			},
			synchronous: []string{"UserPromptSubmit", "PreToolUse", "PermissionRequest"},
		},
		{
			product: "deepseek-harness",
			events: []string{
				"session/created", "session/disposed",
				"agent/created", "agent/disposed", "agent/status",
				"turn/start", "turn/end",
				"step/start", "step/end",
				"user/message", "assistant/message",
				"tool/call", "tool/result",
				"agent/pre-step",
				"tools/pre-execute",
				"AxivowToolOutcome",
				"AxivowControlResult",
			},
			synchronous: []string{"agent/pre-step", "tools/pre-execute"},
		},
	}
	for _, tc := range cases {
		if got := KnownEventsFor(tc.product); !slices.Equal(got, tc.events) {
			t.Fatalf("%s 事件目录漂移:\n got %v\nwant %v", tc.product, got, tc.events)
		}
		if got := SynchronousEventsFor(tc.product); !slices.Equal(got, tc.synchronous) {
			t.Fatalf("%s 同步目录漂移:\n got %v\nwant %v", tc.product, got, tc.synchronous)
		}
	}
}

func TestValidateConfigCursorEventsFollowControlPoints(t *testing.T) {
	detectors := testDetectors(t)
	synchronous := make(map[string]bool)
	for _, event := range SynchronousEventsFor("cursor") {
		synchronous[event] = true
	}
	for _, event := range KnownEventsFor("cursor") {
		rules := []Rule{{
			ID: "cursor-" + event, Event: event, Detector: "pii.phone", Action: ActionDeny,
		}}
		err := ValidateConfig(ModeBlock, []string{"cursor"}, detectors, rules)
		if synchronous[event] {
			if err != nil {
				t.Fatalf("cursor 同步点 %q 的 block deny 应被接受: %v", event, err)
			}
			continue
		}
		if err == nil {
			t.Fatalf("cursor 只 Observe 的事件 %q 不应允许 block deny", event)
		}
		// 有效 observe 只记录 would_block，可用于任意已注册事件。
		if err := ValidateConfig(ModeObserve, []string{"cursor"}, detectors, rules); err != nil {
			t.Fatalf("observe 下 cursor 事件 %q 的 deny 应被接受: %v", event, err)
		}
	}

	rules := []Rule{{ID: "bad", Event: "noSuchEvent", Detector: "pii.phone", Action: ActionDeny}}
	if err := ValidateConfig(ModeObserve, []string{"cursor"}, detectors, rules); err == nil {
		t.Fatal("未知事件应被拒绝")
	}
	if err := ValidateConfig(ModeObserve, []string{"not-a-product"}, detectors, nil); err == nil {
		t.Fatal("未知产品应被拒绝")
	}
}

// TestValidateConfigObserveHasNoControlPointRequirement 证明有效 observe 只记录
// would_block/would_redact，不要求同步或可改写控制点；block 仍沿用控制点校验。
func TestValidateConfigObserveHasNoControlPointRequirement(t *testing.T) {
	detectors := testDetectors(t)
	rule := func(event string) []Rule {
		return []Rule{{ID: "r", Event: event, Detector: "pii.phone", Action: ActionDeny}}
	}

	for _, event := range []string{"UserPromptSubmit", "PreToolUse", "PostToolUse", "Stop"} {
		if err := ValidateConfig(ModeObserve, nil, detectors, rule(event)); err != nil {
			t.Fatalf("observe 下 %s 的 deny 应只记录 would_block: %v", event, err)
		}
	}
	// observe 下 cursor 专有事件也不需要显式 scope.products。
	if err := ValidateConfig(ModeObserve, nil, detectors, rule("preToolUse")); err != nil {
		t.Fatalf("observe 下 cursor deny 应被接受: %v", err)
	}
	// observe 下任意已注册事件上的 redact 只记录 would_redact。
	redact := []Rule{{ID: "r", Event: "PostToolUse", Field: "cwd", Detector: "pii.phone", Action: ActionRedact}}
	if err := ValidateConfig(ModeObserve, nil, detectors, redact); err != nil {
		t.Fatalf("observe 下非可改写控制点的 redact 应只记录 would_redact: %v", err)
	}

	// block 行为保持不变。
	if err := ValidateConfig(ModeBlock, []string{"cursor"}, detectors, rule("preToolUse")); err != nil {
		t.Fatalf("block 下显式 scoped 的 cursor 同步点 deny 应被接受: %v", err)
	}
	if err := ValidateConfig(ModeBlock, []string{"cursor"}, detectors, rule("postToolUse")); err == nil {
		t.Fatal("block 下 cursor 非同步点 deny 应被拒绝")
	}
	if err := ValidateConfig(ModeBlock, nil, detectors, rule("PostToolUse")); err == nil {
		t.Fatal("block 下非同步点 deny 应被拒绝")
	}
}

func TestValidateConfigCursorDenyNeedsExplicitProducts(t *testing.T) {
	detectors := testDetectors(t)
	rule := func(event string) []Rule {
		return []Rule{{ID: "r", Event: event, Detector: "pii.phone", Action: ActionDeny}}
	}

	if err := ValidateConfig(ModeBlock, nil, detectors, rule("preToolUse")); err == nil {
		t.Fatal("未限定 scope.products 的 cursor deny 应被拒绝")
	}
	if err := ValidateConfig(ModeBlock, []string{"cursor"}, detectors, rule("preToolUse")); err != nil {
		t.Fatalf("显式 products 的 cursor 同步点 deny 应被接受: %v", err)
	}
	if err := ValidateConfig(ModeBlock, []string{"cursor"}, detectors, rule("postToolUse")); err == nil {
		t.Fatal("cursor 只 Observe 的事件不应允许 deny")
	}
	if err := ValidateConfig(ModeBlock, []string{"cursor"}, detectors, rule("stop")); err == nil {
		t.Fatal("cursor stop 只 Observe，不应允许 deny")
	}

	// Claude/Codex 既有行为不变：未限定 products 的共享同步点仍可 deny。
	for _, event := range []string{"UserPromptSubmit", "PreToolUse", "PermissionRequest"} {
		if err := ValidateConfig(ModeBlock, nil, detectors, rule(event)); err != nil {
			t.Fatalf("未限定 products 的 %s deny 应保持可用: %v", event, err)
		}
	}
	if err := ValidateConfig(ModeBlock, []string{"codex"}, detectors, rule("PermissionRequest")); err != nil {
		t.Fatalf("显式 codex 的 PermissionRequest deny 应被接受: %v", err)
	}
	// M1 新增的 Claude Code 同步点只在显式 claude-code 作用域可用：
	// ConfigChange 还被 Qoder 声明为观察事件，PostToolBatch 只有 Claude Code 声明。
	for _, event := range []string{"ConfigChange", "PostToolBatch"} {
		if err := ValidateConfig(ModeBlock, nil, detectors, rule(event)); err == nil {
			t.Fatalf("未限定 products 的 %s deny 应被拒绝", event)
		}
		if err := ValidateConfig(ModeBlock, []string{"claude-code"}, detectors, rule(event)); err != nil {
			t.Fatalf("claude-code 作用域的 %s deny 应被接受: %v", event, err)
		}
		if err := ValidateConfig(ModeBlock, []string{"qoder"}, detectors, rule(event)); err == nil {
			t.Fatalf("qoder 作用域的 %s deny 应被拒绝（不属于其同步点）", event)
		}
	}
}

func TestValidateConfigCursorRedactOnlyPreToolUse(t *testing.T) {
	detectors := testDetectors(t)
	redact := func(event, field string) []Rule {
		return []Rule{{
			ID: "r", Event: event, Field: field, Detector: "pii.phone",
			Action: ActionRedact, Replacement: "[redacted]",
		}}
	}

	if err := ValidateConfig(ModeBlock, []string{"cursor"}, detectors, redact("preToolUse", "tool_input.command")); err != nil {
		t.Fatalf("cursor preToolUse 改写应被接受: %v", err)
	}
	if err := ValidateConfig(ModeBlock, nil, detectors, redact("preToolUse", "tool_input.command")); err == nil {
		t.Fatal("未限定 products 的 cursor 专有改写点应被拒绝")
	}
	if err := ValidateConfig(ModeBlock, []string{"cursor"}, detectors, redact("beforeShellExecution", "command")); err == nil {
		t.Fatal("cursor beforeShellExecution 不支持改写")
	}
	if err := ValidateConfig(ModeBlock, []string{"claude-code"}, detectors, redact("PreToolUse", "tool_input")); err != nil {
		t.Fatalf("Claude PreToolUse 改写应保持可用: %v", err)
	}
}

func TestValidateRuleModeValues(t *testing.T) {
	detectors := testDetectors(t)
	for _, mode := range []string{"", ModeObserve, ModeBlock} {
		rules := []Rule{{
			ID: "r", Event: "PreToolUse", Detector: "pii.phone", Action: ActionDeny, Mode: mode,
		}}
		if err := ValidateConfig(ModeBlock, nil, detectors, rules); err != nil {
			t.Fatalf("规则 mode %q 应被接受: %v", mode, err)
		}
	}
	rules := []Rule{{
		ID: "r", Event: "PreToolUse", Detector: "pii.phone", Action: ActionDeny, Mode: "audit",
	}}
	if err := ValidateConfig(ModeObserve, nil, detectors, rules); err == nil {
		t.Fatal("非法规则 mode 应被拒绝")
	}
}

// TestRuleModeOverridesPolicyMode 覆盖规则级模式对全局模式的覆盖：
// 规则 observe 可落在非同步事件，规则 block 必须落在已验证控制点。
func TestRuleModeOverridesPolicyMode(t *testing.T) {
	detectors := testDetectors(t)
	deny := func(event, mode string) []Rule {
		return []Rule{{ID: "r", Event: event, Detector: "pii.phone", Action: ActionDeny, Mode: mode}}
	}

	// 规则 observe 覆盖全局 block：非同步事件只记录 would_block。
	if err := ValidateConfig(ModeBlock, nil, detectors, deny("PostToolUse", ModeObserve)); err != nil {
		t.Fatalf("规则 observe 覆盖全局 block 应被接受: %v", err)
	}
	if got := deny("PostToolUse", ModeObserve)[0].effectiveMode(ModeBlock); got != ModeObserve {
		t.Fatalf("有效模式 = %q，期望 observe", got)
	}
	// 规则 block 覆盖全局 observe：非同步事件必须拒绝，同步事件保持可用。
	if err := ValidateConfig(ModeObserve, nil, detectors, deny("PostToolUse", ModeBlock)); err == nil {
		t.Fatal("规则 block 在非同步事件上应被拒绝")
	}
	if err := ValidateConfig(ModeObserve, nil, detectors, deny("PreToolUse", ModeBlock)); err != nil {
		t.Fatalf("规则 block 在同步控制点应被接受: %v", err)
	}
	if got := deny("PreToolUse", ModeBlock)[0].effectiveMode(ModeObserve); got != ModeBlock {
		t.Fatalf("有效模式 = %q，期望 block", got)
	}
	// 规则 block 的 redact 仍受可改写控制点约束。
	redact := []Rule{{
		ID: "r", Event: "PostToolUse", Field: "tool_input", Detector: "pii.phone",
		Action: ActionRedact, Replacement: "[redacted]", Mode: ModeBlock,
	}}
	if err := ValidateConfig(ModeObserve, nil, detectors, redact); err == nil {
		t.Fatal("规则 block 的 redact 在非可改写事件上应被拒绝")
	}
	redact[0].Event = "PreToolUse"
	if err := ValidateConfig(ModeObserve, nil, detectors, redact); err != nil {
		t.Fatalf("规则 block 的 redact 在可改写控制点应被接受: %v", err)
	}
}

func TestParsePolicyConfigLegacyWithoutRuleMode(t *testing.T) {
	legacy := `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: legacy
spec:
  mode: block
  rules:
    - id: legacy-deny
      priority: 100
      when:
        event: PreToolUse
        field: tool_input
        detector: pii.phone
      then:
        action: deny
`
	mode, _, _, rules, err := ParsePolicyConfig(legacy)
	if err != nil {
		t.Fatalf("旧 YAML 应可解析: %v", err)
	}
	if mode != ModeBlock {
		t.Fatalf("mode = %q，期望 block", mode)
	}
	if len(rules) != 1 {
		t.Fatalf("规则数量 = %d，期望 1", len(rules))
	}
	if rules[0].Mode != "" {
		t.Fatalf("旧 YAML 规则 mode = %q，期望空值继承全局", rules[0].Mode)
	}
	if got := rules[0].effectiveMode(mode); got != ModeBlock {
		t.Fatalf("有效模式 = %q，期望继承 block", got)
	}
	if err := ValidateConfig(mode, nil, testDetectors(t), rules); err != nil {
		t.Fatalf("旧 YAML 校验失败: %v", err)
	}
}

func TestParsePolicyConfigRejectsInvalidRuleMode(t *testing.T) {
	text := `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: bad-mode
spec:
  mode: observe
  rules:
    - id: bad-mode
      priority: 100
      when:
        event: PreToolUse
        detector: pii.phone
      then:
        action: deny
        mode: audit
`
	if _, _, _, _, err := ParsePolicyConfig(text); err == nil {
		t.Fatal("非法规则 mode 应被拒绝")
	}
}
