package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// 播种数据必须能被控制台按原生工具 ID 关联：Pre/Post 成对出现、共享同一
// tool_use_id，并且带工作目录。否则告警详情会把种子缺口显示成
// “缺少 tool_use_id / 工作目录未采集”。
func TestToolCallBatchEmitsPairedEventsWithToolID(t *testing.T) {
	base := runtime.Event{AgentProduct: "claude-code", Surface: "cli", NativeSessionID: "e2e-test"}
	start := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)

	events, err := toolCallBatch(base, "20261211T000000", 0, 2, start, 2, 0)
	if err != nil {
		t.Fatalf("toolCallBatch: %v", err)
	}
	if len(events) != 4 {
		t.Fatalf("事件数 = %d，期望每次调用一对共 4 条", len(events))
	}
	seenIDs := map[string]bool{}
	for i := 0; i < len(events); i += 2 {
		pre, post := events[i], events[i+1]
		if pre.NativeEventName != "PreToolUse" || post.NativeEventName != "PostToolUse" {
			t.Fatalf("事件顺序 = %q/%q，期望 PreToolUse/PostToolUse", pre.NativeEventName, post.NativeEventName)
		}
		if pre.NativeToolID == "" || pre.NativeToolID != post.NativeToolID {
			t.Fatalf("Pre/Post native_tool_id = %q/%q，期望一致且非空", pre.NativeToolID, post.NativeToolID)
		}
		preFields := decodeSeedFields(t, pre.NormalizedJSON)
		postFields := decodeSeedFields(t, post.NormalizedJSON)
		if preFields["tool_use_id"] != pre.NativeToolID || postFields["tool_use_id"] != pre.NativeToolID {
			t.Fatalf("normalized tool_use_id 与信封不一致: pre=%v post=%v native=%q",
				preFields["tool_use_id"], postFields["tool_use_id"], pre.NativeToolID)
		}
		if preFields["cwd"] != "/home/e2e/project" || postFields["cwd"] != "/home/e2e/project" {
			t.Fatalf("工作目录缺失: pre=%v post=%v", preFields["cwd"], postFields["cwd"])
		}
		for _, event := range []runtime.Event{pre, post} {
			if seenIDs[event.EventID] {
				t.Fatalf("重复 event_id %q", event.EventID)
			}
			seenIDs[event.EventID] = true
		}
	}

	sensitive := decodeSeedFields(t, events[2].NormalizedJSON)
	input, _ := sensitive["tool_input"].(map[string]any)
	if command, _ := input["command"].(string); !strings.HasPrefix(command, "cat ~/.ssh/id_rsa") {
		t.Fatalf("sensitiveAt 调用未使用凭据外传命令: %v", input["command"])
	}
}

func TestToolCallBatchLongPayload(t *testing.T) {
	base := runtime.Event{AgentProduct: "claude-code"}
	events, err := toolCallBatch(base, "run", 0, 1, time.Now().UTC(), 5, 64)
	if err != nil {
		t.Fatalf("toolCallBatch: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("事件数 = %d", len(events))
	}
	fields := decodeSeedFields(t, events[0].NormalizedJSON)
	input, _ := fields["tool_input"].(map[string]any)
	command, _ := input["command"].(string)
	if len(command) <= 64 {
		t.Fatalf("长会话命令未被填充到 payload_bytes: %d", len(command))
	}
}

func decodeSeedFields(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("解析 normalized_fields: %v", err)
	}
	return fields
}
