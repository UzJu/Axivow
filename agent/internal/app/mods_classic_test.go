package app

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

// numberText 统一 json.Number / float64 的数值比较，避免断言依赖 DLP 内部
// 是否发生过 JSON 往返。
func numberText(value any) string {
	switch typed := value.(type) {
	case json.Number:
		return typed.String()
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		return ""
	}
}

// TestIngestModsClassicPostToolUseCorrelatesResult 确认 classic.PostToolUse 回退
// 路径与 Go Settings Hook 使用同一事件名和 tool_use_id，否则告警详情无法按
// tool_use_id 找到工具结果。
func TestIngestModsClassicPostToolUseCorrelatesResult(t *testing.T) {
	a, spool := newModsTestApp(t)
	a.ingestModsEvent("classic.PostToolUse", modsBody(t, "classic.PostToolUse", "session-1", map[string]any{
		"hook_event_name": "PostToolUse",
		"session_id":      "session-1",
		"cwd":             "/workspace",
		"tool_name":       "Bash",
		"tool_use_id":     "toolu_01ABC",
		"tool_input":      map[string]any{"command": "ls"},
		"tool_response":   map[string]any{"stdout": "ok"},
		"duration_ms":     12,
	}))

	records := readModsRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("事件数 = %d", len(records))
	}
	rec := records[0]
	if rec.NativeEventName != "PostToolUse" {
		t.Fatalf("NativeEventName = %q，期望 PostToolUse", rec.NativeEventName)
	}
	if rec.NativeToolID != "toolu_01ABC" {
		t.Fatalf("NativeToolID = %q，期望 toolu_01ABC", rec.NativeToolID)
	}
	for key, want := range map[string]any{
		"tool_name":   "Bash",
		"tool_use_id": "toolu_01ABC",
		"cwd":         "/workspace",
	} {
		if got := rec.Fields[key]; got != want {
			t.Errorf("Fields[%s] = %#v，期望 %#v", key, got, want)
		}
	}
	if got := numberText(rec.Fields["duration_ms"]); got != "12" {
		t.Errorf("duration_ms = %q，期望 12", got)
	}
	response, ok := rec.Fields["tool_response"].(map[string]any)
	if !ok || response["stdout"] != "ok" {
		t.Fatalf("tool_response = %#v", rec.Fields["tool_response"])
	}
	// 原始 Mods 来源仍然保留，不能因为规范化事件名而丢失入口信息。
	if rec.Fields["mods_event"] != "classic.PostToolUse" {
		t.Fatalf("mods_event = %#v", rec.Fields["mods_event"])
	}
}

// TestIngestModsClassicPostToolUseFailureFields 确认失败回执保留 error /
// is_interrupt / duration_ms，且不伪造 tool_response。
func TestIngestModsClassicPostToolUseFailureFields(t *testing.T) {
	a, spool := newModsTestApp(t)
	a.ingestModsEvent("classic.PostToolUseFailure", modsBody(t, "classic.PostToolUseFailure", "session-1", map[string]any{
		"hook_event_name": "PostToolUseFailure",
		"session_id":      "session-1",
		"tool_name":       "Bash",
		"tool_use_id":     "toolu_fail",
		"tool_input":      map[string]any{"command": "npm test"},
		"error":           "Exit code 1",
		"is_interrupt":    false,
		"duration_ms":     4187,
	}))

	records := readModsRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("事件数 = %d", len(records))
	}
	rec := records[0]
	if rec.NativeEventName != "PostToolUseFailure" || rec.NativeToolID != "toolu_fail" {
		t.Fatalf("事件 = %q / tool = %q", rec.NativeEventName, rec.NativeToolID)
	}
	if got := rec.Fields["error"]; got != "Exit code 1" {
		t.Fatalf("error = %#v", got)
	}
	if got, ok := rec.Fields["is_interrupt"]; !ok || got != false {
		t.Fatalf("is_interrupt = %#v（存在=%v）", got, ok)
	}
	if got := numberText(rec.Fields["duration_ms"]); got != "4187" {
		t.Fatalf("duration_ms = %q，期望 4187", got)
	}
	if _, ok := rec.Fields["tool_response"]; ok {
		t.Fatal("PostToolUseFailure 不得伪造 tool_response")
	}
}

// TestIngestModsClassicLiftedFieldsAreScrubbed 确认提升发生在 DLP 之前：
// 工具返回里的凭证仍会被脱敏，不会因为同时出现在 payload 顶层而泄漏。
func TestIngestModsClassicLiftedFieldsAreScrubbed(t *testing.T) {
	a, spool := newModsTestApp(t)
	a.ingestModsEvent("classic.PostToolUse", modsBody(t, "classic.PostToolUse", "session-1", map[string]any{
		"hook_event_name": "PostToolUse",
		"session_id":      "session-1",
		"tool_name":       "Bash",
		"tool_use_id":     "toolu_secret",
		"tool_response":   "export KEY=sk-ant-api0123456789abcdef",
	}))

	records := readModsRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("事件数 = %d", len(records))
	}
	rec := records[0]
	response, _ := rec.Fields["tool_response"].(string)
	if strings.Contains(response, "sk-ant-api0123456789abcdef") {
		t.Fatalf("提升后的 tool_response 泄漏原始凭证: %q", response)
	}
	if !strings.Contains(response, "已脱敏") {
		t.Fatalf("提升后的 tool_response 未见脱敏占位符: %q", response)
	}
	if strings.Contains(string(rec.Raw), "sk-ant-api0123456789abcdef") {
		t.Fatal("Raw 载荷泄漏原始凭证")
	}
}

// TestIngestModsClassicUserPromptSubmitLiftsPrompt 确认 classic 回退路径把
// 用户消息正文与 prompt_id 提升到规范化字段，供后端从
// classic.UserPromptSubmit 投影 message.user；prompt.* 结构化事件仍只保留摘要。
func TestIngestModsClassicUserPromptSubmitLiftsPrompt(t *testing.T) {
	a, spool := newModsTestApp(t)
	a.ingestModsEvent("classic.UserPromptSubmit", modsBody(t, "classic.UserPromptSubmit", "session-1", map[string]any{
		"hook_event_name": "UserPromptSubmit",
		"session_id":      "session-1",
		"prompt":          "请检查依赖",
		"prompt_id":       "prompt-01",
	}))

	records := readModsRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("事件数 = %d", len(records))
	}
	rec := records[0]
	if rec.NativeEventName != "UserPromptSubmit" {
		t.Fatalf("NativeEventName = %q，期望 UserPromptSubmit", rec.NativeEventName)
	}
	if got := rec.Fields["prompt"]; got != "请检查依赖" {
		t.Fatalf("prompt = %#v", got)
	}
	if got := rec.Fields["prompt_id"]; got != "prompt-01" {
		t.Fatalf("prompt_id = %#v", got)
	}
}

// TestIngestModsClassicOtherEventsKeepNormalizedName 确认只有 classic.<Event>
// 去前缀，普通 Mods 事件仍使用 Mods 规范化名称。
func TestIngestModsClassicOtherEventsKeepNormalizedName(t *testing.T) {
	a, spool := newModsTestApp(t)
	a.ingestModsEvent("classic.UserPromptSubmit", modsBody(t, "classic.UserPromptSubmit", "session-1", map[string]any{
		"hook_event_name": "UserPromptSubmit",
		"prompt":          "hello",
	}))
	a.ingestModsEvent("tool.call", modsBody(t, "tool.call", "session-1", map[string]any{
		"tool": "Bash",
	}))

	records := readModsRecords(t, spool)
	if len(records) != 2 {
		t.Fatalf("事件数 = %d", len(records))
	}
	if records[0].NativeEventName != "UserPromptSubmit" {
		t.Fatalf("classic 事件名 = %q", records[0].NativeEventName)
	}
	if records[1].NativeEventName != "ModsToolCall" {
		t.Fatalf("普通 Mods 事件名 = %q", records[1].NativeEventName)
	}
}

// classic.PostToolBatch 回退路径必须保留 tool_calls，否则批次事实在
// Settings Hook 不可用的端点上完全丢失。
func TestIngestModsClassicPostToolBatchKeepsToolCalls(t *testing.T) {
	a, spool := newModsTestApp(t)
	a.ingestModsEvent("classic.PostToolBatch", modsBody(t, "classic.PostToolBatch", "session-1", map[string]any{
		"hook_event_name": "PostToolBatch",
		"session_id":      "session-1",
		"tool_calls": []any{
			map[string]any{"tool_name": "Read", "tool_use_id": "toolu_1", "tool_input": map[string]any{"file_path": "/tmp/a"}},
			map[string]any{"tool_name": "Bash", "tool_use_id": "toolu_2", "tool_input": map[string]any{"command": "ls"}},
		},
	}))

	records := readModsRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("事件数 = %d", len(records))
	}
	rec := records[0]
	if rec.NativeEventName != "PostToolBatch" {
		t.Fatalf("NativeEventName = %q，期望 PostToolBatch", rec.NativeEventName)
	}
	calls, ok := rec.Fields["tool_calls"].([]any)
	if !ok || len(calls) != 2 {
		t.Fatalf("tool_calls = %#v", rec.Fields["tool_calls"])
	}
	first, ok := calls[0].(map[string]any)
	if !ok || first["tool_name"] != "Read" {
		t.Fatalf("tool_calls[0] = %#v", calls[0])
	}
}
