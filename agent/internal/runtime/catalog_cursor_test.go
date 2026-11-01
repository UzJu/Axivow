package runtime

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

func TestCursorCatalogRegistersOfficialEvents(t *testing.T) {
	// Cursor 官方只有 21 个 camelCase hook 事件
	// （docs/architecture/cursor-adapter-hooks.md §2）。
	official := []string{
		"sessionStart", "sessionEnd", "preToolUse", "postToolUse",
		"postToolUseFailure", "subagentStart", "subagentStop",
		"beforeShellExecution", "afterShellExecution",
		"beforeMCPExecution", "afterMCPExecution",
		"beforeReadFile", "afterFileEdit", "beforeSubmitPrompt",
		"preCompact", "stop", "afterAgentResponse", "afterAgentThought",
		"beforeTabFileRead", "afterTabFileEdit", "workspaceOpen",
	}
	registered := registeredEvents(t, "cursor")
	if len(registered) != len(official) {
		t.Fatalf("Cursor 事件目录应有 %d 个官方事件，得到 %d: %v", len(official), len(registered), registered)
	}
	seen := make(map[string]bool, len(registered))
	for _, name := range registered {
		seen[name] = true
	}
	for _, name := range official {
		if !seen[name] {
			t.Errorf("Cursor 事件目录缺少官方事件 %s", name)
		}
		if !knownEventForAnyProduct(name) {
			t.Errorf("Cursor 官方事件 %s 应可被策略引用", name)
		}
	}
	// 事件名不互译：其他产品的 PascalCase 名称不得出现在 Cursor 目录。
	for _, foreign := range []string{
		"PreToolUse", "PostToolUse", "SessionStart", "SessionEnd",
		"UserPromptSubmit", "Stop", "PermissionRequest", "Interrupt",
	} {
		if seen[foreign] {
			t.Errorf("Cursor 事件目录不应包含其他产品的事件名 %s", foreign)
		}
	}
}

func TestCursorSynchronousEvents(t *testing.T) {
	// 契约 §2：同步控制点恰好 7 个，其余 14 个只 Observe。
	want := []string{
		"beforeMCPExecution", "beforeReadFile", "beforeShellExecution",
		"beforeSubmitPrompt", "beforeTabFileRead", "preToolUse", "subagentStart",
	}
	got := synchronousEvents(t, "cursor")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Cursor 同步控制点应为 %v，得到 %v", want, got)
	}
	observeOnly := []string{
		"sessionStart", "sessionEnd", "postToolUse", "postToolUseFailure",
		"subagentStop", "afterShellExecution", "afterMCPExecution",
		"afterFileEdit", "preCompact", "stop", "afterAgentResponse",
		"afterAgentThought", "afterTabFileEdit", "workspaceOpen",
	}
	for _, name := range observeOnly {
		if synchronousEventForProduct("cursor", name) {
			t.Errorf("Cursor 事件 %s 只 Observe，不是同步控制点", name)
		}
	}
}

func TestCursorRedactableOnlyPreToolUse(t *testing.T) {
	// 契约 §2：只有 preToolUse 支持 updated_input 改写。
	cases := []struct {
		event string
		want  bool
	}{
		{"preToolUse", true},
		{"subagentStart", false},
		{"beforeShellExecution", false},
		{"beforeMCPExecution", false},
		{"beforeReadFile", false},
		{"beforeTabFileRead", false},
		{"beforeSubmitPrompt", false},
		{"postToolUse", false},
		{"afterFileEdit", false},
		// 其他产品的事件名不得为本产品启用改写。
		{"PreToolUse", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := redactableEventForProduct("cursor", tc.event); got != tc.want {
			t.Errorf("redactableEventForProduct(cursor, %q) = %v，期望 %v", tc.event, got, tc.want)
		}
	}
}

func TestCursorPolicyScopeRules(t *testing.T) {
	// 契约 §2：不同产品的事件名不互译；Cursor 原生事件名只在 Cursor 上有效。
	// R11：未限定 scope.products 的策略按“暴露该事件的已注册产品”判定——Cursor
	// 的同步点无 scope 时可用，只 Observe 的事件仍不得 deny；显式
	// scope.products: ["cursor"] 行为一致。
	const policyTemplate = `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: cursor-scope-test
spec:
  mode: block
%s
  rules:
    - id: deny-cursor-event
      priority: 1
      when:
        event: %s
      then:
        action: deny
`
	cursorScope := "  scope:\n    products: [\"cursor\"]"
	cases := []struct {
		name     string
		scope    string
		event    string
		wantErr  bool
		products []string
	}{
		{"未写 scope.products 的 cursor 同步点 deny 允许", "", "preToolUse", false, nil},
		{"未写 scope.products 的 Observation 事件 deny 被拒绝", "", "postToolUse", true, nil},
		{"显式 scope.products 允许 cursor 同步点 deny", cursorScope, "preToolUse", false, []string{"cursor"}},
		{"显式 scope.products 但事件只 Observe 时拒绝", cursorScope, "postToolUse", true, nil},
		{"显式 products 指向其他产品时不认可 cursor 事件", "  scope:\n    products: [\"claude-code\"]", "preToolUse", true, nil},
		{"未知事件名被拒绝", cursorScope, "preTooluse", true, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := fmt.Sprintf(policyTemplate, tc.scope, tc.event)
			p, err := ParsePolicyYAML([]byte(doc), "rev-scope-test")
			if tc.wantErr {
				if err == nil {
					t.Fatalf("应拒绝该策略，得到规则 %+v", p.Rules)
				}
				return
			}
			if err != nil {
				t.Fatalf("应接受该策略: %v", err)
			}
			if len(p.Rules) != 1 || p.Rules[0].Event != tc.event || p.Rules[0].Action != ActionDeny {
				t.Fatalf("解析后的规则不符合预期: %+v", p.Rules)
			}
			if len(p.Products) != len(tc.products) {
				t.Fatalf("scope.products 应为 %v，得到 %v", tc.products, p.Products)
			}
			for i := range tc.products {
				if p.Products[i] != tc.products[i] {
					t.Fatalf("scope.products 应为 %v，得到 %v", tc.products, p.Products)
				}
			}
		})
	}
}

func TestCapabilityPendingReview(t *testing.T) {
	// 契约 §1：收到首个 hook 事件前 hook:runtime 保持 pending_review。
	const want = "pending_review"
	if got := string(adapter.CapabilityPendingReview); got != want {
		t.Fatalf("CapabilityPendingReview 序列值应为 %q，得到 %q", want, got)
	}
	for name, state := range map[string]adapter.CapabilityState{
		"supported":   adapter.CapabilitySupported,
		"unsupported": adapter.CapabilityUnsupported,
		"unknown":     adapter.CapabilityUnknown,
	} {
		if adapter.CapabilityPendingReview == state {
			t.Errorf("pending_review 不得与其他状态 %s 混用", name)
		}
	}
	raw, err := json.Marshal(adapter.Capability{Name: "hook:runtime", State: adapter.CapabilityPendingReview})
	if err != nil {
		t.Fatalf("Capability 应可序列化: %v", err)
	}
	if !strings.Contains(string(raw), `"state":"pending_review"`) {
		t.Fatalf("CapabilityState 应序列化为 %q，得到 %s", want, raw)
	}
}
