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

// recordWithoutDLPSamples 删除 `_axivow_dlp` 元数据后重新编码事件记录。
// 产品默认在 detections[].original 保存命中原文样本，属于受控元数据；
// 字段正文与 raw 仍必须完全脱敏。
func recordWithoutDLPSamples(t *testing.T, rec runtime.EventRecord) string {
	t.Helper()
	var decoded map[string]any
	if err := json.Unmarshal([]byte(recordJSON(t, rec)), &decoded); err != nil {
		t.Fatalf("解码记录失败: %v", err)
	}
	if fields, ok := decoded["fields"].(map[string]any); ok {
		delete(fields, "_axivow_dlp")
	}
	data, err := json.Marshal(decoded)
	if err != nil {
		t.Fatalf("重新编码记录失败: %v", err)
	}
	return string(data)
}

// spoolWithoutDLPSamples 读取 spool 并删除每行的 `_axivow_dlp` 元数据。
func spoolWithoutDLPSamples(t *testing.T, spool string) string {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(string(spoolBytes(t, spool))), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("spool 行不是有效 JSON: %v", err)
		}
		if fields, ok := record["fields"].(map[string]any); ok {
			delete(fields, "_axivow_dlp")
		}
		data, err := json.Marshal(record)
		if err != nil {
			t.Fatalf("重新编码 spool 行失败: %v", err)
		}
		out = append(out, string(data))
	}
	return strings.Join(out, "\n")
}

// TestHandleHookRejectsUnmanagedEvent 断言不在受管 11 事件目录内的
// hook_event_name（含空名）不会被映射成正常事件：不输出决策、exit 0，只记录
// 固定原因的覆盖缺口，且事件名与载荷都不落盘。
func TestHandleHookRejectsUnmanagedEvent(t *testing.T) {
	cases := []struct {
		name    string
		payload string
	}{
		{"未知事件", `{"hook_event_name":"transform_api_error_classification","tool_input":{"command":"` + testSecret + `"}}`},
		{"空事件名", `{"hook_event_name":"","tool_input":{"command":"` + testSecret + `"}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spool := filepath.Join(t.TempDir(), "events.jsonl")
			out, err := runHermesHook(t, runtime.DefaultObservePolicy(), []byte(tc.payload), spool)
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
			if strings.Contains(string(spoolBytes(t, spool)), "transform_api_error_classification") {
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
	if data := recordWithoutDLPSamples(t, obs); strings.Contains(data, testSecret) {
		t.Fatalf("观测记录泄漏测试密钥: %s", data)
	}
	if data := spoolWithoutDLPSamples(t, spool); strings.Contains(data, testSecret) {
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
