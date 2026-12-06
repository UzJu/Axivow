package runtime

import "testing"

// cursorSpanEvents builds Cursor tool events with the native tool id attached
// to the generic pair, mirroring what the adapter stores.
func cursorSpanBuild(t *testing.T, events []StoredEvent) []Span {
	t.Helper()
	return BuildSpansFor(ProfilesFor("cursor"), SessionEnded, "sess-cursor", events, nil)
}

func cursorSpanTools(spans []Span) []Span {
	var out []Span
	for _, span := range spans {
		if span.Kind == spanKindTool {
			out = append(out, span)
		}
	}
	return out
}

// TestCursorAliasBothPathsSingleSpan 确认 preToolUse 与 beforeShellExecution
// 同时出现时只生成一个工具区间，别名事件登记为来源。
func TestCursorAliasBothPathsSingleSpan(t *testing.T) {
	pre := spanTestEvent(t, "p1", "preToolUse", 1, map[string]any{"tool_name": "Shell"})
	pre.NativeToolID = "call_1"
	post := spanTestEvent(t, "p2", "postToolUse", 3, map[string]any{"tool_name": "Shell"})
	post.NativeToolID = "call_1"
	events := []StoredEvent{
		pre,
		spanTestEvent(t, "b1", "beforeShellExecution", 2, map[string]any{"command": "ls"}),
		post,
		spanTestEvent(t, "b2", "afterShellExecution", 4, map[string]any{"output": "ok"}),
	}
	tools := cursorSpanTools(cursorSpanBuild(t, events))
	if len(tools) != 1 {
		t.Fatalf("tool spans = %d, want 1: %+v", len(tools), tools)
	}
	if tools[0].Name != "tool:Shell" || tools[0].Status != spanStatusOK || tools[0].Incomplete {
		t.Fatalf("unexpected tool span: %+v", tools[0])
	}
	ids, _ := tools[0].Attributes["alias_event_ids"].([]string)
	found := false
	for _, id := range ids {
		if id == "b1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("alias start missing from span attrs: %+v", tools[0].Attributes)
	}
}

// TestCursorAliasFirstOrderSingleSpan 覆盖别名先于通用开始事件到达的顺序：
// 通用事件提升同一区间，通用结束事件按原生 ID 闭合。
func TestCursorAliasFirstOrderSingleSpan(t *testing.T) {
	pre := spanTestEvent(t, "p1", "preToolUse", 2, map[string]any{"tool_name": "Shell"})
	pre.NativeToolID = "call_1"
	post := spanTestEvent(t, "p2", "postToolUse", 3, map[string]any{"tool_name": "Shell"})
	post.NativeToolID = "call_1"
	events := []StoredEvent{
		spanTestEvent(t, "b1", "beforeShellExecution", 1, map[string]any{"command": "ls"}),
		pre,
		post,
		spanTestEvent(t, "b2", "afterShellExecution", 4, map[string]any{"output": "ok"}),
	}
	tools := cursorSpanTools(cursorSpanBuild(t, events))
	if len(tools) != 1 {
		t.Fatalf("tool spans = %d, want 1: %+v", len(tools), tools)
	}
	if tools[0].Status != spanStatusOK || tools[0].Attributes["primary_event_id"] != "p1" {
		t.Fatalf("unexpected promoted span: %+v", tools[0])
	}
}

// TestCursorAliasOnlyCallSingleSpan 覆盖只触发专用事件的表面：别名开始/结束
// 自成区间，状态正常。
func TestCursorAliasOnlyCallSingleSpan(t *testing.T) {
	events := []StoredEvent{
		spanTestEvent(t, "b1", "beforeShellExecution", 1, map[string]any{"command": "ls"}),
		spanTestEvent(t, "b2", "afterShellExecution", 2, map[string]any{"output": "ok"}),
	}
	tools := cursorSpanTools(cursorSpanBuild(t, events))
	if len(tools) != 1 || tools[0].Status != spanStatusOK {
		t.Fatalf("alias-only call must close on its own: %+v", tools)
	}
	if tools[0].Attributes["pairing"] != spanPairingAlias {
		t.Fatalf("pairing = %+v", tools[0].Attributes["pairing"])
	}
}

// TestCursorAliasEndClosesGenericSpan 确认通用结束事件缺失时，别名结束事件
// 仍能闭合同一次调用的区间，而不是留下悬挂区间。
func TestCursorAliasEndClosesGenericSpan(t *testing.T) {
	pre := spanTestEvent(t, "p1", "preToolUse", 1, map[string]any{"tool_name": "Shell"})
	pre.NativeToolID = "call_1"
	events := []StoredEvent{
		pre,
		spanTestEvent(t, "b1", "beforeShellExecution", 2, map[string]any{"command": "ls"}),
		spanTestEvent(t, "b2", "afterShellExecution", 3, map[string]any{"output": "ok"}),
	}
	tools := cursorSpanTools(cursorSpanBuild(t, events))
	if len(tools) != 1 || tools[0].Status != spanStatusOK || tools[0].Incomplete {
		t.Fatalf("alias end must close the generic span: %+v", tools)
	}
}

// TestCursorReadAliasFoldsIntoPrimarySpan 确认读文件的别名开始事件折叠进
// preToolUse 区间，不再因为缺少 afterFileEdit 而悬挂。
func TestCursorReadAliasFoldsIntoPrimarySpan(t *testing.T) {
	pre := spanTestEvent(t, "p1", "preToolUse", 1, map[string]any{"tool_name": "Read"})
	pre.NativeToolID = "call_read"
	post := spanTestEvent(t, "p2", "postToolUse", 3, map[string]any{"tool_name": "Read"})
	post.NativeToolID = "call_read"
	events := []StoredEvent{
		pre,
		spanTestEvent(t, "r1", "beforeReadFile", 2, map[string]any{"file_path": "/tmp/a"}),
		post,
	}
	tools := cursorSpanTools(cursorSpanBuild(t, events))
	if len(tools) != 1 || tools[0].Status != spanStatusOK {
		t.Fatalf("read call spans = %+v", tools)
	}
	if tools[0].EndAt.IsZero() || tools[0].Incomplete {
		t.Fatalf("read span must be closed by postToolUse: %+v", tools[0])
	}
}
