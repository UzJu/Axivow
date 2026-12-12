package claudecode

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// TestNormalizeMessageDisplayDeltaFields 确认 MessageDisplay 的流式正文与消息
// 标识进入规范化字段，同时不改变原有 content 行为。
func TestNormalizeMessageDisplayDeltaFields(t *testing.T) {
	const input = `{
		"hook_event_name":"MessageDisplay",
		"session_id":"s1",
		"delta":"你好，世界",
		"message_id":"msg_01",
		"index":3,
		"final":false,
		"content":"完整正文"
	}`
	var event HookEvent
	if err := json.Unmarshal([]byte(input), &event); err != nil {
		t.Fatal(err)
	}
	fields := normalize(event).Fields
	for key, want := range map[string]any{
		"text_delta":    "你好，世界",
		"message_id":    "msg_01",
		"message_index": 3,
		"final":         false,
		"content":       "完整正文",
	} {
		if got := fields[key]; got != want {
			t.Errorf("字段 %s = %#v，期望 %#v", key, got, want)
		}
	}
	if _, ok := fields["text_delta_truncated"]; ok {
		t.Errorf("未截断的 delta 不应携带 text_delta_truncated: %#v", fields)
	}
}

// TestTruncateTextDeltaKeepsUTF8Boundary 确认按字节上限截断时不切断多字节
// 字符，避免产生非法 UTF-8 文本。
func TestTruncateTextDeltaKeepsUTF8Boundary(t *testing.T) {
	delta := strings.Repeat("好", maxTextDeltaBytes)
	got, truncated := truncateTextDelta(delta)
	if !truncated {
		t.Fatal("超长 delta 应被截断")
	}
	if len(got) > maxTextDeltaBytes {
		t.Fatalf("截断后长度 = %d，超过上限 %d", len(got), maxTextDeltaBytes)
	}
	if !utf8.ValidString(got) {
		t.Fatal("截断后不是合法 UTF-8")
	}
}

// TestHookMessageDisplayDeltaTruncatedAndScrubbed 确认超长 delta 截断后仍经过
// DLP 脱敏，并在 field_coverage 显式标记 truncated，而不是静默截断。
func TestHookMessageDisplayDeltaTruncatedAndScrubbed(t *testing.T) {
	const secret = "sk-ant-api0123456789abcdef"
	delta := secret + strings.Repeat("a", maxTextDeltaBytes)
	input, err := json.Marshal(map[string]any{
		"hook_event_name": "MessageDisplay",
		"session_id":      "s1",
		"delta":           delta,
		"message_id":      "msg_trunc",
		"index":           0,
		"final":           true,
	})
	if err != nil {
		t.Fatal(err)
	}
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	var out bytes.Buffer
	if err := HandleHook(bytes.NewReader(input), &out, runtime.DefaultObservePolicy(), spool, "inst-test"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(spool)
	if err != nil {
		t.Fatal(err)
	}
	// 默认策略 captureOriginal=false，不保存命中原文样本；除 permitted 的
	// 脱敏元数据外，其余正文必须完全脱敏。
	if strings.Contains(spoolWithoutDLPSamples(t, spool), secret) {
		t.Fatalf("spool 正文泄漏 delta 原始凭证: %s", data)
	}
	records, _, err := runtime.ReadEventRecords(spool, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 {
		t.Fatalf("spool 事件数 = %d，期望 1", len(records))
	}
	rec := records[0]
	text, _ := rec.Fields["text_delta"].(string)
	if len(text) > maxTextDeltaBytes {
		t.Fatalf("规范化 text_delta 长度 = %d，超过上限 %d", len(text), maxTextDeltaBytes)
	}
	if !strings.Contains(text, "已脱敏") {
		t.Fatalf("规范化 text_delta 未经过 DLP 脱敏: %q", text)
	}
	if rec.Fields["text_delta_truncated"] != true {
		t.Fatalf("截断后应写入 text_delta_truncated，实际 fields=%#v", rec.Fields)
	}
	// spool 往返后数字字段解码为 float64；只比较数值语义。
	index, indexOK := rec.Fields["message_index"].(float64)
	if rec.Fields["message_id"] != "msg_trunc" || !indexOK || index != 0 || rec.Fields["final"] != true {
		t.Fatalf("消息标识字段 = %#v", rec.Fields)
	}
	truncated := false
	for _, coverage := range rec.Coverage {
		if coverage.Path != "text_delta" {
			continue
		}
		if coverage.State == runtime.CoverageObserved {
			t.Fatalf("截断后不应保留 observed 覆盖: %#v", coverage)
		}
		if coverage.State == runtime.CoverageTruncated {
			truncated = true
		}
	}
	if !truncated {
		t.Fatalf("field_coverage 缺少 text_delta: truncated: %#v", rec.Coverage)
	}
}
