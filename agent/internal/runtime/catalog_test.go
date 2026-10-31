package runtime

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// registeredEvents 返回某产品目录中的事件名（排序后的副本）。
func registeredEvents(t *testing.T, product string) []string {
	t.Helper()
	catalogMu.RLock()
	defer catalogMu.RUnlock()
	catalog, ok := catalogs[product]
	if !ok {
		t.Fatalf("产品 %s 未注册事件目录", product)
	}
	out := make([]string, 0, len(catalog.events))
	for name := range catalog.events {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// synchronousEvents 返回某产品已注册的同步控制点（排序后的副本）。
func synchronousEvents(t *testing.T, product string) []string {
	t.Helper()
	catalogMu.RLock()
	defer catalogMu.RUnlock()
	catalog, ok := catalogs[product]
	if !ok {
		t.Fatalf("产品 %s 未注册事件目录", product)
	}
	out := make([]string, 0, len(catalog.synchronous))
	for name := range catalog.synchronous {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func TestCodexCatalogRegistersOfficialEvents(t *testing.T) {
	// Codex 官方只有 12 个 hook 事件（docs/architecture/codex-adapter-hooks.md §2）。
	official := []string{
		"Interrupt", "PermissionRequest", "PostCompact", "PostToolUse",
		"PreCompact", "PreToolUse", "SessionEnd", "SessionStart", "Stop",
		"SubagentStart", "SubagentStop", "UserPromptSubmit",
	}
	registered := registeredEvents(t, "codex")
	if len(registered) != len(official) {
		t.Fatalf("Codex 事件目录应有 %d 个官方事件，得到 %d: %v", len(official), len(registered), registered)
	}
	seen := make(map[string]bool, len(registered))
	for _, name := range registered {
		seen[name] = true
	}
	for _, name := range official {
		if !seen[name] {
			t.Errorf("Codex 事件目录缺少官方事件 %s", name)
		}
		if !knownEventForAnyProduct(name) {
			t.Errorf("官方事件 %s 应可被策略引用", name)
		}
	}

	// 不存在的旧事件名与 experimental 事件都不得进入目录。
	for _, legacy := range []string{
		"TurnStart", "TurnEnd", "ToolCall", "ToolResult",
		"PostToolUseFailure", "Notification", "ConfigChange", "FileChanged",
		"PreModelRequest", "PostModelRequest",
	} {
		if seen[legacy] {
			t.Errorf("Codex 事件目录不应包含 %s", legacy)
		}
	}
}

func TestCodexSynchronousEvents(t *testing.T) {
	got := synchronousEvents(t, "codex")
	want := []string{"PermissionRequest", "PreToolUse", "UserPromptSubmit"}
	if len(got) != len(want) {
		t.Fatalf("Codex 同步控制点应为 %v，得到 %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Codex 同步控制点应为 %v，得到 %v", want, got)
		}
	}
	for _, name := range []string{"PostToolUse", "Stop", "SessionStart", "SessionEnd", "Interrupt"} {
		if synchronousEventForProduct("codex", name) {
			t.Errorf("Codex 事件 %s 不是已验证的同步控制点", name)
		}
	}
}

func TestClaudeCodeCatalogUnchanged(t *testing.T) {
	// Task 2 只把目录按产品泛化，不改变 Claude Code 的已发布事件与同步点。
	if got := synchronousEvents(t, "claude-code"); len(got) != 2 || got[0] != "PreToolUse" || got[1] != "UserPromptSubmit" {
		t.Fatalf("Claude Code 同步控制点应保持 PreToolUse/UserPromptSubmit，得到 %v", got)
	}
	for _, name := range []string{"PostToolUse", "PermissionRequest", "SessionEnd"} {
		if synchronousEventForProduct("claude-code", name) {
			t.Errorf("Claude Code 事件 %s 不是已验证的同步控制点", name)
		}
	}
	for _, name := range []string{"PreToolUse", "PermissionRequest", "PostToolUse", "SessionStart"} {
		if !knownEventForAnyProduct(name) {
			t.Errorf("Claude Code 事件 %s 应可被策略引用", name)
		}
	}
}

func TestRedactableRegistry(t *testing.T) {
	// 两个产品都只有 PreToolUse 的 updatedInput 是已验证的可改写控制点。
	for _, product := range []string{"claude-code", "codex"} {
		if !redactableEventForProduct(product, "PreToolUse") {
			t.Errorf("%s 的 PreToolUse 应可改写", product)
		}
		for _, name := range []string{"PostToolUse", "PermissionRequest", "UserPromptSubmit"} {
			if redactableEventForProduct(product, name) {
				t.Errorf("%s 的 %s 不可改写", product, name)
			}
		}
	}
	if redactableEventForProduct("unknown-product", "PreToolUse") {
		t.Fatal("未注册产品不得声称可改写")
	}
	if redactableEventForProduct("codex", "") {
		t.Fatal("空事件名不得声称可改写")
	}
}

func TestRegisterProductRedactableReplaces(t *testing.T) {
	// 重复注册是替换而非累加：产品声明变化后，旧事件不得继续被当成可改写。
	const product = "test-redactable-product"
	defer func() {
		catalogMu.Lock()
		delete(redactable, product)
		catalogMu.Unlock()
	}()
	RegisterProductRedactable(product, "PreToolUse", "PermissionRequest")
	if !redactableEventForProduct(product, "PreToolUse") || !redactableEventForProduct(product, "PermissionRequest") {
		t.Fatal("首次注册的事件应可改写")
	}
	RegisterProductRedactable(product, "PermissionRequest")
	if redactableEventForProduct(product, "PreToolUse") {
		t.Fatal("重复注册应替换旧集合，PreToolUse 不应继续可改写")
	}
	if !redactableEventForProduct(product, "PermissionRequest") {
		t.Fatal("新集合中的事件应可改写")
	}
}

func TestRedactableEventForAllProducts(t *testing.T) {
	// 与同步判定对称：未限定 products 时要求所有声明该事件的已注册产品都可改写。
	if !redactableEventForAllProducts("PreToolUse") {
		t.Fatal("Claude Code/Codex 都只有 PreToolUse 可改写，共享策略应允许")
	}
	for _, name := range []string{"PostToolUse", "PermissionRequest", "UserPromptSubmit", ""} {
		if redactableEventForAllProducts(name) {
			t.Errorf("事件 %q 不应被判定为所有产品可改写", name)
		}
	}
	// Cursor 私有事件必须显式限定 products，不能靠未限定策略隐式覆盖。
	if redactableEventForAllProducts("preToolUse") {
		t.Fatal("preToolUse 只有 Cursor 声明，不应被判为所有产品可改写")
	}
	if redactableEventForScope("preToolUse", nil) {
		t.Fatal("未限定 products 的 cursor preToolUse redact 应被拒绝")
	}
	if !redactableEventForScope("preToolUse", []string{"cursor"}) {
		t.Fatal("显式 products: [cursor] 的 preToolUse redact 应可接受")
	}
	if !redactableEventForScope("PreToolUse", nil) {
		t.Fatal("空 products 的 PreToolUse redact 应保持可接受")
	}
	if !redactableEventForScope("PreToolUse", []string{"codex"}) {
		t.Fatal("显式 products: [codex] 的 PreToolUse redact 应保持可接受")
	}
	if redactableEventForScope("PostToolUse", []string{"codex"}) {
		t.Fatal("Codex PostToolUse 不可改写")
	}
	if redactableEventForScope("postToolUse", []string{"cursor"}) {
		t.Fatal("Cursor postToolUse 不可改写")
	}
}

func TestSynchronousScopeTieBreak(t *testing.T) {
	// 空 products 要求事件在所有声明它的已注册产品上都是同步点。
	if !synchronousEventForScope("PreToolUse", nil) {
		t.Fatal("PreToolUse 在 Claude Code/Codex 上都是同步点，未限定 products 时应允许")
	}
	if synchronousEventForScope("PermissionRequest", nil) {
		t.Fatal("PermissionRequest 只在 Codex 上是同步点，未限定 products 时应拒绝")
	}
	if !synchronousEventForScope("PermissionRequest", []string{"codex"}) {
		t.Fatal("显式限定 products: [codex] 时应允许 PermissionRequest")
	}
	if synchronousEventForScope("PermissionRequest", []string{"claude-code"}) {
		t.Fatal("Claude Code 的 PermissionRequest 不是同步点")
	}
	// Cursor 私有事件（只有 Cursor 声明）必须显式限定 products。
	if synchronousEventForScope("preToolUse", nil) {
		t.Fatal("Cursor 私有同步点未限定 products 时应拒绝")
	}
	if !synchronousEventForScope("preToolUse", []string{"cursor"}) {
		t.Fatal("显式限定 products: [cursor] 时应允许 preToolUse")
	}
	if synchronousEventForScope("postToolUse", []string{"cursor"}) {
		t.Fatal("Cursor postToolUse 只 Observe，不是同步控制点")
	}
	if synchronousEventForScope("", nil) || synchronousEventForScope("", []string{"codex"}) {
		t.Fatal("空事件名不得被视为同步控制点")
	}
}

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

func TestCursorPolicyRequiresExplicitProducts(t *testing.T) {
	// 契约 §2：不同产品的事件名不互译；Cursor 事件必须同时限定
	// scope.products: ["cursor"] 与 Cursor 原生事件名。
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
		name    string
		scope   string
		event   string
		wantErr bool
	}{
		{"未写 scope.products 的 cursor deny 被拒绝", "", "preToolUse", true},
		{"未写 scope.products 的 Observation 事件 deny 也被拒绝", "", "postToolUse", true},
		{"显式 scope.products 允许 cursor 同步点 deny", cursorScope, "preToolUse", false},
		{"显式 scope.products 但事件只 Observe 时拒绝", cursorScope, "postToolUse", true},
		{"显式 products 指向其他产品时不认可 cursor 事件", "  scope:\n    products: [\"claude-code\"]", "preToolUse", true},
		{"未知事件名被拒绝", cursorScope, "preTooluse", true},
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
			if !reflect.DeepEqual(p.Products, []string{"cursor"}) {
				t.Fatalf("scope.products 应保留为 [cursor]，得到 %v", p.Products)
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
