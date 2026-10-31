package runtime

import "testing"

func qoderCatalog(t *testing.T, product string) eventCatalog {
	t.Helper()
	catalogMu.RLock()
	defer catalogMu.RUnlock()
	catalog, ok := catalogs[product]
	if !ok {
		t.Fatalf("产品 %q 未注册事件目录", product)
	}
	return catalog
}

func TestQoderCatalogRegistersContractEvents(t *testing.T) {
	want := []string{
		"SessionStart", "SessionEnd", "UserPromptSubmit",
		"PreToolUse", "PostToolUse", "PostToolUseFailure",
		"PermissionRequest", "PermissionDenied", "Stop", "StopFailure",
		"SubagentStart", "SubagentStop", "PreCompact", "PostCompact",
		"Notification", "ConfigChange", "Elicitation", "ElicitationResult",
	}
	for _, product := range []string{"qoder", "qoder-cn"} {
		catalog := qoderCatalog(t, product)
		if len(catalog.events) != len(want) {
			t.Fatalf("%s 事件数 = %d，期望 %d", product, len(catalog.events), len(want))
		}
		for _, event := range want {
			if !catalog.events[event] {
				t.Fatalf("%s 缺少事件 %s", product, event)
			}
		}
		for _, excluded := range []string{"WorktreeCreate", "TaskCreated", "Setup", "FileChanged"} {
			if catalog.events[excluded] {
				t.Fatalf("%s 不应注册 %s", product, excluded)
			}
		}
	}
}

func TestQoderSynchronousEvents(t *testing.T) {
	for _, product := range []string{"qoder", "qoder-cn"} {
		for _, event := range []string{"UserPromptSubmit", "PreToolUse", "PermissionRequest"} {
			if !synchronousEventForProduct(product, event) {
				t.Fatalf("%s 的 %s 应为同步控制点", product, event)
			}
		}
		for _, event := range []string{"PostToolUse", "Stop", "SessionStart", "ElicitationResult"} {
			if synchronousEventForProduct(product, event) {
				t.Fatalf("%s 的 %s 不应是同步控制点", product, event)
			}
		}
	}
	if synchronousEventForProduct("qoder", "WorktreeCreate") {
		t.Fatal("未注册事件不应被当作同步控制点")
	}
}

func TestQoderRedactableOnlyPreToolUse(t *testing.T) {
	for _, product := range []string{"qoder", "qoder-cn"} {
		if !redactableEventForProduct(product, "PreToolUse") {
			t.Fatalf("%s 的 PreToolUse 应可改写", product)
		}
		for _, event := range []string{"UserPromptSubmit", "PermissionRequest", "PostToolUse"} {
			if redactableEventForProduct(product, event) {
				t.Fatalf("%s 的 %s 不应可改写", product, event)
			}
		}
	}
}

func TestQoderKnownFieldNames(t *testing.T) {
	fields := KnownFieldNamesFor("qoder")
	if len(fields) == 0 {
		t.Fatal("qoder 字段集不能为空")
	}
	seen := map[string]bool{}
	for _, field := range fields {
		seen[field] = true
	}
	for _, want := range []string{
		"prompt", "tool_name", "tool_input", "tool_response", "tool_use_id",
		"mcp_context", "mcp_server_name", "permission_suggestions", "error_type",
		"stop_hook_active", "last_assistant_message", "source", "trigger",
		"notification_type", "elicitation_id", "agent_id", "cwd", "model",
		"permission_mode",
	} {
		if !seen[want] {
			t.Fatalf("字段集缺少 %s", want)
		}
	}
	for _, forbidden := range []string{"session_id", "transcript_path", "hook_event_name"} {
		if seen[forbidden] {
			t.Fatalf("字段集不应包含原生透传字段 %s", forbidden)
		}
	}
	if got := KnownFieldNamesFor("qoder-cn"); len(got) != len(fields) {
		t.Fatalf("国内版字段数 = %d，期望与国内版一致 %d", len(got), len(fields))
	}
	if KnownFieldNamesFor("unknown-product") != nil {
		t.Fatal("未知产品不应返回字段集")
	}
}

func TestQoderSurface(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "")
	if got := DetectSurfaceFor("qoder"); got != "cli" {
		t.Fatalf("qoder 默认表面 = %q，期望 cli", got)
	}
	if got := DetectSurfaceFor("qoder-cn"); got != "cli" {
		t.Fatalf("qoder-cn 默认表面 = %q，期望 cli", got)
	}
	t.Setenv("TERM_PROGRAM", "vscode")
	if got := DetectSurfaceFor("qoder"); got != "unknown" {
		t.Fatalf("嵌入式 IDE 终端表面 = %q，期望 unknown", got)
	}
}

func TestQoderExecutionStatus(t *testing.T) {
	for _, product := range []string{"qoder", "qoder-cn"} {
		if action, status := DecisionLabelsFor(product, Decision{Action: ActionDeny}); action != "denied" || status != "emitted_deny" {
			t.Fatalf("%s deny 标签 = %s/%s", product, action, status)
		}
		if action, status := DecisionLabelsFor(product, Decision{Action: ActionRedact}); action != "redacted" || status != "emitted_redact" {
			t.Fatalf("%s redact 标签 = %s/%s", product, action, status)
		}
		if _, status := DecisionLabelsFor(product, Decision{WouldAction: ActionDeny}); status != "not_applied" {
			t.Fatalf("%s 未执行决定不应声称已生效", product)
		}
	}
}
