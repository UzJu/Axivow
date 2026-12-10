package runtime

import (
	"reflect"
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
	// Codex 0.164.0 的官方 Hook 目录。
	official := []string{
		"Interrupt", "PermissionRequest", "PostCompact", "PostToolUse",
		"PreCompact", "PreToolUse", "SessionEnd", "SessionStart", "Stop",
		"SubagentStart", "SubagentStop", "UserPromptSubmit", "PreModelRequest", "PostModelRequest",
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

	// 不存在的旧事件名不得进入目录。
	for _, legacy := range []string{
		"TurnStart", "TurnEnd", "ToolCall", "ToolResult",
		"PostToolUseFailure", "Notification", "ConfigChange", "FileChanged",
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
	want := []string{"ConfigChange", "PermissionRequest", "PostToolBatch", "PreSkillShellCommand", "PreToolUse", "UserPromptSubmit"}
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
	// Hermes 0.22.5 shell Hook 注册目录。
	want := []string{
		"agent_loop_stopped",
		"api_request_error",
		"gateway_platform_event",
		"kanban_task_blocked",
		"kanban_task_claimed",
		"kanban_task_completed",
		"on_human_input_request",
		"on_human_input_resolved",
		"on_interim_message",
		"on_kanban_dispatch_tick",
		"on_kanban_task_updated",
		"on_kanban_worker_exited",
		"on_kanban_worker_spawned",
		"on_kanban_worker_stale_claim",
		"on_room_member_activity",
		"on_session_delete",
		"on_session_end",
		"on_session_finalize",
		"on_session_open",
		"on_session_prompt",
		"on_session_prompt_settled",
		"on_session_reset",
		"on_session_start",
		"on_skill_lifecycle",
		"on_stream_delta",
		"on_stream_end",
		"on_stream_start",
		"on_tool_start",
		"post_api_request",
		"post_approval_response",
		"post_auxiliary_call",
		"post_compaction",
		"post_curator_run",
		"post_gateway_admission",
		"post_llm_call",
		"post_tool_call",
		"pre_api_request",
		"pre_approval_request",
		"pre_auxiliary_call",
		"pre_command",
		"pre_gateway_dispatch",
		"pre_llm_call",
		"pre_tool_call",
		"pre_transcription",
		"pre_verify",
		"subagent_start",
		"subagent_stop",
		"transform_llm_output",
		"transform_terminal_output",
		"transform_tool_result",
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
	for _, excluded := range []string{"transform_api_error_classification", "gateway_request", "approval_request", "kanban_update"} {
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

func TestKiloCatalogDoesNotLeakToOtherProducts(t *testing.T) {
	// 注册 Kilo 后，Claude Code/Codex 的事件、同步点和可改写集合保持不变；
	// 产品专属事件也不得被其他产品当成自己的控制点。
	claudeEvents := registeredEvents(t, "claude-code")
	codexEvents := registeredEvents(t, "codex")
	claudeSync := synchronousEvents(t, "claude-code")
	codexSync := synchronousEvents(t, "codex")

	RegisterProductEvents("kilocode", kilocodeEvents, kilocodeSynchronousEvents)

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
		}
	}
	for _, name := range []string{"PreToolUse", "PostToolUse", "UserPromptSubmit", "PermissionRequest"} {
		for _, registered := range registeredEvents(t, "kilocode") {
			if registered == name {
				t.Errorf("Kilo 目录不得包含 %s", name)
			}
		}
	}
	// 这才是“不泄漏”真正要防的风险：Kilo 的事件集合与 Claude/Codex 不相交，
	// 不得让既有的无 scope 共享策略在注册 Kilo 后失效。
	if !synchronousEventForProduct("claude-code", "PreToolUse") || !synchronousEventForProduct("codex", "PreToolUse") {
		t.Fatal("Kilo 注册不得影响既有产品的 PreToolUse 同步点声明")
	}
}
