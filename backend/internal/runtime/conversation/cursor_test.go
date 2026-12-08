package conversation

import (
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// cursorEvent builds a Cursor hook event. The conversation projection picks
// the profile from Options.Product, so tests must not reuse the claude helper.
func cursorEvent(id string, sequence int64, name string, normalized map[string]any) runtime.StoredEvent {
	event := conversationEvent(id, sequence, name, normalized, nil)
	event.AgentProduct = "cursor"
	return event
}

func projectCursor(events []runtime.StoredEvent, sensitive bool) Result {
	return Project(Options{
		SessionID: "session-1",
		Product:   "cursor",
		Events:    events,
		Sensitive: sensitive,
		TurnLimit: DefaultTurnLimit,
	})
}

func requireSingleTool(t *testing.T, items []Item, name, status string) Item {
	t.Helper()
	tools := findItems(Result{Items: items}, KindToolCall)
	if len(tools) != 1 {
		t.Fatalf("tool items = %d, want 1: %+v", len(tools), tools)
	}
	if tools[0].Tool == nil || tools[0].Tool.Name != name {
		t.Fatalf("tool name = %+v, want %q", tools[0].Tool, name)
	}
	if tools[0].Tool.Status != status {
		t.Fatalf("tool status = %q, want %q", tools[0].Tool.Status, status)
	}
	return tools[0]
}

func hasEventID(item Item, id string) bool {
	for _, eventID := range item.EventIDs {
		if eventID == id {
			return true
		}
	}
	return false
}

// TestProjectFoldsCursorShellAlias 覆盖 Cursor 同时触发 preToolUse 与
// beforeShellExecution 的两种到达顺序：一次调用只投影一个工具项，别名
// 开始/结束事件作为附加来源保留。
func TestProjectFoldsCursorShellAlias(t *testing.T) {
	for _, tc := range []struct {
		name  string
		order []runtime.StoredEvent
	}{
		{
			name: "primary-first",
			order: []runtime.StoredEvent{
				cursorEvent("p1", 1, "preToolUse", map[string]any{
					"tool_name": "Shell", "tool_use_id": "call_1",
					"tool_input": map[string]any{"command": "ls"},
				}),
				cursorEvent("b1", 2, "beforeShellExecution", map[string]any{"command": "ls"}),
				cursorEvent("p2", 3, "postToolUse", map[string]any{
					"tool_name": "Shell", "tool_use_id": "call_1",
					"tool_output": map[string]any{"stdout": "ok"},
				}),
				cursorEvent("b2", 4, "afterShellExecution", map[string]any{"command": "ls", "output": "ok"}),
			},
		},
		{
			name: "alias-first",
			order: []runtime.StoredEvent{
				cursorEvent("b1", 1, "beforeShellExecution", map[string]any{"command": "ls"}),
				cursorEvent("p1", 2, "preToolUse", map[string]any{
					"tool_name": "Shell", "tool_use_id": "call_1",
					"tool_input": map[string]any{"command": "ls"},
				}),
				cursorEvent("p2", 3, "postToolUse", map[string]any{
					"tool_name": "Shell", "tool_use_id": "call_1",
					"tool_output": map[string]any{"stdout": "ok"},
				}),
				cursorEvent("b2", 4, "afterShellExecution", map[string]any{"command": "ls", "output": "ok"}),
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := make([]runtime.StoredEvent, len(tc.order))
			copy(events, tc.order)
			for i := range events {
				if events[i].NativeEventName == "preToolUse" || events[i].NativeEventName == "postToolUse" {
					events[i].NativeToolID = "call_1"
				}
			}
			result := projectCursor(events, true)
			tool := requireSingleTool(t, result.Items, "Shell", ToolOK)
			for _, id := range []string{"p1", "b1", "p2", "b2"} {
				if !hasEventID(tool, id) {
					t.Fatalf("event %s missing from %+v", id, tool.EventIDs)
				}
			}
			if tool.Attrs["native_event_name"] != nil {
				t.Fatalf("merged call must not be labelled as an alias-only item: %+v", tool.Attrs)
			}
		})
	}
}

// TestProjectFoldsCursorReadAlias 确认读文件不再因为 afterFileEdit 不出现而
// 永远显示“结果未观测”。
func TestProjectFoldsCursorReadAlias(t *testing.T) {
	pre := cursorEvent("p1", 1, "preToolUse", map[string]any{
		"tool_name": "Read", "tool_use_id": "call_read",
		"tool_input": map[string]any{"file_path": "/tmp/a"},
	})
	pre.NativeToolID = "call_read"
	post := cursorEvent("p2", 3, "postToolUse", map[string]any{
		"tool_name": "Read", "tool_use_id": "call_read",
		"tool_output": map[string]any{"content": "ok"},
	})
	post.NativeToolID = "call_read"
	events := []runtime.StoredEvent{
		pre,
		cursorEvent("r1", 2, "beforeReadFile", map[string]any{"file_path": "/tmp/a"}),
		post,
	}
	result := projectCursor(events, true)
	tool := requireSingleTool(t, result.Items, "Read", ToolOK)
	if !hasEventID(tool, "r1") {
		t.Fatalf("beforeReadFile must stay on the merged item: %+v", tool.EventIDs)
	}
}

// TestProjectKeepsCursorAliasOnlyCall 覆盖只触发专用事件的表面（CLI）：
// beforeShellExecution/afterShellExecution 仍独立成一个工具项。
func TestProjectKeepsCursorAliasOnlyCall(t *testing.T) {
	events := []runtime.StoredEvent{
		cursorEvent("b1", 1, "beforeShellExecution", map[string]any{"command": "ls"}),
		cursorEvent("b2", 2, "afterShellExecution", map[string]any{"command": "ls", "output": "ok"}),
	}
	result := projectCursor(events, true)
	tool := requireSingleTool(t, result.Items, "Shell", ToolOK)
	if tool.Attrs["native_event_name"] != "beforeShellExecution" {
		t.Fatalf("alias-only item must keep its source event: %+v", tool.Attrs)
	}
}

// TestProjectCursorAliasEndDoesNotDuplicate 覆盖别名结束事件先到、通用结束
// 事件后到的顺序：重复结束只作为附加来源，不新增未配对项。
func TestProjectCursorAliasEndDoesNotDuplicate(t *testing.T) {
	pre := cursorEvent("p1", 1, "preToolUse", map[string]any{
		"tool_name": "Shell", "tool_use_id": "call_1",
	})
	pre.NativeToolID = "call_1"
	post := cursorEvent("p2", 4, "postToolUse", map[string]any{
		"tool_name": "Shell", "tool_use_id": "call_1",
		"tool_output": map[string]any{"stdout": "ok"},
	})
	post.NativeToolID = "call_1"
	events := []runtime.StoredEvent{
		pre,
		cursorEvent("b1", 2, "beforeShellExecution", map[string]any{"command": "ls"}),
		cursorEvent("b2", 3, "afterShellExecution", map[string]any{"command": "ls"}),
		post,
	}
	result := projectCursor(events, true)
	tool := requireSingleTool(t, result.Items, "Shell", ToolOK)
	if !hasEventID(tool, "b2") || !hasEventID(tool, "p2") {
		t.Fatalf("both end events must stay on the merged item: %+v", tool.EventIDs)
	}
}

// TestProjectIgnoresCursorAfterFileEdit 确认编辑完成观察不再冒充读文件的
// 结束事件，也不单独生成工具项。
func TestProjectIgnoresCursorAfterFileEdit(t *testing.T) {
	pre := cursorEvent("p1", 1, "preToolUse", map[string]any{
		"tool_name": "Write", "tool_use_id": "call_write",
	})
	pre.NativeToolID = "call_write"
	post := cursorEvent("p2", 2, "postToolUse", map[string]any{
		"tool_name": "Write", "tool_use_id": "call_write",
		"tool_output": map[string]any{"ok": true},
	})
	post.NativeToolID = "call_write"
	events := []runtime.StoredEvent{
		pre,
		post,
		cursorEvent("e1", 3, "afterFileEdit", map[string]any{"file_path": "/tmp/a"}),
	}
	result := projectCursor(events, true)
	requireSingleTool(t, result.Items, "Write", ToolOK)
}
