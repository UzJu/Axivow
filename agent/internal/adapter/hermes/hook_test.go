package hermes

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// runHermesHook 用给定策略与输入调用 HandleHook，返回 stdout 与错误。
func runHermesHook(t *testing.T, p runtime.Policy, input []byte, spool string) (string, error) {
	t.Helper()
	// Hook 按当前用户 home 刷新集成状态（R19）；隔离到临时目录，绝不写真实
	// ~/.axivow。
	isolatedHome := t.TempDir()
	t.Setenv("HOME", isolatedHome)
	if goruntime.GOOS == "windows" {
		t.Setenv("USERPROFILE", isolatedHome)
	}
	var out bytes.Buffer
	err := HandleHook(bytes.NewReader(input), &out, p, spool, "inst-test")
	return out.String(), err
}

// readSpoolRecords 读取整个 spool 文件。
func readSpoolRecords(t *testing.T, spool string) []runtime.EventRecord {
	t.Helper()
	records, _, err := runtime.ReadEventRecords(spool, 0)
	if err != nil {
		t.Fatalf("读取 spool 失败: %v", err)
	}
	return records
}

// spoolBytes 返回 spool 文件原始字节，用于断言任何原始密钥都没有落盘。
func spoolBytes(t *testing.T, spool string) []byte {
	t.Helper()
	data, err := os.ReadFile(spool)
	if err != nil {
		t.Fatalf("读取 spool 文件失败: %v", err)
	}
	return data
}

// findEvent 返回第一个原生事件名匹配的记录。
func findEvent(t *testing.T, records []runtime.EventRecord, name string) runtime.EventRecord {
	t.Helper()
	for _, rec := range records {
		if rec.NativeEventName == name {
			return rec
		}
	}
	t.Fatalf("spool 中缺少事件 %q: %+v", name, records)
	return runtime.EventRecord{}
}

// recordJSON 把记录重新编码，便于断言敏感值不出现在任何字段中。
func recordJSON(t *testing.T, rec runtime.EventRecord) string {
	t.Helper()
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatalf("编码记录失败: %v", err)
	}
	return string(data)
}

// denyPolicy 构造 Block 模式下的单规则策略。
func denyPolicy(rule runtime.Rule) runtime.Policy {
	return runtime.Policy{Version: "test-v1", Mode: runtime.ModeBlock, Rules: []runtime.Rule{rule}}
}

// TestHandleHookBlocksTerminal 断言 pre_tool_call 的 deny 输出 Hermes block，
// 并把观测事件与 denied/emitted_deny 决定写入 spool，且不落盘原始密钥。
func TestHandleHookBlocksTerminal(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	payload := fixturePayload(t, "pre_tool_call")
	payload["tool_input"] = map[string]any{"command": "rm -rf / # " + testSecret}
	input := marshalPayload(t, payload)

	out, err := runHermesHook(t, denyPolicy(runtime.Rule{
		ID: "deny-pre-tool", Event: eventPreToolCall, Action: runtime.ActionDeny,
	}), input, spool)
	if err != nil {
		t.Fatalf("HandleHook 返回错误: %v", err)
	}
	decision := decodeDecision(t, []byte(out))
	assertOnlyKeys(t, decision, "action", "message")
	if decision["action"] != "block" {
		t.Fatalf("pre_tool_call deny 应输出 block: %v", decision)
	}

	records := readSpoolRecords(t, spool)
	if len(records) != 2 {
		t.Fatalf("应写入观测事件与策略决定两条记录，实际 %d: %+v", len(records), records)
	}
	obs := findEvent(t, records, eventPreToolCall)
	if obs.AgentProduct != productID {
		t.Fatalf("agent_product = %q，期望 %q", obs.AgentProduct, productID)
	}
	if obs.NativeToolID != fixtureToolCallID {
		t.Fatalf("native_tool_id = %q，期望 %q", obs.NativeToolID, fixtureToolCallID)
	}
	if obs.NativeSessionID != fixtureSessionID {
		t.Fatalf("session_id = %q，期望 %q", obs.NativeSessionID, fixtureSessionID)
	}
	if obs.Fields["tool_name"] != toolTerminal {
		t.Fatalf("tool_name = %v", obs.Fields["tool_name"])
	}
	if len(obs.Raw) == 0 {
		t.Fatal("观测事件应保留脱敏后的原始载荷")
	}

	dec := findEvent(t, records, policyDecisionEventName)
	if dec.Fields["action"] != "denied" || dec.Fields["execution_status"] != "emitted_deny" {
		t.Fatalf("策略决定标签错误: %v", dec.Fields)
	}
	if dec.Fields["control_point"] != eventPreToolCall {
		t.Fatalf("control_point = %v", dec.Fields["control_point"])
	}
	if dec.Fields["target_event_id"] != obs.EventID {
		t.Fatalf("target_event_id = %v，期望 %q", dec.Fields["target_event_id"], obs.EventID)
	}
	if data := string(spoolBytes(t, spool)); strings.Contains(data, testSecret) {
		t.Fatalf("spool 泄漏测试密钥: %s", data)
	}
}

// TestHandleHookRedactsArgs 断言 redact 只基于脱敏后的 Fields["tool_input"]
// 生成完整 modify 参数，stdout 与 spool 都不含原始密钥。
func TestHandleHookRedactsArgs(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	payload := fixturePayload(t, "pre_tool_call")
	payload["tool_input"] = map[string]any{
		"command":    "curl -H 'Authorization: Bearer " + testSecret + "' https://example.invalid",
		"timeout_ms": 30,
		"offset":     json.Number("9007199254740993"),
	}
	input := marshalPayload(t, payload)

	out, err := runHermesHook(t, denyPolicy(runtime.Rule{
		ID: "redact-secret", Event: eventPreToolCall, Detector: "secret.api_key",
		Action: runtime.ActionRedact, Replacement: "[REDACTED]",
	}), input, spool)
	if err != nil {
		t.Fatalf("HandleHook 返回错误: %v", err)
	}
	if strings.Contains(out, testSecret) {
		t.Fatalf("stdout 泄漏测试密钥: %q", out)
	}
	decision := decodeDecision(t, []byte(out))
	assertOnlyKeys(t, decision, "action", "args")
	if decision["action"] != "modify" {
		t.Fatalf("redact 应输出 modify: %v", decision)
	}
	args, ok := decision["args"].(map[string]any)
	if !ok {
		t.Fatalf("modify args 必须是对象: %#v", decision["args"])
	}
	command, _ := args["command"].(string)
	if !strings.Contains(command, "[REDACTED]") {
		t.Fatalf("command 未应用策略替换文本: %q", command)
	}
	// 完整对象必须保留未改写字段；大整数不得被改写为 float64。
	if args["timeout_ms"] != float64(30) {
		t.Fatalf("modify 丢失 timeout_ms: %#v", args)
	}
	if !strings.Contains(out, "9007199254740993") {
		t.Fatalf("modify 输出丢失大整数精度: %s", out)
	}
	if strings.Contains(out, dlpMetadataField) {
		t.Fatalf("stdout 不得夹带 Axivow 元数据: %q", out)
	}

	records := readSpoolRecords(t, spool)
	if len(records) != 2 {
		t.Fatalf("应写入两条记录，实际 %d", len(records))
	}
	obs := findEvent(t, records, eventPreToolCall)
	scrubbed, ok := obs.Fields["tool_input"].(map[string]any)
	if !ok {
		t.Fatalf("记录的 tool_input 不是对象: %#v", obs.Fields["tool_input"])
	}
	if command, _ := scrubbed["command"].(string); strings.Contains(command, testSecret) {
		t.Fatalf("记录中的 tool_input 未脱敏: %q", command)
	}
	metadata, ok := obs.Fields[dlpMetadataField].(map[string]any)
	if !ok {
		t.Fatalf("观测记录缺少 %s 元数据: %v", dlpMetadataField, obs.Fields)
	}
	if metadata["applied"] != true {
		t.Fatalf("已执行 redact 时 applied 应为 true: %v", metadata)
	}
	dec := findEvent(t, records, policyDecisionEventName)
	if dec.Fields["action"] != "redacted" || dec.Fields["execution_status"] != "emitted_redact" {
		t.Fatalf("策略决定标签错误: %v", dec.Fields)
	}
	if data := string(spoolBytes(t, spool)); strings.Contains(data, testSecret) {
		t.Fatalf("spool 泄漏测试密钥: %s", data)
	}
}

// TestHandleHookRedactNonObjectToolInputDenies 断言 R13：pre_tool_call 的
// tool_input 非对象时追加 CoverageUnknown，且 redact 降级为 block，记录与真实
// 输出一致（denied/emitted_deny）。
func TestHandleHookRedactNonObjectToolInputDenies(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	payload := fixturePayload(t, "pre_tool_call")
	payload["tool_input"] = []any{"a", "b"}
	out, err := runHermesHook(t, denyPolicy(runtime.Rule{
		ID: "redact-secret", Event: eventPreToolCall, Action: runtime.ActionRedact,
	}), marshalPayload(t, payload), spool)
	if err != nil {
		t.Fatalf("HandleHook 返回错误: %v", err)
	}
	decision := decodeDecision(t, []byte(out))
	if decision["action"] != "block" || decision["message"] != unsafeModifyMessage {
		t.Fatalf("非对象 tool_input 的 redact 必须降级为 block: %v", decision)
	}

	records := readSpoolRecords(t, spool)
	obs := findEvent(t, records, eventPreToolCall)
	var found *runtime.FieldCoverage
	for i := range obs.Coverage {
		if obs.Coverage[i].Path == toolInputField && obs.Coverage[i].State == runtime.CoverageUnknown {
			found = &obs.Coverage[i]
		}
	}
	if found == nil || found.Reason != toolInputUnknownReason {
		t.Fatalf("缺少 tool_input CoverageUnknown 记录: %+v", obs.Coverage)
	}
	dec := findEvent(t, records, policyDecisionEventName)
	if dec.Fields["action"] != "denied" || dec.Fields["execution_status"] != "emitted_deny" {
		t.Fatalf("降级为 block 时必须记录 denied/emitted_deny: %v", dec.Fields)
	}
}

// TestHandleHookObservesPostToolCall 断言非同步事件只观察：stdout 为空，
// spool 记录 would_block/not_applied，且 tool_result 已脱敏。
func TestHandleHookObservesPostToolCall(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	payload := fixturePayload(t, "post_tool_call")
	extra, _ := payload["extra"].(map[string]any)
	extra["result"] = "tool returned " + testSecret
	input := marshalPayload(t, payload)

	out, err := runHermesHook(t, denyPolicy(runtime.Rule{
		ID: "deny-post-tool", Event: "post_tool_call", Action: runtime.ActionDeny,
	}), input, spool)
	if err != nil {
		t.Fatalf("HandleHook 返回错误: %v", err)
	}
	if out != "" {
		t.Fatalf("post_tool_call 不得输出决策，实际 %q", out)
	}

	records := readSpoolRecords(t, spool)
	if len(records) != 2 {
		t.Fatalf("应写入两条记录，实际 %d", len(records))
	}
	obs := findEvent(t, records, "post_tool_call")
	result, _ := obs.Fields["tool_result"].(string)
	if !strings.Contains(result, "[已脱敏:secret.api_key]") {
		t.Fatalf("tool_result 未脱敏: %q", result)
	}
	dec := findEvent(t, records, policyDecisionEventName)
	if dec.Fields["action"] != "would_block" || dec.Fields["execution_status"] != "not_applied" {
		t.Fatalf("非同步控制点必须记录 would_block/not_applied: %v", dec.Fields)
	}
	if data := string(spoolBytes(t, spool)); strings.Contains(data, testSecret) {
		t.Fatalf("spool 泄漏测试密钥: %s", data)
	}
}

// TestHandleHookRejectsUnmanagedEvent 断言不在受管 11 事件目录内的
// hook_event_name（含空名）不会被映射成正常事件：不输出决策、exit 0，只记录
// 固定原因的覆盖缺口，且事件名与载荷都不落盘。
func TestHandleHookRejectsUnmanagedEvent(t *testing.T) {
	cases := []struct {
		name    string
		payload string
	}{
		{"未知事件", `{"hook_event_name":"pre_api_request","tool_input":{"command":"` + testSecret + `"}}`},
		{"空事件名", `{"hook_event_name":"","tool_input":{"command":"` + testSecret + `"}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spool := filepath.Join(t.TempDir(), "events.jsonl")
			out, err := runHermesHook(t, denyPolicy(runtime.Rule{
				ID: "deny-anything", Event: eventPreToolCall, Action: runtime.ActionDeny,
			}), []byte(tc.payload), spool)
			if err != nil {
				t.Fatalf("不受管事件必须按 exit 0 返回，实际 %v", err)
			}
			if out != "" {
				t.Fatalf("不受管事件不得输出决策，实际 %q", out)
			}
			records := readSpoolRecords(t, spool)
			if len(records) != 1 || records[0].NativeEventName != coverageGapEventName {
				t.Fatalf("应只写一条覆盖缺口: %+v", records)
			}
			if got := records[0].Fields["reason"]; got != gapReasonUnmanaged {
				t.Fatalf("gap reason = %v，期望 %q", got, gapReasonUnmanaged)
			}
			if data := string(spoolBytes(t, spool)); strings.Contains(data, testSecret) {
				t.Fatalf("覆盖缺口泄漏原始载荷: %s", data)
			}
			if strings.Contains(string(spoolBytes(t, spool)), "pre_api_request") {
				t.Fatal("不受管的事件名不应写入记录")
			}
		})
	}
}

// TestHandleHookParseFailureRecordsGap 断言无法解析的输入写覆盖缺口并返回
// FailClosedError，stdout 为空，原始载荷不落盘。
func TestHandleHookParseFailureRecordsGap(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	input := []byte(`{"hook_event_name":"pre_tool_call","tool_input":{"command":"` + testSecret + `"`)

	out, err := runHermesHook(t, runtime.DefaultObservePolicy(), input, spool)
	var failClosed *FailClosedError
	if !errors.As(err, &failClosed) {
		t.Fatalf("解析失败应返回 FailClosedError，实际 %v", err)
	}
	if failClosed.Reason == "" {
		t.Fatal("FailClosedError 必须带简短原因")
	}
	if out != "" {
		t.Fatalf("解析失败不得输出决策，实际 %q", out)
	}
	records := readSpoolRecords(t, spool)
	if len(records) != 1 || records[0].NativeEventName != coverageGapEventName {
		t.Fatalf("应只写一条覆盖缺口: %+v", records)
	}
	if records[0].Fields["reason"] != gapReasonUnparseable {
		t.Fatalf("gap reason = %v", records[0].Fields["reason"])
	}
	if data := string(spoolBytes(t, spool)); strings.Contains(data, testSecret) {
		t.Fatalf("覆盖缺口泄漏原始载荷: %s", data)
	}
}

// TestHandleHookOversizeTruncates 断言超过 1 MiB 的输入不解析、不输出决策，
// 覆盖缺口把受控大字段标记为 truncated。
func TestHandleHookOversizeTruncates(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	payload := fixturePayload(t, "pre_llm_call")
	extra, _ := payload["extra"].(map[string]any)
	extra["conversation_history"] = strings.Repeat("a", maxHookInput+16)
	input := marshalPayload(t, payload)
	if len(input) <= maxHookInput {
		t.Fatalf("测试输入必须超过 1 MiB，实际 %d", len(input))
	}

	out, err := runHermesHook(t, runtime.DefaultObservePolicy(), input, spool)
	var failClosed *FailClosedError
	if !errors.As(err, &failClosed) {
		t.Fatalf("超限输入应返回 FailClosedError，实际 %v", err)
	}
	if out != "" {
		t.Fatalf("超限输入不得输出决策，实际 %q", out)
	}
	records := readSpoolRecords(t, spool)
	if len(records) != 1 || records[0].NativeEventName != coverageGapEventName {
		t.Fatalf("应只写一条覆盖缺口: %+v", records)
	}
	if records[0].Fields["reason"] != gapReasonOversize {
		t.Fatalf("gap reason = %v", records[0].Fields["reason"])
	}
	if records[0].Fields["_axivow_truncated"] != true {
		t.Fatalf("超限缺口应标记截断: %v", records[0].Fields)
	}
	var history, payloadCoverage *runtime.FieldCoverage
	for i := range records[0].Coverage {
		c := &records[0].Coverage[i]
		switch c.Path {
		case "conversation_history":
			history = c
		case nativePayloadField:
			payloadCoverage = c
		}
	}
	if history == nil || history.State != coverageTruncated {
		t.Fatalf("conversation_history 应标记 truncated: %+v", records[0].Coverage)
	}
	if payloadCoverage == nil || payloadCoverage.State != coverageTruncated {
		t.Fatalf("native_payload 应标记 truncated: %+v", records[0].Coverage)
	}
}

// TestHandleHookNoRawSecrets 断言原始载荷中的凭证在任何记录通道（Fields、Raw、
// 未知字段）都被脱敏，且 stdout 不含密钥或元数据。
func TestHandleHookNoRawSecrets(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	payload := fixturePayload(t, "pre_tool_call")
	payload["tool_input"] = map[string]any{"command": "export TOKEN=" + testSecret}
	payload["debug_blob"] = "top-level unknown " + testSecret
	extra, _ := payload["extra"].(map[string]any)
	extra["unknown_diagnostic"] = "extra unknown " + testSecret
	extra["result"] = "controlled field " + testSecret
	input := marshalPayload(t, payload)

	out, err := runHermesHook(t, runtime.DefaultObservePolicy(), input, spool)
	if err != nil {
		t.Fatalf("HandleHook 返回错误: %v", err)
	}
	if out != "" {
		t.Fatalf("Observe 策略不得输出决策，实际 %q", out)
	}
	records := readSpoolRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("未命中规则时只应写观测事件，实际 %d 条", len(records))
	}
	obs := records[0]
	if obs.AgentProduct != productID || obs.NativeEventName != eventPreToolCall {
		t.Fatalf("观测记录标识错误: %+v", obs)
	}
	if strings.Contains(string(obs.Raw), testSecret) {
		t.Fatalf("Raw 未脱敏: %s", obs.Raw)
	}
	if _, ok := obs.Fields["debug_blob"]; ok {
		t.Fatal("未声明的顶层字段不应进入 Fields，只应保留在 Raw")
	}
	if _, ok := obs.Fields["unknown_diagnostic"]; ok {
		t.Fatal("未映射的 extra 字段不应进入 Fields，只应保留在 Raw")
	}
	if data := recordJSON(t, obs); strings.Contains(data, testSecret) {
		t.Fatalf("观测记录泄漏测试密钥: %s", data)
	}
	if data := string(spoolBytes(t, spool)); strings.Contains(data, testSecret) {
		t.Fatalf("spool 泄漏测试密钥: %s", data)
	}
}

// TestHandleHookFailClosedError 断言 HandleHook 的内部失败统一返回
// FailClosedError；main 据此在 fail_closed 开启且产品为 hermes 时返回 exit 2。
func TestHandleHookFailClosedError(t *testing.T) {
	parseFailure, err := runHermesHook(t, runtime.DefaultObservePolicy(),
		[]byte("not json"), filepath.Join(t.TempDir(), "events.jsonl"))
	if parseFailure != "" {
		t.Fatalf("解析失败不得输出内容: %q", parseFailure)
	}
	var failClosed *FailClosedError
	if !errors.As(err, &failClosed) {
		t.Fatalf("解析失败应返回 FailClosedError，实际 %v", err)
	}

	oversize := []byte(`{"hook_event_name":"pre_llm_call","extra":{"conversation_history":"` +
		strings.Repeat("a", maxHookInput+16) + `"}}`)
	if _, err := runHermesHook(t, runtime.DefaultObservePolicy(), oversize, ""); !errors.As(err, &failClosed) {
		t.Fatalf("超限输入应返回 FailClosedError，实际 %v", err)
	}

	// 成功路径不得返回 FailClosedError。
	if err := HandleHook(strings.NewReader(`{"hook_event_name":"post_tool_call"}`), &bytes.Buffer{},
		runtime.DefaultObservePolicy(), "", "inst-test"); err != nil {
		t.Fatalf("成功路径不应返回错误: %v", err)
	}
}

// TestHandleHookExpiredFailClosedPolicyBlocks 断言过期策略在 failureMode=closed
// 时于 pre_tool_call 直接拒绝，并记录 denied/emitted_deny（即使没有 rule_id）。
func TestHandleHookExpiredFailClosedPolicyBlocks(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	policy := runtime.Policy{
		Version:           "test-expired",
		Mode:              runtime.ModeBlock,
		ExpiresAtUnixNano: time.Now().Add(-time.Hour).UnixNano(),
		FailureMode:       runtime.FailureModeClosed,
	}
	out, err := runHermesHook(t, policy, marshalPayload(t, fixturePayload(t, "pre_tool_call")), spool)
	if err != nil {
		t.Fatalf("HandleHook 返回错误: %v", err)
	}
	decision := decodeDecision(t, []byte(out))
	if decision["action"] != "block" {
		t.Fatalf("过期且 fail-closed 的策略应阻断 pre_tool_call: %v", decision)
	}
	dec := findEvent(t, readSpoolRecords(t, spool), policyDecisionEventName)
	if dec.Fields["action"] != "denied" || dec.Fields["execution_status"] != "emitted_deny" {
		t.Fatalf("无 rule_id 的拒绝也必须记录: %v", dec.Fields)
	}
}

// 测试辅助函数

// marshalPayload 把测试载荷编码为 JSON。
func marshalPayload(t *testing.T, payload map[string]any) []byte {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("编码测试载荷失败: %v", err)
	}
	return data
}
