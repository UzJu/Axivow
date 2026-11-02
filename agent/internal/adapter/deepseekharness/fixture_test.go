package deepseekharness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// TestSessionFixturesParse 校验夹具覆盖设计要求的生命周期、消息、工具与 v1
// 兼容形态。夹具只含合成文本与无害路径。
func TestSessionFixturesParse(t *testing.T) {
	names := []string{
		"created", "agent_created", "resumed", "idle",
		"user_message", "assistant_message", "tool_call", "tool_result_error",
		"agent_disposed", "session_disposed", "v1_legacy",
	}
	for _, name := range names {
		path := filepath.Join("testdata", "sessions", name+".json")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("读取夹具 %s: %v", name, err)
		}
		event, err := parseBridgeEvent(data)
		if err != nil {
			t.Fatalf("夹具 %s 无法解析: %v", name, err)
		}
		if event.EventName == "" {
			t.Fatalf("夹具 %s 缺少事件名", name)
		}
		normalized := normalize(event)
		if normalized.NativeSessionID == "" {
			t.Fatalf("夹具 %s 缺少会话 ID", name)
		}
		if event.BridgeV2() {
			if normalized.SessionRunID == "" {
				t.Fatalf("v2 夹具 %s 必须携带 run_id", name)
			}
			if normalized.ID != event.EventID {
				t.Fatalf("v2 夹具 %s 的事件身份必须使用信封 ID", name)
			}
		} else if normalized.NativeSchemaVersion != "v1" {
			t.Fatalf("v1 夹具必须标 legacy，得到 %q", normalized.NativeSchemaVersion)
		}
	}
}

// TestFixtureToolResultCarriesNativeID 断言错误工具结果可通过原生 ID 配对。
func TestFixtureToolResultCarriesNativeID(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "sessions", "tool_result_error.json"))
	if err != nil {
		t.Fatal(err)
	}
	event, err := parseBridgeEvent(data)
	if err != nil {
		t.Fatal(err)
	}
	normalized := normalize(event)
	if normalized.NativeToolID != "call-fixture-1" {
		t.Fatalf("native tool id = %q", normalized.NativeToolID)
	}
	if normalized.Fields["tool_status"] != "error" {
		t.Fatalf("tool_status = %v", normalized.Fields["tool_status"])
	}
}

// TestUnknownNativeFieldsPreserved 断言未知原生字段不会被 normalize 丢弃，
// 而是随脱敏后的原始载荷保留以便回放。
func TestUnknownNativeFieldsPreserved(t *testing.T) {
	payload := `{
	  "schema":"` + bridgeSchemaV2 + `",
	  "event_id":"unknown-1",
	  "event_name":"tool/call",
	  "profile":"web",
	  "received_at_ms":1761912345000,
	  "event":{"callId":"call-u","name":"bash","arguments":"{}","future_field":{"nested":1}},
	  "ctx":{"session_id":"sess-u","agent_id":"agent-u","run_id":"run-u","source_seq":1,
	         "harness_home":"/h","profile":"web","native_time":1761912345000}
	}`
	event, err := parseBridgeEvent([]byte(payload))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	scrubbed, _, ok := runtime.ScrubJSONWith(runtime.DefaultDetectorSet(), event.Event)
	if !ok {
		t.Fatal("unknown payload must stay parseable")
	}
	if !strings.Contains(string(scrubbed), "future_field") {
		t.Fatalf("unknown native fields must be preserved, got %s", scrubbed)
	}
}

// TestBridgeV1Readable 保留旧信封读取能力，不把 v1 展示成 v2。
func TestBridgeV1Readable(t *testing.T) {
	payload := `{"schema":"` + bridgeSchemaV1 + `","event_name":"turn/start",` +
		`"event":{"turn":1},"ctx":{"session_id":"sess-v1"}}`
	event, err := parseBridgeEvent([]byte(payload))
	if err != nil {
		t.Fatalf("v1 must stay readable: %v", err)
	}
	if event.BridgeV2() {
		t.Fatal("v1 must not be reported as v2")
	}
	if normalize(event).NativeSchemaVersion != "v1" {
		t.Fatal("v1 must be marked legacy")
	}
}

// TestBridgeV2MetadataValidation 断言 v2 缺稳定身份或 run 上下文时被拒绝，
// 而不是被当成可观测事件。
func TestBridgeV2MetadataValidation(t *testing.T) {
	cases := map[string]string{
		"missing event_id": `{"schema":"` + bridgeSchemaV2 + `","event_name":"turn/start","event":{},"ctx":{"session_id":"s","run_id":"r","source_seq":1}}`,
		"missing run_id":   `{"schema":"` + bridgeSchemaV2 + `","event_id":"e","event_name":"turn/start","event":{},"ctx":{"session_id":"s","source_seq":1}}`,
		"bad source_seq":   `{"schema":"` + bridgeSchemaV2 + `","event_id":"e","event_name":"turn/start","event":{},"ctx":{"session_id":"s","run_id":"r","source_seq":0}}`,
	}
	for name, payload := range cases {
		if _, err := parseBridgeEvent([]byte(payload)); err == nil {
			t.Fatalf("%s: 应拒绝无效 v2 信封", name)
		}
	}
}
