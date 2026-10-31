package dlp

import (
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
		{"claude-code", 33, 2},
		{"codex", 12, 3},
		{"cursor", 21, 7},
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

func TestValidateConfigAcceptsCursorCatalog(t *testing.T) {
	detectors := testDetectors(t)
	for _, event := range KnownEventsFor("cursor") {
		rules := []Rule{{
			ID: "cursor-" + event, Event: event, Detector: "pii.email", Action: ActionDeny,
		}}
		if err := ValidateConfig(ModeObserve, []string{"cursor"}, detectors, rules); err != nil {
			t.Fatalf("cursor 事件 %q 应被接受: %v", event, err)
		}
	}

	rules := []Rule{{ID: "bad", Event: "noSuchEvent", Detector: "pii.email", Action: ActionDeny}}
	if err := ValidateConfig(ModeObserve, []string{"cursor"}, detectors, rules); err == nil {
		t.Fatal("未知事件应被拒绝")
	}
	if err := ValidateConfig(ModeObserve, []string{"not-a-product"}, detectors, nil); err == nil {
		t.Fatal("未知产品应被拒绝")
	}
}

func TestValidateConfigCursorDenyNeedsExplicitProducts(t *testing.T) {
	detectors := testDetectors(t)
	rule := func(event string) []Rule {
		return []Rule{{ID: "r", Event: event, Detector: "pii.email", Action: ActionDeny}}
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
	for _, event := range []string{"UserPromptSubmit", "PreToolUse"} {
		if err := ValidateConfig(ModeBlock, nil, detectors, rule(event)); err != nil {
			t.Fatalf("未限定 products 的 %s deny 应保持可用: %v", event, err)
		}
	}
	if err := ValidateConfig(ModeBlock, nil, detectors, rule("PermissionRequest")); err == nil {
		t.Fatal("未限定 products 的 PermissionRequest 只在 Codex 同步，仍应被拒绝")
	}
	if err := ValidateConfig(ModeBlock, []string{"codex"}, detectors, rule("PermissionRequest")); err != nil {
		t.Fatalf("显式 codex 的 PermissionRequest deny 应被接受: %v", err)
	}
}

func TestValidateConfigCursorRedactOnlyPreToolUse(t *testing.T) {
	detectors := testDetectors(t)
	redact := func(event, field string) []Rule {
		return []Rule{{
			ID: "r", Event: event, Field: field, Detector: "pii.email",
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
