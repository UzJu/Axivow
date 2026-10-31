package kilocode

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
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
	return []runtime.DetectorSpec{{
		Category: "test.kilosecret",
		Name:     "Kilo 测试 secret",
		Pattern:  `AXIVOW-TEST-SECRET-[A-Z]+`,
	}}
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
}

func TestNormalizeToolBefore(t *testing.T) {
	event, err := ParseHookEvent(readFixture(t, "tool_before.json"))
	if err != nil {
		t.Fatalf("ParseHookEvent: %v", err)
	}
	normalized := normalize(event, "inst")
	if normalized.Product != productID || normalized.NativeEventName != eventToolBefore {
		t.Fatalf("产品/事件 = %q/%q", normalized.Product, normalized.NativeEventName)
	}
	if normalized.NativeSessionID != fixtureSessionID || normalized.NativeToolID != fixtureToolCall {
		t.Fatalf("原生 ID = %q/%q", normalized.NativeSessionID, normalized.NativeToolID)
	}
	if normalized.NativeSchemaVersion != fixtureSchema {
		t.Fatalf("NativeSchemaVersion = %q", normalized.NativeSchemaVersion)
	}
	if normalized.Surface != "cli" || normalized.ProductVersion != fixtureVersion {
		t.Fatalf("surface/version = %q/%q", normalized.Surface, normalized.ProductVersion)
	}
	if normalized.Fields["tool_name"] != "bash" || normalized.Fields["tool_use_id"] != fixtureToolCall {
		t.Fatalf("tool 字段 = %v", normalized.Fields)
	}
	if normalized.Fields["cwd"] != "/workspace/acme-api" {
		t.Fatalf("cwd = %v", normalized.Fields["cwd"])
	}
	toolInput, ok := normalized.Fields["tool_input"].(map[string]any)
	if !ok || toolInput["command"] == nil {
		t.Fatalf("tool_input 未映射: %v", normalized.Fields["tool_input"])
	}
	if _, exists := normalized.Fields["session_id"]; exists {
		t.Fatal("session_id 必须映射为原生 ID，不作为普通字段重复上报")
	}
}

func TestNormalizeToolAfterCapsOutput(t *testing.T) {
	payload := map[string]any{
		"schema":         envelopeSchema,
		"event":          eventToolAfter,
		"session_id":     "ses_trunc",
		"call_id":        "call_trunc",
		"tool":           "bash",
		"args":           map[string]any{"command": "cat big.log"},
		"output":         map[string]any{"title": "cat big.log", "output": strings.Repeat("x", maxFieldBytes+1024), "metadata": map[string]any{"exit": 0}},
		"cwd":            "/workspace",
		"surface":        "cli",
		"plugin_version": fixtureVersion,
		"observed_at":    "2026-10-31T00:00:00Z",
	}
	event, err := ParseHookEvent(mustMarshal(t, payload))
	if err != nil {
		t.Fatalf("ParseHookEvent: %v", err)
	}
	normalized := normalize(event, "inst")
	prefix, ok := normalized.Fields[toolResponseField].(string)
	if !ok {
		t.Fatalf("超长 tool_response 应截断为字符串前缀: %T", normalized.Fields[toolResponseField])
	}
	if len(prefix) > maxFieldBytes {
		t.Fatalf("截断后 %d 字节，超过上限 %d", len(prefix), maxFieldBytes)
	}
	if normalized.Fields[truncatedField] != true {
		t.Fatalf("缺少 %s 标记", truncatedField)
	}

	// HandleHook 层：截断必须进入 spool 覆盖声明，且不泄漏原输出。
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	if _, err := runKiloHook(t, kiloObservePolicy(), mustMarshal(t, payload), spool); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	observed := mustFindEvent(t, readSpoolRecords(t, spool), eventToolAfter)
	if observed.Fields[truncatedField] != true {
		t.Fatalf("spool 缺少截断标记: %v", observed.Fields[truncatedField])
	}
	found := false
	for _, coverage := range observed.Coverage {
		if coverage.Path == toolResponseField && coverage.State == coverageTruncated {
			found = true
		}
	}
	if !found {
		t.Fatalf("spool 缺少 truncated 覆盖声明: %+v", observed.Coverage)
	}
}

func TestNormalizeChatMessageDropsAttachmentContent(t *testing.T) {
	event, err := ParseHookEvent(readFixture(t, "chat_message.json"))
	if err != nil {
		t.Fatalf("ParseHookEvent: %v", err)
	}
	normalized := normalize(event, "inst")
	prompt, ok := normalized.Fields["prompt"].(string)
	if !ok || !strings.Contains(prompt, "Please debug this request") {
		t.Fatalf("prompt 未从 text parts 拼接: %v", normalized.Fields["prompt"])
	}
	if normalized.Fields["agent"] != "code" || normalized.Fields["model"] != "anthropic/claude-sonnet-4-5" {
		t.Fatalf("agent/model = %v/%v", normalized.Fields["agent"], normalized.Fields["model"])
	}
	if normalized.Fields["message_id"] == "" {
		t.Fatal("message_id 缺失")
	}
	attachments, ok := normalized.Fields["attachments"].([]any)
	if !ok || len(attachments) != 1 {
		t.Fatalf("attachments = %v", normalized.Fields["attachments"])
	}
	summary, ok := attachments[0].(map[string]any)
	if !ok || summary["type"] != "image" || summary["count"] != 1 || summary["size"] != int64(204800) {
		t.Fatalf("附件摘要 = %v", attachments[0])
	}
	if len(summary) != 3 {
		t.Fatalf("附件摘要只能含 type/count/size: %v", summary)
	}

	blob := string(mustMarshal(t, normalized.Fields))
	for _, leaked := range []string{
		"data:image/png;base64",
		"QUJDREVGR0hJSktMTU5PUA==",
		"screenshot.png",
		`"url"`,
		`"filename"`,
	} {
		if strings.Contains(blob, leaked) {
			t.Fatalf("附件内容/路径泄漏: %s", leaked)
		}
	}

	dlp := runtime.ScrubFieldsWithFor(kiloObservePolicy().DetectorSet(), productID, normalized.Fields)
	scrubbed, _ := dlp.Fields["prompt"].(string)
	if strings.Contains(scrubbed, "sk-test-FAKE-CHAT-000000000000") {
		t.Fatalf("prompt secret 未脱敏: %s", scrubbed)
	}
	if !strings.Contains(scrubbed, "[已脱敏:pii.phone]") {
		t.Fatalf("prompt 缺少内置 DLP 占位符: %s", scrubbed)
	}
}

func TestNormalizePermissionAskedDropsMetadata(t *testing.T) {
	event, err := ParseHookEvent(readFixture(t, "event_permission_asked.json"))
	if err != nil {
		t.Fatalf("ParseHookEvent: %v", err)
	}
	normalized := normalize(event, "inst")
	if normalized.Fields["bus_event"] != "permission.asked" {
		t.Fatalf("bus_event = %v", normalized.Fields["bus_event"])
	}
	if normalized.Fields["permission_type"] != "bash" {
		t.Fatalf("permission_type = %v", normalized.Fields["permission_type"])
	}
	if _, exists := normalized.Fields["tool_name"]; exists {
		t.Fatal("permission.asked 不得把 permission.type 派生为 tool_name")
	}
	patterns, ok := normalized.Fields["permission_patterns"].([]any)
	if !ok || len(patterns) != 2 || patterns[0] != "git status" {
		t.Fatalf("permission_patterns = %v", normalized.Fields["permission_patterns"])
	}
	blob := string(mustMarshal(t, normalized.Fields))
	for _, leaked := range []string{"sk-test-FAKE-MCP", "mcpInput", "commands"} {
		if strings.Contains(blob, leaked) {
			t.Fatalf("permission metadata 泄漏: %s", leaked)
		}
	}
}

func TestNormalizePermissionPatternsDedupeAndTruncate(t *testing.T) {
	patterns := []string{"a", "a", "b"}
	for index := 0; index < maxPermissionPatterns+4; index++ {
		patterns = append(patterns, "p"+strings.Repeat("x", index))
	}
	normalized := normalizePatterns(patterns)
	if len(normalized) != maxPermissionPatterns {
		t.Fatalf("pattern 数量 = %d，期望 %d", len(normalized), maxPermissionPatterns)
	}
	if normalized[0] != "a" || normalized[1] != "b" {
		t.Fatalf("去重失败: %v", normalized)
	}
	long := normalizePatterns([]string{strings.Repeat("y", maxPermissionPatternBytes+64)})
	if len(long) != 1 || len(long[0].(string)) > maxPermissionPatternBytes {
		t.Fatalf("单项 pattern 未截断: %d", len(long[0].(string)))
	}
}

func TestNormalizeSessionErrorDropsResponseBody(t *testing.T) {
	event, err := ParseHookEvent(readFixture(t, "event_session_error.json"))
	if err != nil {
		t.Fatalf("ParseHookEvent: %v", err)
	}
	normalized := normalize(event, "inst")
	if normalized.Fields["bus_event"] != "session.error" {
		t.Fatalf("bus_event = %v", normalized.Fields["bus_event"])
	}
	errorFields, ok := normalized.Fields["error"].(map[string]any)
	if !ok {
		t.Fatalf("error = %v", normalized.Fields["error"])
	}
	if errorFields["name"] != "ProviderAuthError" || errorFields["retryable"] != false {
		t.Fatalf("error 字段 = %v", errorFields)
	}
	if value, ok := errorFields["statusCode"].(int); !ok || value != 401 {
		t.Fatalf("statusCode = %v", errorFields["statusCode"])
	}
	if len(errorFields) != 3 {
		t.Fatalf("error 只能含 name/statusCode/retryable: %v", errorFields)
	}
	blob := string(mustMarshal(t, normalized.Fields))
	for _, leaked := range []string{"sk-test-FAKE-ERROR", "response", "authorization", "invalid api key"} {
		if strings.Contains(blob, leaked) {
			t.Fatalf("error response 泄漏: %s", leaked)
		}
	}
}

func TestNormalizeBusEvents(t *testing.T) {
	cases := []struct {
		fixture   string
		event     string
		busEvent  string
		filePath  string
		command   string
		arguments string
	}{
		{fixture: "event_session_created.json", event: eventSessionCreated, busEvent: "session.created"},
		{fixture: "event_session_status.json", event: eventSessionStatus, busEvent: "session.status"},
		{fixture: "event_session_compacted.json", event: eventSessionCompacted, busEvent: "session.compacted"},
		{fixture: "event_file_edited.json", event: eventFileEdited, busEvent: "file.edited", filePath: "/workspace/acme-api/src/auth.ts"},
		{fixture: "event_file_watcher.json", event: eventFileWatcherUpdated, busEvent: "file.watcher.updated", filePath: "/workspace/acme-api/src/auth.ts"},
		{fixture: "event_command_executed.json", event: eventCommandExecuted, busEvent: "command.executed", command: "deploy", arguments: "staging --token sk-test-FAKE-CMD-000000000000"},
	}
	for _, tc := range cases {
		t.Run(tc.event, func(t *testing.T) {
			event, err := ParseHookEvent(readFixture(t, tc.fixture))
			if err != nil {
				t.Fatalf("ParseHookEvent: %v", err)
			}
			normalized := normalize(event, "inst")
			if normalized.Fields["bus_event"] != tc.busEvent {
				t.Fatalf("bus_event = %v，期望 %s", normalized.Fields["bus_event"], tc.busEvent)
			}
			if tc.filePath != "" && normalized.Fields["file_path"] != tc.filePath {
				t.Fatalf("file_path = %v", normalized.Fields["file_path"])
			}
			if tc.command != "" && normalized.Fields["command"] != tc.command {
				t.Fatalf("command = %v", normalized.Fields["command"])
			}
			if tc.arguments != "" && normalized.Fields["arguments"] != tc.arguments {
				t.Fatalf("arguments = %v", normalized.Fields["arguments"])
			}
			for _, forbidden := range []string{"sessionID", "messageID", "status", "info", "properties"} {
				if _, exists := normalized.Fields[forbidden]; exists {
					t.Fatalf("白名单外字段 %s 进入 normalize: %v", forbidden, normalized.Fields)
				}
			}
			dlp := runtime.ScrubFieldsWithFor(kiloObservePolicy().DetectorSet(), productID, normalized.Fields)
			blob := string(mustMarshal(t, dlp.Fields))
			if strings.Contains(blob, "sk-test-FAKE-CMD-000000000000") {
				t.Fatalf("arguments 未脱敏: %s", blob)
			}
		})
	}
}

func TestInvalidJSONAndOversizeFailClosedForParsingButOpenForExecution(t *testing.T) {
	cases := []struct {
		name    string
		fixture string
		reason  string
	}{
		{name: "malformed", fixture: "malformed.json", reason: gapReasonUnparseable},
		{name: "oversize", fixture: "oversize.json", reason: gapReasonOversize},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spool := filepath.Join(t.TempDir(), "events.jsonl")
			out, err := runKiloHook(t, kiloObservePolicy(), readFixture(t, tc.fixture), spool)
			if err != nil {
				t.Fatalf("解析失败必须 fail-open 返回 nil，得到 %v", err)
			}
			if out != "" {
				t.Fatalf("解析失败不得写决策，stdout = %q", out)
			}
			records := readSpoolRecords(t, spool)
			if len(records) != 1 {
				t.Fatalf("应只写一条覆盖缺口，实际 %d 条: %+v", len(records), records)
			}
			gap := records[0]
			if gap.NativeEventName != coverageGapEventName {
				t.Fatalf("事件名 = %q", gap.NativeEventName)
			}
			if gap.Fields["reason"] != tc.reason {
				t.Fatalf("gap reason = %v，期望 %s", gap.Fields["reason"], tc.reason)
			}
			if gap.Raw != nil {
				t.Fatal("覆盖缺口不得保存原始载荷")
			}
			if detail, _ := gap.Fields["detail"].(string); detail == "" {
				t.Fatal("gap detail 应说明原因")
			}
		})
	}
}

func TestHandleHookRecordsScrubbedEventAndDecision(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	out, err := runKiloHook(t, kiloRedactPolicy(eventToolBefore, "tool_input"), readFixture(t, "tool_before.json"), spool)
	if err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	decision := decodeDecision(t, out)
	if decision["decision"] != "redact" {
		t.Fatalf("决策 = %v", decision)
	}
	if decision["rule_id"] != "redact-kilo-secret" {
		t.Fatalf("rule_id = %v", decision["rule_id"])
	}
	args, ok := decision["args"].(map[string]any)
	if !ok {
		t.Fatalf("redact 决策必须返回完整 args: %v", decision["args"])
	}
	command, _ := args["command"].(string)
	if !strings.Contains(command, "[REDACTED]") {
		t.Fatalf("args 未应用替换: %v", args)
	}
	if strings.Contains(out, "AXIVOW-TEST-SECRET-ALPHA") {
		t.Fatalf("stdout 泄漏 secret: %s", out)
	}

	records := readSpoolRecords(t, spool)
	if len(records) != 2 {
		t.Fatalf("应写两条记录（事件 + 决策），实际 %d: %+v", len(records), records)
	}
	observed := mustFindEvent(t, records, eventToolBefore)
	if observed.Raw != nil {
		t.Fatal("Kilo 事件记录不得保留原始载荷")
	}
	if observed.AgentProduct != productID || observed.ProductVersion != fixtureVersion {
		t.Fatalf("产品/版本 = %q/%q", observed.AgentProduct, observed.ProductVersion)
	}
	if observed.NativeSessionID != fixtureSessionID || observed.NativeToolID != fixtureToolCall {
		t.Fatalf("原生 ID = %q/%q", observed.NativeSessionID, observed.NativeToolID)
	}
	if observed.NativeSchemaVersion != fixtureSchema || observed.SessionSource != "native" {
		t.Fatalf("schema/session source = %q/%q", observed.NativeSchemaVersion, observed.SessionSource)
	}
	if observed.Fields[dlpMetadataField] == nil {
		t.Fatal("观测事件缺少 _axivow_dlp")
	}
	blob := string(mustMarshal(t, observed.Fields))
	if strings.Contains(blob, "AXIVOW-TEST-SECRET-ALPHA") {
		t.Fatalf("spool 观测事件泄漏 secret: %s", blob)
	}
	policyDecision := mustFindEvent(t, records, policyDecisionEventName)
	if policyDecision.Fields["action"] != "redacted" || policyDecision.Fields["execution_status"] != "emitted_redact" {
		t.Fatalf("决策标签 = %v", policyDecision.Fields)
	}
	if policyDecision.Fields["target_event_id"] != observed.EventID {
		t.Fatalf("决策未关联观测事件: %v", policyDecision.Fields["target_event_id"])
	}
}

func TestHandleHookDenyWritesDecisionAndDoesNotClaimEnforced(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	out, err := runKiloHook(t, kiloDenyPolicy(eventToolBefore), readFixture(t, "tool_before.json"), spool)
	if err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	decision := decodeDecision(t, out)
	if decision["decision"] != "deny" {
		t.Fatalf("决策 = %v", decision)
	}
	reason, _ := decision["reason"].(string)
	if !strings.Contains(reason, "deny-kilo-secret") {
		t.Fatalf("reason 应含规则 ID: %q", reason)
	}
	if strings.Contains(reason, "AXIVOW-TEST-SECRET-ALPHA") {
		t.Fatalf("reason 不得包含命中 secret: %q", reason)
	}
	records := readSpoolRecords(t, spool)
	policyDecision := mustFindEvent(t, records, policyDecisionEventName)
	if policyDecision.Fields["execution_status"] != "emitted_deny" {
		t.Fatalf("execution_status = %v", policyDecision.Fields["execution_status"])
	}
	data, readErr := os.ReadFile(spool)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if strings.Contains(string(data), "enforced") {
		t.Fatalf("Kilo 不得声称 enforced: %s", data)
	}
}

func TestHandleHookRedactAfterReturnsFullScrubbedOutput(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	// 策略同时包含自定义 test.kilosecret 与内置 credential.password：夹具中的
	// OPENAI_API_KEY 与 DB_PASSWORD 都必须被替换。
	out, err := runKiloHook(t, kiloRedactOutputPolicy(eventToolAfter, "tool_response"), readFixture(t, "tool_after.json"), spool)
	if err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	decision := decodeDecision(t, out)
	if decision["decision"] != "redact" {
		t.Fatalf("决策 = %v", decision)
	}
	output, ok := decision["output"].(map[string]any)
	if !ok {
		t.Fatalf("redact 决策必须返回完整 output: %v", decision["output"])
	}
	text, _ := output["output"].(string)
	if !strings.Contains(text, "[REDACTED]") {
		t.Fatalf("output 未应用替换: %v", output)
	}
	for _, leaked := range []string{"AXIVOW-TEST-SECRET-ALPHA", "hunter2-example"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("stdout 泄漏 %s", leaked)
		}
	}
	policyDecision := mustFindEvent(t, readSpoolRecords(t, spool), policyDecisionEventName)
	if policyDecision.Fields["execution_status"] != "emitted_redact" {
		t.Fatalf("execution_status = %v", policyDecision.Fields["execution_status"])
	}
}

func TestHandleHookRedactAfterSkipsMCPShape(t *testing.T) {
	payload := map[string]any{
		"schema":         envelopeSchema,
		"event":          eventToolAfter,
		"session_id":     "ses_mcp",
		"call_id":        "call_mcp",
		"tool":           "mcp__acme__lookup",
		"args":           map[string]any{"command": "lookup --token AXIVOW-TEST-SECRET-ALPHA"},
		"output":         map[string]any{"content": []any{map[string]any{"type": "text", "text": "raw mcp body"}}},
		"cwd":            "/workspace",
		"surface":        "cli",
		"plugin_version": fixtureVersion,
		"observed_at":    "2026-10-31T00:00:00Z",
	}
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	// 规则不限定 Field：secret 命中 tool_input，但 after 的 MCP 形状不可改写。
	policy := kiloRedactPolicy(eventToolAfter, "")
	out, err := runKiloHook(t, policy, mustMarshal(t, payload), spool)
	if err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	decision := decodeDecision(t, out)
	if decision["decision"] != "allow" {
		t.Fatalf("MCP 形状必须跳过改写并放行: %v", decision)
	}
	records := readSpoolRecords(t, spool)
	policyDecision := mustFindEvent(t, records, policyDecisionEventName)
	if policyDecision.Fields["action"] != "would_redact" || policyDecision.Fields["execution_status"] != "not_applied" {
		t.Fatalf("未执行的改写不得标记已生效: %v", policyDecision.Fields)
	}
	gap := mustFindEvent(t, records, coverageGapEventName)
	if gap.Fields["reason"] != gapReasonAfterShapeSkipped {
		t.Fatalf("gap reason = %v", gap.Fields["reason"])
	}
	observed := mustFindEvent(t, records, eventToolAfter)
	blob := string(mustMarshal(t, observed.Fields))
	if strings.Contains(blob, "raw mcp body") || strings.Contains(blob, "AXIVOW-TEST-SECRET-ALPHA") {
		t.Fatalf("MCP 原始正文或 secret 泄漏: %s", blob)
	}
}

func TestHandleHookObserveEventWritesNoDecision(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	out, err := runKiloHook(t, kiloObservePolicy(), readFixture(t, "chat_message.json"), spool)
	if err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if out != "" {
		t.Fatalf("观察型事件不得写决策: %q", out)
	}
	records := readSpoolRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("观察型事件只写一条记录，实际 %d: %+v", len(records), records)
	}
	if records[0].NativeEventName != eventChatMessage {
		t.Fatalf("事件名 = %q", records[0].NativeEventName)
	}
	data, readErr := os.ReadFile(spool)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if strings.Contains(string(data), "data:image/png") || strings.Contains(string(data), "QUJDREVGR0hJSktMTU5PUA==") {
		t.Fatalf("spool 泄漏附件 data URL: %s", data)
	}
	if strings.Contains(string(data), "sk-test-FAKE-CHAT-000000000000") {
		t.Fatalf("spool 泄漏 prompt secret: %s", data)
	}
}

func TestHandleHookDropsNonAllowlistedBusEvent(t *testing.T) {
	stateDir := t.TempDir()
	spool := filepath.Join(stateDir, "events.jsonl")
	payload := map[string]any{
		"schema":         envelopeSchema,
		"event":          "event.session.idle",
		"session_id":     "ses_idle",
		"cwd":            "/workspace",
		"surface":        "cli",
		"plugin_version": fixtureVersion,
		"observed_at":    "2026-10-31T00:00:00Z",
		"diagnostics":    map[string]any{"observe_dropped": 0, "fallback_failures": 0},
	}
	out, err := runKiloHook(t, kiloObservePolicy(), mustMarshal(t, payload), spool)
	if err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if out != "" {
		t.Fatalf("未注册事件不得写决策: %q", out)
	}
	if data, readErr := os.ReadFile(spool); readErr == nil && len(data) > 0 {
		t.Fatalf("未注册事件不得写 spool: %s", data)
	}
	heartbeat, err := readRuntimeHeartbeat(RuntimeStatePath(stateDir))
	if err != nil {
		t.Fatalf("读取心跳: %v", err)
	}
	if heartbeat.DroppedEvents < 1 {
		t.Fatalf("dropped_events = %d，期望至少 1", heartbeat.DroppedEvents)
	}
}

func TestHandleHookUpdatesHeartbeat(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	pluginPath := PluginPath(home, "")
	if err := os.MkdirAll(filepath.Dir(pluginPath), 0o700); err != nil {
		t.Fatal(err)
	}
	pluginBody := []byte("// managed-by: axivow\n// probe\n")
	if err := os.WriteFile(pluginPath, pluginBody, 0o600); err != nil {
		t.Fatal(err)
	}

	stateDir := t.TempDir()
	spool := filepath.Join(stateDir, "events.jsonl")
	if _, err := runKiloHook(t, kiloObservePolicy(), readFixture(t, "plugin_loaded.json"), spool); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	path := RuntimeStatePath(stateDir)
	heartbeat, err := readRuntimeHeartbeat(path)
	if err != nil {
		t.Fatalf("读取心跳: %v", err)
	}
	if heartbeat.Product != productID {
		t.Fatalf("心跳 product = %q", heartbeat.Product)
	}
	if heartbeat.LastEventAt.IsZero() || time.Since(heartbeat.LastEventAt) > time.Minute {
		t.Fatalf("last_event_at = %v", heartbeat.LastEventAt)
	}
	if heartbeat.PluginVersion != fixtureVersion || heartbeat.Surface != "cli" {
		t.Fatalf("version/surface = %q/%q", heartbeat.PluginVersion, heartbeat.Surface)
	}
	if goruntime.GOOS != "windows" {
		sum := sha256.Sum256(pluginBody)
		if heartbeat.PluginHash != hex.EncodeToString(sum[:]) {
			t.Fatalf("plugin_hash = %q，期望 %q", heartbeat.PluginHash, hex.EncodeToString(sum[:]))
		}
		info, statErr := os.Stat(path)
		if statErr != nil {
			t.Fatal(statErr)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("心跳文件权限 = %o，期望 600", info.Mode().Perm())
		}
	}
}

// TestKiloTestDetectorsAreValid 防止分类名回归导致 DetectorSet 编译失败并静默
// 回退内置规则（曾把 test.kilo_secret 写成非法分类）。
func TestKiloTestDetectorsAreValid(t *testing.T) {
	if _, err := runtime.CompileDetectorSet(kiloTestDetectors()); err != nil {
		t.Fatalf("测试 detector 分类必须是合法小写点分命名: %v", err)
	}
}

func TestPluginHashPrefersInstallState(t *testing.T) {
	stateDir := t.TempDir()
	spool := filepath.Join(stateDir, "events.jsonl")

	writeInstallState(t, stateDir, map[string]any{
		"pluginPath": "/nonexistent/axivow.js",
		"pluginHash": "install-hash",
	})
	if got := pluginHashFor(spool); got != "install-hash" {
		t.Fatalf("pluginHashFor = %q，期望安装状态中的 pluginHash", got)
	}

	pluginFile := filepath.Join(t.TempDir(), "axivow.js")
	body := []byte("// managed-by: axivow\nexport default {};\n")
	if err := os.WriteFile(pluginFile, body, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	writeInstallState(t, stateDir, map[string]any{"pluginPath": pluginFile})
	if got, want := pluginHashFor(spool), hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("pluginHashFor = %q，期望对 install pluginPath 计算 %q", got, want)
	}

	writeInstallState(t, stateDir, map[string]any{"pluginHash": "fallback-hash"})
	if got := pluginHashFor(spool); got != "fallback-hash" {
		t.Fatalf("无 pluginPath 时应使用 pluginHash，得到 %q", got)
	}
}

func TestHandleHookHeartbeatUsesInstallState(t *testing.T) {
	stateDir := t.TempDir()
	spool := filepath.Join(stateDir, "events.jsonl")
	writeInstallState(t, stateDir, map[string]any{"pluginHash": "install-hash"})
	if _, err := runKiloHook(t, kiloObservePolicy(), readFixture(t, "plugin_loaded.json"), spool); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	heartbeat, err := readRuntimeHeartbeat(RuntimeStatePath(stateDir))
	if err != nil {
		t.Fatalf("读取心跳: %v", err)
	}
	if heartbeat.PluginHash != "install-hash" {
		t.Fatalf("plugin_hash = %q，期望安装状态值", heartbeat.PluginHash)
	}
}

func TestReadRuntimeHeartbeatRejectsProductMismatch(t *testing.T) {
	path := RuntimeStatePath(t.TempDir())
	foreign := `{"product":"claude-code","last_event_at":"2026-10-31T00:00:00Z"}`
	if err := os.WriteFile(path, []byte(foreign), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readRuntimeHeartbeat(path); err == nil {
		t.Fatal("product 不匹配的心跳不得视为 Kilo 心跳")
	}

	missing := `{"last_event_at":"2026-10-31T00:00:00Z"}`
	if err := os.WriteFile(path, []byte(missing), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readRuntimeHeartbeat(path); err == nil {
		t.Fatal("缺少 product 的心跳不得视为 Kilo 心跳")
	}

	valid := `{"product":"kilocode","last_event_at":"2026-10-31T00:00:00Z"}`
	if err := os.WriteFile(path, []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readRuntimeHeartbeat(path); err != nil {
		t.Fatalf("合法心跳应可读取: %v", err)
	}
}

func TestCapabilitiesTreatForeignHeartbeatAsUnknown(t *testing.T) {
	pluginDir := t.TempDir()
	writeOwnedPlugin(t, pluginDir)
	stateDir := t.TempDir()
	foreign := `{"product":"codex","last_event_at":"` + time.Now().UTC().Format(time.RFC3339) + `"}`
	if err := os.WriteFile(RuntimeStatePath(stateDir), []byte(foreign), 0o600); err != nil {
		t.Fatal(err)
	}
	capabilities := Capabilities(t.TempDir(), pluginDir, stateDir, "7.8.18")
	if got := findCapability(t, capabilities, "hook:runtime"); got.State != adapter.CapabilityUnknown {
		t.Fatalf("product 不匹配的心跳必须保持 unknown，得到 %q（reason=%q）", got.State, got.Reason)
	}
}

func TestPersistRuntimeHeartbeatStampsProduct(t *testing.T) {
	stateDir := t.TempDir()
	if err := persistRuntimeHeartbeat(stateDir, runtimeHeartbeat{LastEventAt: time.Now().UTC(), Surface: "cli"}); err != nil {
		t.Fatalf("persistRuntimeHeartbeat: %v", err)
	}
	heartbeat, err := readRuntimeHeartbeat(RuntimeStatePath(stateDir))
	if err != nil {
		t.Fatalf("读取心跳: %v", err)
	}
	if heartbeat.Product != productID {
		t.Fatalf("product = %q，期望 kilocode", heartbeat.Product)
	}
}
