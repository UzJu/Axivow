package openclaw

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

const testSecret = "sk-abcdefghijklmnopqrstuvwxyz123456"

func bridgePayload(t *testing.T, eventName string, event, ctx map[string]any) []byte {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"schema":          "axivow.openclaw.bridge/v1",
		"event_name":      eventName,
		"gateway_version": "2026.10.9",
		"plugin_version":  "0.1.0",
		"received_at_ms":  1761912345000,
		"event":           event,
		"ctx":             ctx,
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func baseCtx() map[string]any {
	return map[string]any{
		"agentId":    "main",
		"sessionId":  "session-1",
		"sessionKey": "agent:main:test",
		"runId":      "run-1",
	}
}

func runHook(t *testing.T, payload []byte, policy runtime.Policy) (string, string) {
	t.Helper()
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	var out bytes.Buffer
	if err := HandleHook(bytes.NewReader(payload), &out, policy, spool, "instance-1"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	return out.String(), spool
}

func readEvents(t *testing.T, path string) []runtime.EventRecord {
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

func TestHandleHookObservesSessionStart(t *testing.T) {
	payload, err := os.ReadFile("testdata/hooks/session_start.json")
	if err != nil {
		t.Fatal(err)
	}
	out, spool := runHook(t, payload, runtime.Policy{})
	if strings.TrimSpace(out) != "" {
		t.Fatalf("观察事件不应输出决策，得到 %q", out)
	}
	records := readEvents(t, spool)
	if len(records) != 1 {
		t.Fatalf("records = %d", len(records))
	}
	rec := records[0]
	if rec.AgentProduct != "openclaw" || rec.NativeEventName != "session_start" {
		t.Fatalf("record = %+v", rec)
	}
	if rec.NativeSessionID == "" || rec.SessionSource != "native" {
		t.Fatalf("session = %q/%q", rec.NativeSessionID, rec.SessionSource)
	}
	if rec.Fields["session_key"] != "agent:main:fixture" {
		t.Fatalf("fields = %v", rec.Fields)
	}
	if rec.ProductVersion != "2026.10.9" || rec.AdapterVersion == "" {
		t.Fatalf("versions = %q/%q", rec.ProductVersion, rec.AdapterVersion)
	}
}

func TestHandleHookMalformedPayloadRecordsGap(t *testing.T) {
	out, spool := runHook(t, []byte(`{"schema":"axivow.openclaw.bridge/v1","event_name":`), runtime.Policy{})
	if strings.TrimSpace(out) != "" {
		t.Fatalf("畸形输入不应输出决策，得到 %q", out)
	}
	records := readEvents(t, spool)
	if len(records) != 1 || records[0].NativeEventName != coverageGapEventName {
		t.Fatalf("expected coverage gap, got %+v", records)
	}
}

func TestHandleHookUnknownEventRecordsGap(t *testing.T) {
	payload := bridgePayload(t, "message_sending", map[string]any{}, baseCtx())
	out, spool := runHook(t, payload, runtime.Policy{})
	if strings.TrimSpace(out) != "" {
		t.Fatalf("未知事件不应输出决策")
	}
	records := readEvents(t, spool)
	if len(records) != 1 || records[0].NativeEventName != coverageGapEventName {
		t.Fatalf("expected coverage gap, got %+v", records)
	}
}

func TestNormalizeAllFixtures(t *testing.T) {
	files, err := filepath.Glob("testdata/hooks/*.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 14 {
		t.Fatalf("夹具数量 = %d", len(files))
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		event, err := parseBridgeEvent(data)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		normalized := normalize(event)
		if normalized.NativeEventName != event.EventName {
			t.Errorf("%s: native event = %q", path, normalized.NativeEventName)
		}
		if normalized.NativeSessionID == "" {
			t.Errorf("%s: 缺少 session identity", path)
		}
	}
}
