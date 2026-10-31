package runtime

import (
	"sort"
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

func TestClineCatalogRegistersWiredEvents(t *testing.T) {
	// 契约 docs/architecture/cline-adapter-hooks.md §3.1：4.1.26 实际接线 6 个事件。
	wired := []string{
		"PostToolUse", "PreToolUse", "TaskCancel",
		"TaskComplete", "TaskStart", "UserPromptSubmit",
	}
	registered := registeredEvents(t, "cline")
	if len(registered) != len(wired) {
		t.Fatalf("Cline 事件目录应有 %d 个已接线事件，得到 %d: %v", len(wired), len(registered), registered)
	}
	for i := range wired {
		if registered[i] != wired[i] {
			t.Fatalf("Cline 事件目录应为 %v，得到 %v", wired, registered)
		}
	}
	seen := make(map[string]bool, len(registered))
	for _, name := range registered {
		seen[name] = true
	}
	// 声明但未接线的事件不得进入 Cline 目录。Notification/PreCompact 同时出现
	// 在其他产品目录中，因此只断言 Cline 自己的目录。
	for _, name := range []string{"TaskResume", "Notification", "PreCompact"} {
		if seen[name] {
			t.Errorf("Cline 事件目录不应包含未接线的 %s", name)
		}
	}
	for _, name := range wired {
		if !knownEventForAnyProduct(name) {
			t.Errorf("Cline 已接线事件 %s 应可被策略引用", name)
		}
	}
}

func TestClineSynchronousEvents(t *testing.T) {
	got := synchronousEvents(t, "cline")
	want := []string{"PreToolUse", "TaskStart", "UserPromptSubmit"}
	if len(got) != len(want) {
		t.Fatalf("Cline 同步控制点应为 %v，得到 %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Cline 同步控制点应为 %v，得到 %v", want, got)
		}
	}
	// PostToolUse 只能事后止损，TaskComplete/TaskCancel 输出被忽略。
	for _, name := range []string{"PostToolUse", "TaskComplete", "TaskCancel"} {
		if synchronousEventForProduct("cline", name) {
			t.Errorf("Cline 事件 %s 不是已验证的同步控制点", name)
		}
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
