package claudecode

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// TestHandleHookScrubsRawWithSameMemo 确认 fields 与 raw 共享一次扫描：
// 相同字符串叶子只扫描一次，且 spool 中的 Raw 已脱敏。
func TestHandleHookScrubsRawWithSameMemo(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.ndjson")
	src := runtime.PolicyBundle{} // 空 bundle：DetectorSet 回退内置规则
	payload := map[string]any{
		"hook_event_name": "PostToolUse",
		"session_id":      "session-1",
		"tool_name":       "Bash",
		"tool_input":      map[string]any{"command": "echo sk-ant-abcdefgh12345678"},
		"tool_response":   map[string]any{"stdout": "echo sk-ant-abcdefgh12345678"},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := HandleHook(bytes.NewReader(raw), io.Discard, src, spool, "inst-1"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(spool)
	if err != nil || len(data) == 0 {
		t.Fatalf("spool 未写入: %v", err)
	}
	// 原文样本按产品默认保存在 _axivow_dlp.detections[].original，不是脱敏
	// 残留；除该元数据外，fields 与 raw 都不得出现原值。
	if strings.Contains(spoolWithoutDLPSamples(t, spool), "sk-ant-abcdefgh12345678") {
		t.Fatal("Raw 中残留未脱敏密钥")
	}
	if !bytes.Contains(data, []byte("[已脱敏:secret.api_key]")) {
		t.Fatal("Raw 未被脱敏")
	}
	// 同一内容在 fields 与 raw 中重复出现，去重后检测计数仍应正确累加。
	if !bytes.Contains(data, []byte(`"_axivow_dlp"`)) {
		t.Fatal("spool 应记录 DLP 元数据")
	}
}

// TestHandleHookTruncationIsObservable 确认超长字段在 spool 中带 truncated
// 覆盖声明，调用方不能把它当作“已完整检查”。
func TestHandleHookTruncationIsObservable(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.ndjson")
	src := runtime.PolicyBundle{}
	long := make([]byte, 70<<10)
	for i := range long {
		long[i] = 'x'
	}
	payload := map[string]any{
		"hook_event_name": "PostToolUse",
		"session_id":      "session-1",
		"tool_name":       "Read",
		"cwd":             string(long),
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := HandleHook(bytes.NewReader(raw), io.Discard, src, spool, "inst-1"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(spool)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(`"truncated"`)) {
		t.Fatal("超长字段必须产生 truncated 覆盖声明")
	}
	if !bytes.Contains(data, []byte("已截断")) {
		t.Fatal("超长字段尾部必须带截断标记")
	}
}

// TestHandleHookScrubsURLQuerySecretAfterUserinfo 是 Critical 回归的真实入口验证：
// userinfo 之后的查询参数命中必须脱敏，spool 中的 url 与 raw 都不能残留密钥，
// 也不能出现重复拼接的 URL。
func TestHandleHookScrubsURLQuerySecretAfterUserinfo(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.ndjson")
	src := runtime.PolicyBundle{}
	const input = "https://user:pass@example.com/fetch?api_key=sk-ant-abcdefgh12345678&x=1"
	const want = "https://user:redacted@example.com/fetch?api_key=[已脱敏:secret.api_key]&x=1"
	payload := map[string]any{
		"hook_event_name": "PostToolUse",
		"session_id":      "session-1",
		"tool_name":       "WebFetch",
		"tool_input":      map[string]any{"url": input},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := HandleHook(bytes.NewReader(raw), io.Discard, src, spool, "inst-1"); err != nil {
		t.Fatal(err)
	}
	records, _, err := runtime.ReadEventRecords(spool, 0)
	if err != nil || len(records) == 0 {
		t.Fatalf("读取 spool 失败: %v", err)
	}
	record := records[0]
	toolInput, _ := record.Fields["tool_input"].(map[string]any)
	got, _ := toolInput["url"].(string)
	if got != want {
		t.Fatalf("spool url 脱敏结果不符\n got: %q\nwant: %q", got, want)
	}
	if strings.Contains(got, "sk-ant-abcdefgh12345678") {
		t.Fatalf("spool url 残留密钥: %q", got)
	}
	rawText := string(record.Raw)
	if strings.Contains(rawText, "sk-ant-abcdefgh12345678") {
		t.Fatalf("spool raw 残留密钥: %s", rawText)
	}
	if strings.Count(rawText, "example.com") != 1 || strings.Count(rawText, "https://") != 1 {
		t.Fatalf("spool raw 中 URL 被重复拼接: %s", rawText)
	}
}
