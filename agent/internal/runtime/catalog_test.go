package runtime

import (
	"fmt"
	"reflect"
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

func TestClaudeCodeSynchronousEvents(t *testing.T) {
	// M1 契约把 PermissionRequest、ConfigChange、PostToolBatch 纳入同步阻断；
	// 只阻断，不改写。PostToolUse 等观察事件不是同步控制点。
	want := []string{"ConfigChange", "PermissionRequest", "PostToolBatch", "PreToolUse", "UserPromptSubmit"}
	got := synchronousEvents(t, "claude-code")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Claude Code 同步控制点应为 %v，得到 %v", want, got)
	}
	for _, name := range []string{"PostToolUse", "PostToolUseFailure", "SessionEnd"} {
		if synchronousEventForProduct("claude-code", name) {
			t.Errorf("Claude Code 事件 %s 不是已验证的同步控制点", name)
		}
	}
	for _, name := range []string{"PreToolUse", "PermissionRequest", "PostToolUse", "SessionStart", "ConfigChange", "PostToolBatch"} {
		if !knownEventForAnyProduct(name) {
			t.Errorf("Claude Code 事件 %s 应可被策略引用", name)
		}
	}
	if !IsSynchronousEvent("claude-code", "PermissionRequest") {
		t.Fatal("IsSynchronousEvent 应报告 Claude Code PermissionRequest 为同步点")
	}
	if IsSynchronousEvent("claude-code", "PostToolUse") {
		t.Fatal("IsSynchronousEvent 不得把 PostToolUse 报为同步点")
	}
	if IsSynchronousEvent("unknown-product", "PreToolUse") {
		t.Fatal("IsSynchronousEvent 不得把未知产品报为同步点")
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
	// 与同步判定对称：未限定 products 时要求所有声明该事件的产品都可改写，
	// 且至少两个产品共同声明。
	if !redactableEventForAllProducts("PreToolUse") {
		t.Fatal("各产品都只有 PreToolUse 可改写，共享策略应允许")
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

func TestWorkBuddyCatalogRegistersSynchronousPoints(t *testing.T) {
	if !synchronousEventForProduct("workbuddy", "PreToolUse") {
		t.Fatal("PreToolUse must be synchronous for workbuddy")
	}
	if !synchronousEventForProduct("workbuddy", "UserPromptSubmit") {
		t.Fatal("UserPromptSubmit must be synchronous for workbuddy")
	}
	if synchronousEventForProduct("workbuddy", "Stop") {
		t.Fatal("Stop must not be synchronous for workbuddy")
	}
}

func TestWorkBuddyRedactableOnlyPreToolUse(t *testing.T) {
	if !redactableEventForProduct("workbuddy", "PreToolUse") {
		t.Fatal("PreToolUse must be redactable")
	}
	if redactableEventForProduct("workbuddy", "PostToolUse") {
		t.Fatal("PostToolUse must not be redactable")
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
	// 空 products 要求事件在所有声明该事件的产品上都是同步点，且至少两个产品
	// 共同声明。
	if !synchronousEventForScope("PreToolUse", nil) {
		t.Fatal("PreToolUse 在所有已注册产品上都是同步点，未限定 products 时应允许")
	}
	if synchronousEventForScope("PermissionRequest", nil) {
		t.Fatal("PermissionRequest 仍被异步产品声明（如 WorkBuddy），未限定 products 时应拒绝")
	}
	if !synchronousEventForScope("PermissionRequest", []string{"codex"}) {
		t.Fatal("显式限定 products: [codex] 时应允许 PermissionRequest")
	}
	if !synchronousEventForScope("PermissionRequest", []string{"claude-code"}) {
		t.Fatal("M1 契约把 Claude Code 的 PermissionRequest 纳入同步点，显式 scope 时应允许")
	}
	if synchronousEventForScope("", nil) || synchronousEventForScope("", []string{"codex"}) {
		t.Fatal("空事件名不得被视为同步控制点")
	}
}

func TestKiloCatalogRegistersEvents(t *testing.T) {
	// 契约 docs/architecture/kilocode-adapter-hooks.md §5：注册名逐字一致。
	want := []string{
		"chat.message",
		"command.execute.before",
		"event.command.executed",
		"event.file.edited",
		"event.file.watcher.updated",
		"event.permission.asked",
		"event.permission.replied",
		"event.session.compacted",
		"event.session.created",
		"event.session.error",
		"event.session.status",
		"experimental.session.compacting",
		"plugin.loaded",
		"tool.execute.after",
		"tool.execute.before",
	}
	got := registeredEvents(t, "kilocode")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Kilo 事件目录应为 %v，得到 %v", want, got)
	}
	for _, name := range want {
		if !knownEventForAnyProduct(name) {
			t.Errorf("Kilo 事件 %s 应可被策略引用", name)
		}
	}
	// permission.ask 在 7.3.0+ 无触发点，不得注册；其余未支持的 hook 同样不进入目录。
	for _, excluded := range []string{
		"permission.ask", "chat.params", "chat.headers", "config",
		"message.part.delta", "message.part.updated", "session.diff",
	} {
		if knownEventForAnyProduct(excluded) {
			t.Errorf("Kilo 事件目录不应包含 %s", excluded)
		}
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

func TestRegisteredEventsForKilo(t *testing.T) {
	// RegisteredEventsFor 是只读查询：返回排序副本，修改结果不得影响事件目录。
	got := RegisteredEventsFor("kilocode")
	want := registeredEvents(t, "kilocode")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("RegisteredEventsFor(kilocode) = %v，期望 %v", got, want)
	}
	if !sort.StringsAreSorted(got) {
		t.Fatalf("RegisteredEventsFor 结果必须排序: %v", got)
	}
	if len(got) == 0 {
		t.Fatal("kilocode 事件目录不应为空")
	}

	original := append([]string(nil), got...)
	got[0] = "axivow.test.mutated"
	again := RegisteredEventsFor("kilocode")
	if !reflect.DeepEqual(again, original) {
		t.Fatalf("修改返回值影响了事件目录: %v，期望 %v", again, original)
	}

	if events := RegisteredEventsFor("axivow-test-unknown-product"); events != nil {
		t.Fatalf("未注册产品应返回 nil，得到 %v", events)
	}
	if events := RegisteredEventsFor(""); events != nil {
		t.Fatalf("空产品名应返回 nil，得到 %v", events)
	}
}

func TestKiloSynchronousControlPointIsToolBeforeOnly(t *testing.T) {
	// R13：tool.execute.before 是 Kilo 唯一已验证的同步阻断点。
	got := synchronousEvents(t, "kilocode")
	want := []string{"tool.execute.before"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Kilo 同步控制点应为 %v，得到 %v", want, got)
	}
	for _, name := range kilocodeEvents {
		if name == "tool.execute.before" {
			continue
		}
		if synchronousEventForProduct("kilocode", name) {
			t.Errorf("Kilo 事件 %s 不是已验证的同步控制点", name)
		}
	}
	if synchronousEventForProduct("kilocode", "permission.ask") {
		t.Error("permission.ask 不得被视为同步控制点")
	}
}

func TestKiloRedactableEvents(t *testing.T) {
	// R13：只有 tool.execute.before/after 的 payload 可原地改写。
	for _, name := range []string{"tool.execute.before", "tool.execute.after"} {
		if !redactableEventForProduct("kilocode", name) {
			t.Errorf("Kilo 事件 %s 应可改写", name)
		}
	}
	// permission.ask 未注册（7.3.0+ 运行时无触发点），自然也不可改写；其余
	// 事件只观察或只存在于总线，不得声称可改写。
	for _, name := range []string{
		"permission.ask", "chat.message", "command.execute.before",
		"experimental.session.compacting", "plugin.loaded",
		"event.session.created", "event.session.status", "event.session.error",
		"event.session.compacted", "event.permission.asked", "event.permission.replied",
		"event.file.edited", "event.file.watcher.updated", "event.command.executed",
	} {
		if redactableEventForProduct("kilocode", name) {
			t.Errorf("Kilo 事件 %s 不可改写", name)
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

func TestKiloScopeRequiresExplicitProducts(t *testing.T) {
	// Kilo 专属事件必须显式写 scope.products: [kilocode]；无 scope 策略不得把
	// 只被单一产品声明的事件当成所有产品共享控制点。
	if synchronousEventForScope("tool.execute.before", nil) {
		t.Fatal("tool.execute.before 只由 Kilo 声明，无 scope 不得作为同步控制点")
	}
	if !synchronousEventForScope("tool.execute.before", []string{"kilocode"}) {
		t.Fatal("显式 products: [kilocode] 时 tool.execute.before 应可阻断")
	}
	if synchronousEventForScope("tool.execute.before", []string{"codex"}) {
		t.Fatal("Codex 不暴露 tool.execute.before，不得作为其同步控制点")
	}
	if redactableEventForScope("tool.execute.after", nil) {
		t.Fatal("tool.execute.after 只由 Kilo 声明，无 scope 不得被改写")
	}
	if !redactableEventForScope("tool.execute.after", []string{"kilocode"}) {
		t.Fatal("显式 products: [kilocode] 时 tool.execute.after 应可改写")
	}
	if redactableEventForScope("tool.execute.after", []string{"codex"}) {
		t.Fatal("Codex 不暴露 tool.execute.after，不得声称可改写")
	}
}

func TestAllProductsScopeThreshold(t *testing.T) {
	// 用唯一事件名和临时注册产品钉住“至少两个产品共同声明”的阈值，避免污染
	// 其他用例；没有任何产品暴露时同样返回 false。
	const (
		soloSync     = "axivow.test.scope.solo.sync"
		soloRedact   = "axivow.test.scope.solo.redact"
		sharedSync   = "axivow.test.scope.shared.sync"
		sharedRedact = "axivow.test.scope.shared.redact"
		mixed        = "axivow.test.scope.mixed"
		productA     = "test-scope-product-a"
		productB     = "test-scope-product-b"
	)
	t.Cleanup(func() {
		catalogMu.Lock()
		delete(catalogs, productA)
		delete(catalogs, productB)
		delete(redactable, productA)
		delete(redactable, productB)
		catalogMu.Unlock()
	})

	// 没有任何产品暴露：无 scope 必须拒绝。
	if synchronousEventForScope(soloSync, nil) {
		t.Fatal("没有产品暴露的事件不得被无 scope 策略使用")
	}
	if redactableEventForScope(soloRedact, nil) {
		t.Fatal("没有产品暴露的事件不得被无 scope 改写策略使用")
	}

	// 仅一个产品声明：无 scope 必须拒绝，显式 scope 允许。
	RegisterProductEvents(productA, []string{soloSync, soloRedact}, []string{soloSync})
	RegisterProductRedactable(productA, soloRedact)
	if synchronousEventForScope(soloSync, nil) {
		t.Fatal("单一产品声明的同步事件不得被无 scope 策略使用")
	}
	if redactableEventForScope(soloRedact, nil) {
		t.Fatal("单一产品声明的可改写事件不得被无 scope 策略使用")
	}
	if !synchronousEventForScope(soloSync, []string{productA}) {
		t.Fatal("显式 scope 应允许单一产品同步事件")
	}
	if !redactableEventForScope(soloRedact, []string{productA}) {
		t.Fatal("显式 scope 应允许单一产品可改写事件")
	}

	// 两个产品共同声明且都同步/可改写：无 scope 允许。
	RegisterProductEvents(productA, []string{soloSync, soloRedact, sharedSync, sharedRedact}, []string{soloSync, sharedSync})
	RegisterProductRedactable(productA, soloRedact, sharedRedact)
	RegisterProductEvents(productB, []string{sharedSync, sharedRedact}, []string{sharedSync})
	RegisterProductRedactable(productB, sharedRedact)
	if !synchronousEventForScope(sharedSync, nil) {
		t.Fatal("两个产品共同声明且都同步时，无 scope 应允许")
	}
	if !redactableEventForScope(sharedRedact, nil) {
		t.Fatal("两个产品共同声明且都可改写时，无 scope 应允许")
	}

	// 两个产品共同声明，但只有 productA 同步/可改写：无 scope 必须拒绝。
	RegisterProductEvents(productA, []string{soloSync, soloRedact, sharedSync, sharedRedact, mixed}, []string{soloSync, sharedSync, mixed})
	RegisterProductRedactable(productA, soloRedact, sharedRedact, mixed)
	RegisterProductEvents(productB, []string{sharedSync, sharedRedact, mixed}, []string{sharedSync})
	RegisterProductRedactable(productB, sharedRedact)
	if synchronousEventForScope(mixed, nil) {
		t.Fatal("两个产品声明但仅一个同步时，无 scope 必须拒绝")
	}
	if redactableEventForScope(mixed, nil) {
		t.Fatal("两个产品声明但仅一个可改写时，无 scope 必须拒绝")
	}
	if !synchronousEventForScope(mixed, []string{productA}) {
		t.Fatal("显式 scope 应允许 productA 的同步事件")
	}
	if !redactableEventForScope(mixed, []string{productA}) {
		t.Fatal("显式 scope 应允许 productA 的可改写事件")
	}
}

func TestKiloCatalogDoesNotLeakToOtherProducts(t *testing.T) {
	// 注册 Kilo 后，Claude Code/Codex 的事件、同步点和可改写集合保持不变；
	// 产品专属事件也不得被其他产品当成自己的控制点。
	claudeEvents := registeredEvents(t, "claude-code")
	codexEvents := registeredEvents(t, "codex")
	claudeSync := synchronousEvents(t, "claude-code")
	codexSync := synchronousEvents(t, "codex")

	RegisterProductEvents("kilocode", kilocodeEvents, kilocodeSynchronousEvents)
	RegisterProductRedactable("kilocode", "tool.execute.before", "tool.execute.after")

	if got := registeredEvents(t, "claude-code"); !reflect.DeepEqual(got, claudeEvents) {
		t.Fatalf("注册 Kilo 后 Claude Code 事件目录被改变: %v", got)
	}
	if got := registeredEvents(t, "codex"); !reflect.DeepEqual(got, codexEvents) {
		t.Fatalf("注册 Kilo 后 Codex 事件目录被改变: %v", got)
	}
	if got := synchronousEvents(t, "claude-code"); !reflect.DeepEqual(got, claudeSync) {
		t.Fatalf("注册 Kilo 后 Claude Code 同步控制点被改变: %v", got)
	}
	if got := synchronousEvents(t, "codex"); !reflect.DeepEqual(got, codexSync) {
		t.Fatalf("注册 Kilo 后 Codex 同步控制点被改变: %v", got)
	}

	for _, name := range kilocodeEvents {
		for _, product := range []string{"claude-code", "codex"} {
			if synchronousEventForProduct(product, name) {
				t.Errorf("%s 不得因 Kilo 注册而把 %s 当作同步控制点", product, name)
			}
			if redactableEventForProduct(product, name) {
				t.Errorf("%s 不得因 Kilo 注册而把 %s 当作可改写事件", product, name)
			}
		}
	}
	for _, name := range []string{"PreToolUse", "PostToolUse", "UserPromptSubmit", "PermissionRequest"} {
		for _, registered := range registeredEvents(t, "kilocode") {
			if registered == name {
				t.Errorf("Kilo 目录不得包含 %s", name)
			}
		}
	}
	if !redactableEventForProduct("claude-code", "PreToolUse") || !redactableEventForProduct("codex", "PreToolUse") {
		t.Fatal("Kilo 注册不得影响既有产品的 PreToolUse 可改写声明")
	}
	// 这才是“不泄漏”真正要防的风险：Kilo 的事件集合与 Claude/Codex 不相交，
	// 不得让既有的无 scope 共享策略在注册 Kilo 后失效。
	if !synchronousEventForScope("PreToolUse", nil) {
		t.Fatal("注册 Kilo 后，Claude Code/Codex 共享的 PreToolUse 无 scope 策略必须仍然有效")
	}
	if !redactableEventForScope("PreToolUse", nil) {
		t.Fatal("注册 Kilo 后，Claude Code/Codex 共享的 PreToolUse 无 scope 改写必须仍然有效")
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
	// Hermes 使用自己的小写事件名，不暴露 PreToolUse/UserPromptSubmit，因此
	// 既有 Claude/Codex 共享的无 scope 同步点与可改写点仍然成立；Hermes 没有
	// 验证过的事件也不会被误当作同步点。
	if !synchronousEventForScope("PreToolUse", nil) {
		t.Fatal("Hermes 不暴露 PreToolUse，不应让共享的同步点失效")
	}
	if !synchronousEventForScope("UserPromptSubmit", nil) {
		t.Fatal("Hermes 不暴露 UserPromptSubmit，不应让共享的同步点失效")
	}
	if !redactableEventForScope("PreToolUse", nil) {
		t.Fatal("Hermes 不暴露 PreToolUse，不应让共享的可改写点失效")
	}
	// pre_tool_call 只由 Hermes 声明：无 scope 必须拒绝，显式 scope 才允许。
	if synchronousEventForScope("pre_tool_call", nil) {
		t.Fatal("Hermes 专属同步点 pre_tool_call 不得被无 scope 策略使用")
	}
	if !synchronousEventForScope("pre_tool_call", []string{"hermes"}) {
		t.Fatal("显式 products: [hermes] 时 pre_tool_call 应可阻断")
	}
	if synchronousEventForScope("post_tool_call", nil) || synchronousEventForScope("post_tool_call", []string{"hermes"}) {
		t.Fatal("Hermes 只观察事件 post_tool_call 不得作为 deny 点")
	}
}

// TestHermesPolicyRequiresExplicitProducts 验证策略解析层与 catalog 一致：
// 未限定 scope.products 的 Hermes 同步点 deny 被拒绝，显式 scope.products:
// ["hermes"] 被接受；只 Observe 的 post_tool_call 即使限定 scope 也被拒绝。
func TestHermesPolicyRequiresExplicitProducts(t *testing.T) {
	const policyTemplate = `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: hermes-scope-test
spec:
  mode: block
%s
  rules:
    - id: deny-hermes-event
      priority: 1
      when:
        event: %s
      then:
        action: deny
`
	hermesScope := "  scope:\n    products: [\"hermes\"]"
	cases := []struct {
		name    string
		scope   string
		event   string
		wantErr bool
	}{
		{"未写 scope.products 的 Hermes 同步点 deny 被拒绝", "", "pre_tool_call", true},
		{"显式 scope.products 允许 Hermes 同步点 deny", hermesScope, "pre_tool_call", false},
		{"显式 scope.products 但事件只 Observe 时拒绝", hermesScope, "post_tool_call", true},
		{"显式 products 指向其他产品时不认可 Hermes 事件", "  scope:\n    products: [\"codex\"]", "pre_tool_call", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := fmt.Sprintf(policyTemplate, tc.scope, tc.event)
			p, err := ParsePolicyYAML([]byte(doc), "rev-hermes-scope")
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
			if len(p.Products) != 1 || p.Products[0] != "hermes" {
				t.Fatalf("scope.products 应为 [hermes]，得到 %v", p.Products)
			}
		})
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
