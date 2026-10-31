package kilocode

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

const (
	fixtureSessionID = "ses_01J9KILO7Q4M2V8R5T3W6X9Y0Z"
	fixtureToolCall  = "call_01J9KILO8R5N3W9S6U4X7Y1Z2A"
	fixtureSchema    = "axivow.kilocode.plugin/v1"
	fixtureVersion   = "7.8.18"
)

// kiloTestDetectors 覆盖夹具中的合成 secret；内置规则继续作为基底保留。
func kiloTestDetectors() []runtime.DetectorSpec {
	return []runtime.DetectorSpec{
		{
			Category: "test.kilosecret",
			Name:     "Kilo 测试 secret",
			Pattern:  `AXIVOW-TEST-SECRET-[A-Z]+`,
		},
		{
			Category: "test.kilotoken",
			Name:     "Kilo 测试 token",
			Pattern:  `sk-test-FAKE[A-Za-z0-9-]+`,
		},
	}
}

func kiloObservePolicy() runtime.Policy {
	return runtime.Policy{
		Version:   "test",
		Mode:      runtime.ModeObserve,
		Products:  []string{productID},
		Detectors: kiloTestDetectors(),
	}
}

func kiloDenyPolicy(event string) runtime.Policy {
	return runtime.Policy{
		Version:   "test",
		Mode:      runtime.ModeBlock,
		Products:  []string{productID},
		Detectors: kiloTestDetectors(),
		Rules: []runtime.Rule{{
			ID: "deny-kilo-secret", Priority: 100, Event: event,
			Field: "tool_input", Detector: "test.kilosecret", Action: runtime.ActionDeny,
		}},
	}
}

func kiloRedactPolicy(event string, field string) runtime.Policy {
	return runtime.Policy{
		Version:   "test",
		Mode:      runtime.ModeBlock,
		Products:  []string{productID},
		Detectors: kiloTestDetectors(),
		Rules: []runtime.Rule{{
			ID: "redact-kilo-secret", Priority: 100, Event: event,
			Field: field, Detector: "test.kilosecret",
			Action: runtime.ActionRedact, Replacement: "[REDACTED]",
		}},
	}
}

// kiloRedactOutputPolicy 同时启用自定义 test.kilosecret 与内置
// credential.password，确保 tool.execute.after 的 output 中 AXIVOW-TEST-SECRET-ALPHA
// 与 DB_PASSWORD=hunter2-example 都会被替换。
func kiloRedactOutputPolicy(event, field string) runtime.Policy {
	return runtime.Policy{
		Version: "test", Mode: runtime.ModeBlock, Products: []string{productID},
		Detectors: kiloTestDetectors(),
		Rules: []runtime.Rule{
			{
				ID: "redact-kilo-secret", Priority: 100, Event: event,
				Field: field, Detector: "test.kilosecret",
				Action: runtime.ActionRedact, Replacement: "[REDACTED]",
			},
			{
				ID: "redact-kilo-password", Priority: 100, Event: event,
				Field: field, Detector: "credential.password",
				Action: runtime.ActionRedact, Replacement: "[REDACTED]",
			},
		},
	}
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "events", name))
	if err != nil {
		t.Fatalf("读取夹具 %s: %v", name, err)
	}
	return data
}

// writeInstallState 模拟 Task 7 安装器写入的 kilocode-install.json。
func writeInstallState(t *testing.T, stateDir string, fields map[string]any) {
	t.Helper()
	data, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ProductStatePath(stateDir), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func runKiloHook(t *testing.T, policy runtime.Policy, input []byte, spoolPath string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := New().HandleHook(bytes.NewReader(input), &out, policy, spoolPath, "kilocode-inst-test")
	return out.String(), err
}

func readSpoolRecords(t *testing.T, path string) []runtime.EventRecord {
	t.Helper()
	records, _, err := runtime.ReadEventRecords(path, 0)
	if err != nil {
		t.Fatalf("读取 spool: %v", err)
	}
	return records
}

func findEvent(records []runtime.EventRecord, name string) (runtime.EventRecord, bool) {
	for _, record := range records {
		if record.NativeEventName == name {
			return record, true
		}
	}
	return runtime.EventRecord{}, false
}

func mustFindEvent(t *testing.T, records []runtime.EventRecord, name string) runtime.EventRecord {
	t.Helper()
	record, ok := findEvent(records, name)
	if !ok {
		t.Fatalf("spool 中没有 %s 事件: %+v", name, records)
	}
	return record
}

func decodeDecision(t *testing.T, out string) map[string]any {
	t.Helper()
	if strings.TrimSpace(out) == "" {
		t.Fatal("期望决策 JSON，stdout 为空")
	}
	var decision map[string]any
	dec := json.NewDecoder(strings.NewReader(out))
	dec.UseNumber()
	if err := dec.Decode(&decision); err != nil {
		t.Fatalf("解析决策 JSON: %v（输出 %q）", err, out)
	}
	return decision
}

func mustMarshal(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return data
}

// TestKiloTestDetectorsAreValid 防止分类名回归导致 DetectorSet 编译失败并静默
// 回退内置规则（曾把 test.kilo_secret 写成非法分类）。
func TestKiloTestDetectorsAreValid(t *testing.T) {
	if _, err := runtime.CompileDetectorSet(kiloTestDetectors()); err != nil {
		t.Fatalf("测试 detector 分类必须是合法小写点分命名: %v", err)
	}
}

// TestParseKiloEnvelopePreservesUnknownFieldNamesNotValues 断言未知字段只留下
// “名称 → JSON 类型”，任何未知值都不进入解析结果或 normalize 字段。
func TestParseKiloEnvelopePreservesUnknownFieldNamesNotValues(t *testing.T) {
	event, err := ParseHookEvent(readFixture(t, "unknown_fields.json"))
	if err != nil {
		t.Fatalf("ParseHookEvent: %v", err)
	}
	want := map[string]string{
		"future_hook":      "object",
		"x_unknown_string": "string",
		"model_provider":   "object",
	}
	if len(event.UnknownFields) != len(want) {
		t.Fatalf("UnknownFields = %v，期望 %d 项", event.UnknownFields, len(want))
	}
	for name, kind := range want {
		if event.UnknownFields[name] != kind {
			t.Fatalf("UnknownFields[%q] = %q，期望 %q", name, event.UnknownFields[name], kind)
		}
	}
	for name, kind := range event.UnknownFields {
		if strings.Contains(kind, "sk-test") || strings.Contains(kind, "AKIA") {
			t.Fatalf("未知字段 %q 保留了原始值: %q", name, kind)
		}
	}
	if event.Tool != "bash" || len(event.Args) == 0 {
		t.Fatalf("已知字段解析异常: tool=%q args=%s", event.Tool, event.Args)
	}
	if len(event.TypeIssues) != 0 {
		t.Fatalf("该夹具不应有类型问题: %v", event.TypeIssues)
	}

	normalized := normalize(event, "inst")
	dlp := runtime.ScrubFieldsWithFor(kiloObservePolicy().DetectorSet(), productID, normalized.Fields)
	blob := string(mustMarshal(t, dlp.Fields))
	for _, leaked := range []string{
		"sk-test-FAKE-UNKNOWN-111111111111",
		"sk-test-FAKE-UNKNOWN-222222222222",
		"AKIAFAKEEXAMPLE0000",
	} {
		if strings.Contains(blob, leaked) {
			t.Fatalf("未知字段值泄漏到 normalize 字段: %s", leaked)
		}
	}
	// 已知字段中的夹具 token 由内置 pii.phone 命中数字段；自定义 detector 只匹配
	// AXIVOW-TEST-SECRET-* 独有 token，不再参与这些夹具。
	if strings.Contains(blob, "sk-test-FAKE-KNOWN-000000000000") {
		t.Fatalf("已知字段中的 secret 未被脱敏: %s", blob)
	}
	if !strings.Contains(blob, "[已脱敏:pii.phone]") {
		t.Fatalf("已知字段应留下内置 DLP 占位符: %s", blob)
	}
}

func TestParseKiloEnvelopeRejectsMalformedOversizeAndSchema(t *testing.T) {
	if _, err := ParseHookEvent(readFixture(t, "malformed.json")); err == nil {
		t.Fatal("非法 JSON 必须解析失败")
	}
	if _, err := ParseHookEvent(readFixture(t, "oversize.json")); err == nil {
		t.Fatal("超过 1 MiB 必须解析失败")
	}
	if _, err := ParseHookEvent([]byte(`{"schema":"axivow.kilocode.plugin/v2","event":"plugin.loaded"}`)); err == nil {
		t.Fatal("schema 不匹配必须解析失败")
	}
	if _, err := ParseHookEvent([]byte(`{"schema":"axivow.kilocode.plugin/v1"}`)); err == nil {
		t.Fatal("缺少 event 必须解析失败")
	}
	// 顶层必需字段仍是严格校验：session_id 类型不符会拒绝整条事件。
	if _, err := ParseHookEvent([]byte(`{"schema":"axivow.kilocode.plugin/v1","event":"tool.execute.before","session_id":123}`)); err == nil {
		t.Fatal("顶层必需字段类型不符必须解析失败")
	}
}

// TestParseToleratesSubstructureTypeMismatches 断言子结构单个字段类型不符只丢弃
// 该子字段并记录类型，不丢弃整条事件。
func TestParseToleratesSubstructureTypeMismatches(t *testing.T) {
	payload := map[string]any{
		"schema":         envelopeSchema,
		"event":          eventPermissionAsked,
		"session_id":     "ses_tolerant",
		"cwd":            "/workspace",
		"surface":        "cli",
		"plugin_version": fixtureVersion,
		"observed_at":    "2026-10-31T00:00:00Z",
		"permission": map[string]any{
			"id": "per_1", "type": "bash", "patterns": "git status", "reply": "reject",
		},
		"error": map[string]any{
			"name": "ProviderAuthError", "statusCode": "401", "retryable": "no",
			"response": map[string]any{"body": "must be dropped"},
		},
		"attachments": []any{map[string]any{"type": "image", "count": "1", "size": "2048"}},
		"parts":       []any{map[string]any{"type": "text", "text": "hi", "size": "9"}},
		"properties":  map[string]any{"type": "permission.asked", "status": map[string]any{"type": 42}},
	}
	event, err := ParseHookEvent(mustMarshal(t, payload))
	if err != nil {
		t.Fatalf("子字段类型不符不应拒绝整条事件: %v", err)
	}
	if event.Permission == nil || event.Permission.Type != "bash" || event.Permission.Reply != "reject" {
		t.Fatalf("permission 有效字段应保留: %+v", event.Permission)
	}
	if len(event.Permission.Patterns) != 0 {
		t.Fatalf("字符串 patterns 应被丢弃: %v", event.Permission.Patterns)
	}
	if event.Error == nil || event.Error.Name != "ProviderAuthError" {
		t.Fatalf("error.name 应保留: %+v", event.Error)
	}
	if event.Error.StatusCode != nil || event.Error.Retryable != nil {
		t.Fatalf("类型不符的 statusCode/retryable 应丢弃: %+v", event.Error)
	}
	if len(event.Attachments) != 1 || event.Attachments[0].Type != "image" ||
		event.Attachments[0].Count != 0 || event.Attachments[0].Size != 0 {
		t.Fatalf("attachments 类型不符的 count/size 应丢弃: %+v", event.Attachments)
	}
	if len(event.Parts) != 1 || event.Parts[0].Size != 0 {
		t.Fatalf("parts 类型不符的 size 应丢弃: %+v", event.Parts)
	}

	wantIssues := map[string]string{
		"permission.patterns":    "string",
		"error.statusCode":       "string",
		"error.retryable":        "string",
		"attachments[0].count":   "string",
		"attachments[0].size":    "string",
		"parts[0].size":          "string",
		"properties.status.type": "number",
	}
	for path, kind := range wantIssues {
		if event.TypeIssues[path] != kind {
			t.Fatalf("TypeIssues[%q] = %q，期望 %q（全部：%v）", path, event.TypeIssues[path], kind, event.TypeIssues)
		}
	}

	normalized := normalize(event, "inst")
	if normalized.Fields["permission_type"] != "bash" {
		t.Fatalf("事件仍应产生 normalize 结果: %v", normalized.Fields)
	}
	issues, ok := normalized.Fields[typeIssuesField].(map[string]any)
	if !ok || issues["permission.patterns"] != "string" {
		t.Fatalf("spool 字段应记录类型问题: %v", normalized.Fields[typeIssuesField])
	}
}

// TestParseToleratesPropertiesArgumentsShapes 断言 properties.arguments 为数组或
// 对象时仍被接受，并进入 normalize 的 arguments 字段交由 DLP 处理。
func TestParseToleratesPropertiesArgumentsShapes(t *testing.T) {
	cases := map[string]any{
		"array":  []any{"staging", map[string]any{"token": "AXIVOW-TEST-SECRET-ALPHA"}},
		"object": map[string]any{"env": "staging", "token": "AXIVOW-TEST-SECRET-ALPHA"},
		"string": "staging --token AXIVOW-TEST-SECRET-ALPHA",
	}
	for name, arguments := range cases {
		t.Run(name, func(t *testing.T) {
			payload := map[string]any{
				"schema":         envelopeSchema,
				"event":          eventCommandExecuted,
				"session_id":     "ses_args",
				"surface":        "cli",
				"plugin_version": fixtureVersion,
				"observed_at":    "2026-10-31T00:00:00Z",
				"properties": map[string]any{
					"type": "command.executed", "name": "deploy", "arguments": arguments,
				},
			}
			event, err := ParseHookEvent(mustMarshal(t, payload))
			if err != nil {
				t.Fatalf("arguments 形状 %s 不应被拒绝: %v", name, err)
			}
			normalized := normalize(event, "inst")
			if normalized.Fields["command"] != "deploy" {
				t.Fatalf("command = %v", normalized.Fields["command"])
			}
			if normalized.Fields["arguments"] == nil {
				t.Fatal("arguments 未进入 normalize")
			}
			dlp := runtime.ScrubFieldsWithFor(kiloObservePolicy().DetectorSet(), productID, normalized.Fields)
			blob := string(mustMarshal(t, dlp.Fields))
			if strings.Contains(blob, "AXIVOW-TEST-SECRET-ALPHA") {
				t.Fatalf("arguments 未脱敏: %s", blob)
			}
		})
	}
}

// TestParseExtractsMessageIDAndDropsMessage 断言 message 只提取 id，原始对象被丢弃。
func TestParseExtractsMessageIDAndDropsMessage(t *testing.T) {
	payload := map[string]any{
		"schema":         envelopeSchema,
		"event":          eventChatMessage,
		"session_id":     "ses_message",
		"cwd":            "/workspace",
		"surface":        "cli",
		"plugin_version": fixtureVersion,
		"observed_at":    "2026-10-31T00:00:00Z",
		"message":        map[string]any{"id": "msg_from_message", "role": "user", "body": "must not be kept"},
	}
	event, err := ParseHookEvent(mustMarshal(t, payload))
	if err != nil {
		t.Fatalf("ParseHookEvent: %v", err)
	}
	if event.MessageID != "msg_from_message" {
		t.Fatalf("MessageID = %q", event.MessageID)
	}
	if event.MessageRaw != nil {
		t.Fatal("原始 message 对象应在解析后清空")
	}
	normalized := normalize(event, "inst")
	if normalized.Fields["message_id"] != "msg_from_message" {
		t.Fatalf("message_id = %v", normalized.Fields["message_id"])
	}
}
