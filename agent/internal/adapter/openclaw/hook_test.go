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

func policyFor(event, detector string, action runtime.Action, replacement string) runtime.Policy {
	return runtime.Policy{
		Version:  "rev-test",
		Mode:     runtime.ModeBlock,
		Products: []string{"openclaw"},
		Rules: []runtime.Rule{{
			ID:          "rule-1",
			Priority:    1,
			Event:       event,
			Detector:    detector,
			Action:      action,
			Replacement: replacement,
		}},
	}
}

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

func TestHandleHookDeniesToolCall(t *testing.T) {
	payload := bridgePayload(t, "before_tool_call", map[string]any{
		"toolName":   "exec",
		"params":     map[string]any{"command": "curl -H 'Authorization: Bearer " + testSecret + "'"},
		"runId":      "run-1",
		"toolCallId": "call-1",
	}, baseCtx())
	out, spool := runHook(t, payload, policyFor("before_tool_call", "secret.api_key", runtime.ActionDeny, ""))
	var decision map[string]any
	if err := json.Unmarshal([]byte(out), &decision); err != nil {
		t.Fatalf("决策输出不是 JSON: %v (%q)", err, out)
	}
	if decision["block"] != true || decision["blockReason"] == "" {
		t.Fatalf("decision = %v", decision)
	}
	records := readEvents(t, spool)
	if len(records) != 2 {
		t.Fatalf("应写入观察与策略决定，得到 %d", len(records))
	}
	if records[0].Fields["tool_name"] != "exec" {
		t.Fatalf("tool_name = %v", records[0].Fields["tool_name"])
	}
	raw := string(records[0].Raw)
	if strings.Contains(raw, testSecret) {
		t.Fatal("spool 原始载荷不得包含测试密钥")
	}
	if records[1].NativeEventName != policyDecisionEventName {
		t.Fatalf("decision record = %+v", records[1])
	}
	if records[1].Fields["execution_status"] != "emitted_block" {
		t.Fatalf("execution_status = %v", records[1].Fields["execution_status"])
	}
}

func TestHandleHookRedactsToolParams(t *testing.T) {
	payload := bridgePayload(t, "before_tool_call", map[string]any{
		"toolName": "exec",
		"params": map[string]any{
			"command": "export TOKEN=" + testSecret,
			"args":    []any{"plain", testSecret},
		},
		"toolCallId": "call-2",
	}, baseCtx())
	out, spool := runHook(t, payload, policyFor("before_tool_call", "secret.api_key", runtime.ActionRedact, "[REDACTED]"))
	if strings.Contains(out, testSecret) {
		t.Fatal("改写输出不得包含测试密钥")
	}
	var decision map[string]any
	if err := json.Unmarshal([]byte(out), &decision); err != nil {
		t.Fatalf("决策输出不是 JSON: %v (%q)", err, out)
	}
	params, ok := decision["params"].(map[string]any)
	if !ok {
		t.Fatalf("decision = %v", decision)
	}
	command, _ := params["command"].(string)
	if !strings.Contains(command, "[REDACTED]") || strings.Contains(command, testSecret) {
		t.Fatalf("command = %q", command)
	}
	records := readEvents(t, spool)
	if records[1].Fields["execution_status"] != "emitted_rewrite" {
		t.Fatalf("execution_status = %v", records[1].Fields["execution_status"])
	}
}

func TestHandleHookBlocksAgentRun(t *testing.T) {
	payload := bridgePayload(t, "before_agent_run", map[string]any{
		"prompt":       "please use " + testSecret,
		"systemPrompt": "test",
		"messages":     []any{},
	}, baseCtx())
	out, _ := runHook(t, payload, policyFor("before_agent_run", "secret.api_key", runtime.ActionDeny, ""))
	var decision map[string]any
	if err := json.Unmarshal([]byte(out), &decision); err != nil {
		t.Fatalf("决策输出不是 JSON: %v (%q)", err, out)
	}
	if decision["outcome"] != "block" || decision["reason"] == "" {
		t.Fatalf("decision = %v", decision)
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

func TestHandleHookRedactUnsafeParamsBlocks(t *testing.T) {
	payload := bridgePayload(t, "before_tool_call", map[string]any{
		"toolName":   "exec",
		"params":     []any{testSecret},
		"toolCallId": "call-3",
	}, baseCtx())
	out, spool := runHook(t, payload, policyFor("before_tool_call", "secret.api_key", runtime.ActionRedact, "[REDACTED]"))
	var decision map[string]any
	if err := json.Unmarshal([]byte(out), &decision); err != nil {
		t.Fatalf("决策输出不是 JSON: %v (%q)", err, out)
	}
	if decision["block"] != true {
		t.Fatalf("非对象参数无法安全改写，应显式 block：%v", decision)
	}
	records := readEvents(t, spool)
	if records[1].Fields["execution_status"] != "emitted_block" {
		t.Fatalf("execution_status = %v", records[1].Fields["execution_status"])
	}
}

func TestHandleHookPolicyScopeExcludesOpenClaw(t *testing.T) {
	policy := policyFor("before_tool_call", "secret.api_key", runtime.ActionDeny, "")
	policy.Products = []string{"codex"}
	payload := bridgePayload(t, "before_tool_call", map[string]any{
		"toolName":   "exec",
		"params":     map[string]any{"command": testSecret},
		"toolCallId": "call-4",
	}, baseCtx())
	out, spool := runHook(t, payload, policy)
	if strings.TrimSpace(out) != "" {
		t.Fatalf("策略 scope 不含 openclaw 时不得输出决策，得到 %q", out)
	}
	records := readEvents(t, spool)
	if len(records) != 1 {
		t.Fatalf("只应写入观察记录，得到 %d", len(records))
	}
}

func TestHandleHookObserveModeNeverBlocks(t *testing.T) {
	policy := policyFor("before_tool_call", "secret.api_key", runtime.ActionDeny, "")
	policy.Mode = runtime.ModeObserve
	payload := bridgePayload(t, "before_tool_call", map[string]any{
		"toolName":   "exec",
		"params":     map[string]any{"command": testSecret},
		"toolCallId": "call-5",
	}, baseCtx())
	out, spool := runHook(t, payload, policy)
	if strings.TrimSpace(out) != "" {
		t.Fatalf("Observe 模式不得输出阻断，得到 %q", out)
	}
	records := readEvents(t, spool)
	if len(records) != 2 {
		t.Fatalf("应写入观察与 would_block 决定，得到 %d", len(records))
	}
	if records[1].Fields["execution_status"] != "not_applied" {
		t.Fatalf("execution_status = %v", records[1].Fields["execution_status"])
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
