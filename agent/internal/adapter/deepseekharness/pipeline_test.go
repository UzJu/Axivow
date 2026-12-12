package deepseekharness_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter/deepseekharness"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// 合成集成：真实夹具 -> HandleHook -> 事件 spool。这里验证插件到 Agent 的
// 身份、run 和工具关联；Backend 入库与页面属于独立状态，见计划 Task 5–7。

const fixtureDir = "testdata/sessions"

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(fixtureDir, name+".json"))
	if err != nil {
		t.Fatalf("读取夹具 %s: %v", name, err)
	}
	return data
}

func ingest(t *testing.T, spool string, payload []byte) {
	t.Helper()
	var out bytes.Buffer
	if err := deepseekharness.HandleHook(bytes.NewReader(payload), &out, runtime.Policy{}, spool, "instance-it"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
}

func readSpool(t *testing.T, path string) []runtime.EventRecord {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 spool: %v", err)
	}
	var records []runtime.EventRecord
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var rec runtime.EventRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("解析 spool 行: %v", err)
		}
		records = append(records, rec)
	}
	return records
}

func byEventID(records []runtime.EventRecord) map[string]runtime.EventRecord {
	out := map[string]runtime.EventRecord{}
	for _, rec := range records {
		out[rec.EventID] = rec
	}
	return out
}

func TestHarnessSessionObservabilityPipeline(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	names := []string{
		"created", "agent_created", "user_message", "tool_call",
		"tool_result_error", "agent_disposed",
	}
	for _, name := range names {
		ingest(t, spool, fixture(t, name))
	}
	records := readSpool(t, spool)
	if len(records) != len(names) {
		t.Fatalf("records = %d, want %d", len(records), len(names))
	}
	indexed := byEventID(records)

	toolCall, ok := indexed["fixture-tool-call"]
	if !ok {
		t.Fatal("tool/call missing")
	}
	if toolCall.NativeToolID != "call-fixture-1" || toolCall.SessionRunID != "run-fixture-2" {
		t.Fatalf("tool call identity = %+v", toolCall)
	}
	result, ok := indexed["fixture-tool-result-error"]
	if !ok {
		t.Fatal("tool/result missing")
	}
	if result.NativeToolID != "call-fixture-1" {
		t.Fatalf("tool result must carry the same native id, got %q", result.NativeToolID)
	}
	if fields := result.Fields; fields["tool_status"] != "error" {
		t.Fatalf("tool_status = %v", fields["tool_status"])
	}
	// session/created 的 pending run 被 agent/created 采用；resume 之后的
	// 消息、工具与释放属于新的 run。
	if got := indexed["fixture-agent-created"].SessionRunID; got != "run-fixture" {
		t.Fatalf("agent/created run = %q, want the pending run", got)
	}
	for _, id := range []string{"fixture-user-message", "fixture-tool-call", "fixture-agent-disposed"} {
		if indexed[id].SessionRunID != "run-fixture-2" {
			t.Fatalf("%s run = %q", id, indexed[id].SessionRunID)
		}
	}
	if indexed["fixture-agent-created"].NativeSchemaVersion != "v2" {
		t.Fatalf("v2 source must be versioned: %+v", indexed["fixture-agent-created"])
	}
}

func TestHarnessRetryKeepsIdentity(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	payload := fixture(t, "agent_created")
	ingest(t, spool, payload)
	ingest(t, spool, payload)
	records := readSpool(t, spool)
	if len(records) != 2 {
		t.Fatalf("records = %d", len(records))
	}
	if records[0].EventID != "fixture-agent-created" || records[1].EventID != records[0].EventID {
		t.Fatalf("retry changed the business identity: %q / %q", records[0].EventID, records[1].EventID)
	}
	if !records[0].ObservedAt.Equal(records[1].ObservedAt) {
		t.Fatalf("retry changed the source time: %v / %v", records[0].ObservedAt, records[1].ObservedAt)
	}
}

func TestHarnessSecretsStrippedBeforeSpool(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	const secret = "sk-abcdefghijklmnopqrstuvwxyz123456"
	payload := `{
	  "schema":"axivow.deepseek-harness.bridge/v2",
	  "event_id":"secret-1",
	  "event_name":"user/message",
	  "profile":"web",
	  "received_at_ms":1761912345000,
	  "event":{"id":"m1","content":[{"type":"text","text":"token ` + secret + `"}],"future":{"keep":true}},
	  "ctx":{"session_id":"sess-secret","agent_id":"a","run_id":"run-s","source_seq":1,
	         "harness_home":"/h","profile":"web","native_time":1761912345000}
	}`
	ingest(t, spool, []byte(payload))
	records := readSpool(t, spool)
	if len(records) != 1 {
		t.Fatalf("records = %d", len(records))
	}
	// 明文字段与原始载荷不得保留 secret。产品默认策略 captureOriginal=false
	// （与 backend DefaultSensitiveSection 一致），不得采集命中原文样本；仅在
	// 显式 captureOriginal=true 时才写入 _axivow_dlp.detections[].original。
	prompt, _ := records[0].Fields["prompt"].(string)
	if strings.Contains(prompt, secret) {
		t.Fatalf("prompt 字段必须已脱敏: %q", prompt)
	}
	if !strings.Contains(prompt, "[已脱敏:secret.api_key]") {
		t.Fatalf("prompt 字段缺少脱敏占位符: %q", prompt)
	}
	if strings.Contains(string(records[0].Raw), secret) {
		t.Fatal("原始载荷必须已脱敏")
	}
	if !strings.Contains(string(records[0].Raw), "keep") {
		t.Fatal("unknown native fields must be preserved and scrubbed, not dropped silently")
	}
	dlpMeta, err := json.Marshal(records[0].Fields["_axivow_dlp"])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(dlpMeta), secret) {
		t.Fatal("默认 captureOriginal=false 时不得采集命中原文样本")
	}
}

// 显式 captureOriginal=true 时命中原文样本进入受控的 _axivow_dlp 通道，
// 其余字段与原始载荷仍保持脱敏。
func TestHarnessCaptureOriginalWhenPolicyEnables(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	const secret = "sk-abcdefghijklmnopqrstuvwxyz123456"
	payload := `{
	  "schema":"axivow.deepseek-harness.bridge/v2",
	  "event_id":"secret-capture-1",
	  "event_name":"user/message",
	  "profile":"web",
	  "received_at_ms":1761912345000,
	  "event":{"id":"m1","content":[{"type":"text","text":"token ` + secret + `"}]},
	  "ctx":{"session_id":"sess-capture","agent_id":"a","run_id":"run-s","source_seq":1,
	         "harness_home":"/h","profile":"web","native_time":1761912345000}
	}`
	var out bytes.Buffer
	if err := deepseekharness.HandleHook(bytes.NewReader([]byte(payload)), &out,
		runtime.Policy{CaptureOriginal: true}, spool, "instance-it"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	records := readSpool(t, spool)
	if len(records) != 1 {
		t.Fatalf("records = %d", len(records))
	}
	if strings.Contains(string(records[0].Raw), secret) {
		t.Fatal("原始载荷必须已脱敏")
	}
	dlpMeta, err := json.Marshal(records[0].Fields["_axivow_dlp"])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(dlpMeta), secret) {
		t.Fatal("captureOriginal=true 时应采集命中原文样本")
	}
}

func TestHarnessLegacyV1StillReadable(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	ingest(t, spool, fixture(t, "v1_legacy"))
	records := readSpool(t, spool)
	if len(records) != 1 {
		t.Fatalf("records = %d", len(records))
	}
	if records[0].NativeSchemaVersion != "v1" {
		t.Fatalf("legacy source must be marked v1, got %q", records[0].NativeSchemaVersion)
	}
	if records[0].NativeSessionID != "sess-legacy" || records[0].SessionRunID != "" {
		t.Fatalf("legacy record = %+v", records[0])
	}
}
