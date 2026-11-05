package runtime

import (
	"encoding/json"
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
