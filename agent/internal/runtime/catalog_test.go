package runtime

import (
	"sort"
	"strings"
	"testing"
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
	// 与同步判定对称：未限定 products 时要求所有已注册产品都可改写。
	if !redactableEventForAllProducts("PreToolUse") {
		t.Fatal("两个产品都只有 PreToolUse 可改写，共享策略应允许")
	}
	for _, name := range []string{"PostToolUse", "PermissionRequest", "UserPromptSubmit", ""} {
		if redactableEventForAllProducts(name) {
			t.Errorf("事件 %q 不应被判定为所有产品可改写", name)
		}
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
}

func TestSynchronousScopeTieBreak(t *testing.T) {
	// 空 products 要求事件在所有已注册产品上都是同步点。
	if !synchronousEventForScope("PreToolUse", nil) {
		t.Fatal("PreToolUse 在两个产品上都是同步点，未限定 products 时应允许")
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
	if synchronousEventForScope("", nil) || synchronousEventForScope("", []string{"codex"}) {
		t.Fatal("空事件名不得被视为同步控制点")
	}
}

func TestHermesCatalogRegistersShellHookEvents(t *testing.T) {
	// Hermes 只注册 shell hook 可见的 11 个事件。
	want := []string{
		"on_session_end", "on_session_finalize", "on_session_reset",
		"on_session_start", "post_llm_call", "post_tool_call",
		"pre_llm_call", "pre_tool_call", "pre_verify",
		"subagent_start", "subagent_stop",
	}
	registered := registeredEvents(t, "hermes")
	if len(registered) != len(want) {
		t.Fatalf("Hermes 事件目录应有 %d 个事件，得到 %d: %v", len(want), len(registered), registered)
	}
	for i := range want {
		if registered[i] != want[i] {
			t.Fatalf("Hermes 事件目录应为 %v，得到 %v", want, registered)
		}
	}
	for _, name := range want {
		if !knownEventForAnyProduct(name) {
			t.Errorf("Hermes 事件 %s 应可被策略引用", name)
		}
	}
	// API/transform/stream/gateway/approval/kanban 事件不可见。
	for _, excluded := range []string{
		"pre_api_request", "post_api_request", "api_request_error",
		"transform_tool_result", "transform_llm_output",
		"on_stream_start", "on_stream_delta", "on_stream_end",
		"gateway_request", "approval_request", "kanban_update",
	} {
		if knownEventForAnyProduct(excluded) {
			t.Errorf("Hermes 事件目录不应包含 %s", excluded)
		}
	}
}

func TestHermesOnlyPreToolCallSynchronous(t *testing.T) {
	got := synchronousEvents(t, "hermes")
	want := []string{"pre_tool_call"}
	if len(got) != len(want) || got[0] != want[0] {
		t.Fatalf("Hermes 同步控制点应为 %v，得到 %v", want, got)
	}
	for _, name := range []string{
		"post_tool_call", "pre_llm_call", "post_llm_call",
		"on_session_start", "on_session_end", "on_session_finalize",
		"on_session_reset", "subagent_start", "subagent_stop", "pre_verify",
	} {
		if synchronousEventForProduct("hermes", name) {
			t.Errorf("Hermes 事件 %s 不是验证过的同步控制点", name)
		}
	}
	if synchronousEventForProduct("unknown-product", "pre_tool_call") {
		t.Fatal("未注册产品不得声称可同步阻断")
	}
}

func TestHermesOnlyPreToolCallRedactable(t *testing.T) {
	if !redactableEventForProduct("hermes", "pre_tool_call") {
		t.Fatal("Hermes 的 pre_tool_call 应可改写")
	}
	for _, name := range []string{
		"post_tool_call", "pre_llm_call", "post_llm_call",
		"on_session_start", "on_session_end", "on_session_finalize",
		"on_session_reset", "subagent_start", "subagent_stop", "pre_verify",
	} {
		if redactableEventForProduct("hermes", name) {
			t.Errorf("Hermes 事件 %s 不可改写", name)
		}
	}
}

func TestHermesPolicyRejectsUnknownEvent(t *testing.T) {
	// 未注册的 Hermes 事件（如 pre_api_request）必须得到明确的未知事件错误。
	for _, event := range []string{"pre_api_request", "transform_tool_result", "on_stream_delta"} {
		text := `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  scope:
    products: [hermes]
  rules:
    - id: hermes-unknown-event
      priority: 1
      when: {event: ` + event + `, detector: secret.api_key}
      then: {action: redact, replacement: "[已脱敏]"}
`
		_, err := parsePolicy(t, text, "rev-hermes")
		if err == nil {
			t.Fatalf("未注册的 Hermes 事件 %s 应被拒绝", event)
		}
		if !strings.Contains(err.Error(), event) || !strings.Contains(err.Error(), "未知事件") {
			t.Fatalf("错误信息应指明未知事件 %s，得到: %v", event, err)
		}
	}
}

func TestHermesDoesNotWeakenSharedSyncScope(t *testing.T) {
	// Hermes 使用自己的小写事件名，不暴露 PreToolUse/UserPromptSubmit。未限定
	// products 的策略按“实际暴露该事件的产品”判定，因此既有共享策略仍可解析，
	// 而 Hermes 没有验证过的事件也不会被误当作同步点。
	if !synchronousEventForScope("PreToolUse", nil) {
		t.Fatal("Hermes 不暴露 PreToolUse，不应让共享的同步点失效")
	}
	if !synchronousEventForScope("UserPromptSubmit", nil) {
		t.Fatal("Hermes 不暴露 UserPromptSubmit，不应让共享的同步点失效")
	}
	if !redactableEventForScope("PreToolUse", nil) {
		t.Fatal("Hermes 不暴露 PreToolUse，不应让共享的可改写点失效")
	}
	if !synchronousEventForScope("pre_tool_call", nil) {
		t.Fatal("Hermes 专属同步点 pre_tool_call 应可用")
	}
	if synchronousEventForScope("post_tool_call", nil) {
		t.Fatal("Hermes 只观察事件 post_tool_call 不得作为 deny 点")
	}
}

func TestSynchronousEventForAllProductsRejectsExposedNonSync(t *testing.T) {
	// Claude Code 的目录暴露了 PermissionRequest（claudeCodeEvents），但没有把它
	// 列为已验证的同步控制点。未限定 scope.products 的 deny 必须因此被拒绝。
	// 这条断言不依赖其他产品的目录，防止未来目录调整静默削弱该不变量。
	if synchronousEventForAllProducts("PermissionRequest") {
		t.Fatal("暴露但未验证为同步点的事件不得通过全产品同步判定")
	}
}
