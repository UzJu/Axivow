package workbuddy

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// testSecret 会被内置 secret.api_key 规则命中；任何记录中出现它即视为泄漏。
const testSecret = "sk-ant-api0123456789abcdef"

// readEvents 读取 spool 中的全部事件记录。
func readEvents(t *testing.T, path string) []runtime.EventRecord {
	t.Helper()
	records, _, err := runtime.ReadEventRecords(path, 0)
	if err != nil {
		t.Fatalf("读取 spool 失败: %v", err)
	}
	return records
}

// mustReadFile 读取文件内容，失败时终止测试。
func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取文件 %s 失败: %v", path, err)
	}
	return data
}

// findEvent 按原生事件名查找 spool 记录。
func findEvent(records []runtime.EventRecord, name string) (runtime.EventRecord, bool) {
	for _, rec := range records {
		if rec.NativeEventName == name {
			return rec, true
		}
	}
	return runtime.EventRecord{}, false
}

// failingReader 模拟 stdin 读取失败。
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("stdin 读取失败") }

// TestHandleHookWritesObservationAndNoOpinion 断言无规则时只写观测事件并向
// stdout 输出合法的 {}。
func TestHandleHookWritesObservationAndNoOpinion(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	var out bytes.Buffer
	data := readFixture(t, "post_tool_use.json")
	if err := HandleHook(bytes.NewReader(data), &out, runtime.DefaultObservePolicy(), spool, "inst-1"); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out.String()) != "{}" {
		t.Fatalf("stdout = %q", out.String())
	}
	recs := readEvents(t, spool)
	if len(recs) != 1 || recs[0].AgentProduct != string(ProductID) {
		t.Fatalf("unexpected spool records: %+v", recs)
	}
	if recs[0].NativeEventName != "PostToolUse" {
		t.Fatalf("native event name = %q", recs[0].NativeEventName)
	}
	if recs[0].AgentInstanceID != "inst-1" {
		t.Fatalf("instance id = %q", recs[0].AgentInstanceID)
	}
}

// TestHandleHookParseErrorStillWritesValidJSON 断言坏 JSON 时先输出 {} 再返回错误，
// 且 spool 只记录覆盖缺口。
func TestHandleHookParseErrorStillWritesValidJSON(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	var out bytes.Buffer
	err := HandleHook(strings.NewReader("{not json"), &out, runtime.DefaultObservePolicy(), spool, "inst-1")
	if err == nil {
		t.Fatal("want error")
	}
	if strings.TrimSpace(out.String()) != "{}" {
		t.Fatalf("stdout = %q, want {}", out.String())
	}
	recs := readEvents(t, spool)
	if len(recs) != 1 || recs[0].NativeEventName != coverageGapEventName {
		t.Fatalf("unexpected spool records: %+v", recs)
	}
	if recs[0].Fields["reason"] != gapReasonUnparseable {
		t.Fatalf("gap reason = %v", recs[0].Fields["reason"])
	}
}

// TestHandleHookReadErrorWritesNoOpinion 断言连 stdin 都读不到时 stdout 仍是合法
// JSON，避免宿主把空输出当作非法 JSON。
func TestHandleHookReadErrorWritesNoOpinion(t *testing.T) {
	var out bytes.Buffer
	err := HandleHook(failingReader{}, &out, runtime.DefaultObservePolicy(), "", "inst-1")
	if err == nil {
		t.Fatal("want error")
	}
	if strings.TrimSpace(out.String()) != "{}" {
		t.Fatalf("stdout = %q, want {}", out.String())
	}
}

// TestHandleHookOversizeInputWritesNoOpinion 断言超过 1 MiB 的载荷被丢弃，
// 只写覆盖缺口且 stdout 仍为 {}。
func TestHandleHookOversizeInputWritesNoOpinion(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	var out bytes.Buffer
	oversize := strings.Repeat("x", maxHookInput+1)
	err := HandleHook(strings.NewReader(oversize), &out, runtime.DefaultObservePolicy(), spool, "inst-1")
	if err == nil {
		t.Fatal("want error")
	}
	if strings.TrimSpace(out.String()) != "{}" {
		t.Fatalf("stdout = %q, want {}", out.String())
	}
	recs := readEvents(t, spool)
	if len(recs) != 1 || recs[0].NativeEventName != coverageGapEventName {
		t.Fatalf("unexpected spool records: %+v", recs)
	}
	if recs[0].Fields["reason"] != gapReasonOversize {
		t.Fatalf("gap reason = %v", recs[0].Fields["reason"])
	}
}

// TestHandleHookEmptyEventNameTreatedAsUnparseable 断言缺少 hook_event_name 时
// 按不可解析处理：输出 {}、记录覆盖缺口、返回错误，且不写观测事件。
func TestHandleHookEmptyEventNameTreatedAsUnparseable(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	var out bytes.Buffer
	err := HandleHook(strings.NewReader(`{"session_id":"s1","tool_name":"Bash"}`), &out, runtime.DefaultObservePolicy(), spool, "inst-1")
	if err == nil {
		t.Fatal("want error")
	}
	if strings.TrimSpace(out.String()) != "{}" {
		t.Fatalf("stdout = %q, want {}", out.String())
	}
	recs := readEvents(t, spool)
	if len(recs) != 1 || recs[0].NativeEventName != coverageGapEventName {
		t.Fatalf("unexpected spool records: %+v", recs)
	}
	if recs[0].Fields["reason"] != gapReasonUnparseable {
		t.Fatalf("gap reason = %v", recs[0].Fields["reason"])
	}
	if detail, _ := recs[0].Fields["detail"].(string); !strings.Contains(detail, "hook_event_name") {
		t.Fatalf("gap detail = %q", detail)
	}
}

// TestHandleHookRedactsToolInputBeforeSpool 断言 DLP 在写 spool 之前完成脱敏：
// Fields、原始 Raw 与整份 spool 文件都不得出现测试密钥。
func TestHandleHookRedactsToolInputBeforeSpool(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	payload := []byte(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","permission_mode":"default","tool_input":{"command":"echo ` + testSecret + `"}}`)
	if err := HandleHook(bytes.NewReader(payload), io.Discard, runtime.DefaultObservePolicy(), spool, "inst-1"); err != nil {
		t.Fatal(err)
	}
	raw := string(mustReadFile(t, spool))
	if strings.Contains(raw, testSecret) {
		t.Fatal("credential leaked into spool")
	}
	if !strings.Contains(raw, "[已脱敏:secret.api_key]") {
		t.Fatalf("spool 未见 DLP 占位符: %s", raw)
	}
}

// TestHandleHookRawScrubsUnknownFields 断言原始 stdin 的未知顶层字段经脱敏后
// 进入 Raw，既能回放又不泄漏凭证。
func TestHandleHookRawScrubsUnknownFields(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	payload := []byte(`{"hook_event_name":"Notification","session_id":"s1","future_field":{"note":"` + testSecret + `"}}`)
	if err := HandleHook(bytes.NewReader(payload), io.Discard, runtime.DefaultObservePolicy(), spool, "inst-1"); err != nil {
		t.Fatal(err)
	}
	recs := readEvents(t, spool)
	obs, ok := findEvent(recs, "Notification")
	if !ok {
		t.Fatalf("missing Notification record: %+v", recs)
	}
	raw := string(obs.Raw)
	if !strings.Contains(raw, "future_field") {
		t.Fatalf("未知字段未保留在 Raw: %s", raw)
	}
	if strings.Contains(raw, testSecret) {
		t.Fatalf("Raw 泄漏测试密钥: %s", raw)
	}
}

// TestHandleHookMarksMissingGeneration 断言缺少 generation_id 时记录
// _axivow_generation_missing，且不伪造 generation_id 字段。
func TestHandleHookMarksMissingGeneration(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	payload := []byte(`{"hook_event_name":"PostToolUse","session_id":"s1","tool_name":"Bash"}`)
	if err := HandleHook(bytes.NewReader(payload), io.Discard, runtime.DefaultObservePolicy(), spool, "inst-1"); err != nil {
		t.Fatal(err)
	}
	obs, ok := findEvent(readEvents(t, spool), "PostToolUse")
	if !ok {
		t.Fatal("missing PostToolUse record")
	}
	if obs.Fields[generationIDMissingField] != true {
		t.Fatalf("%s = %v", generationIDMissingField, obs.Fields[generationIDMissingField])
	}
	if _, exists := obs.Fields[generationIDField]; exists {
		t.Fatalf("缺失时不得伪造 %s", generationIDField)
	}
}

// TestHandleHookKeepsGenerationID 断言存在 generation_id 时不写缺失标记。
func TestHandleHookKeepsGenerationID(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	data := readFixture(t, "post_tool_use.json")
	if err := HandleHook(bytes.NewReader(data), io.Discard, runtime.DefaultObservePolicy(), spool, "inst-1"); err != nil {
		t.Fatal(err)
	}
	obs, ok := findEvent(readEvents(t, spool), "PostToolUse")
	if !ok {
		t.Fatal("missing PostToolUse record")
	}
	if obs.Fields[generationIDField] != "gen-fixture-0001" {
		t.Fatalf("%s = %v", generationIDField, obs.Fields[generationIDField])
	}
	if _, exists := obs.Fields[generationIDMissingField]; exists {
		t.Fatalf("提供 %s 时不得写缺失标记", generationIDField)
	}
}

// TestHandleHookTruncatesLargeToolResponse 断言超限 tool_response 在脱敏后截断
// 为前缀并声明 truncated 覆盖状态。
func TestHandleHookTruncatesLargeToolResponse(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	payload, err := json.Marshal(map[string]any{
		"hook_event_name": "PostToolUse",
		"session_id":      "s1",
		"tool_name":       "Bash",
		"tool_response":   map[string]any{"stdout": strings.Repeat("a", maxToolResponseBytes+1024)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := HandleHook(bytes.NewReader(payload), io.Discard, runtime.DefaultObservePolicy(), spool, "inst-1"); err != nil {
		t.Fatal(err)
	}
	obs, ok := findEvent(readEvents(t, spool), "PostToolUse")
	if !ok {
		t.Fatal("missing PostToolUse record")
	}
	if obs.Fields[truncatedField] != true {
		t.Fatalf("%s = %v", truncatedField, obs.Fields[truncatedField])
	}
	value, _ := obs.Fields[toolResponseField].(string)
	if len(value) > maxToolResponseBytes {
		t.Fatalf("tool_response 未截断: %d bytes", len(value))
	}
	found := false
	for _, c := range obs.Coverage {
		if c.Path == toolResponseField && c.State == coverageTruncated {
			found = true
		}
	}
	if !found {
		t.Fatalf("缺少 truncated 覆盖记录: %+v", obs.Coverage)
	}
}

// TestRecordHookEventsWritesDecisionRecord 断言命中规则时同时写观测事件与策略
// 决定事件，并用 target_event_id 关联；WorkBuddy 不得声称 enforced。
func TestRecordHookEventsWritesDecisionRecord(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	data := readFixture(t, "pre_tool_use.json")
	e, err := ParseHookEvent(data)
	if err != nil {
		t.Fatal(err)
	}
	p := runtime.DefaultObservePolicy()
	dlp := runtime.ScrubFieldsWithFor(p.DetectorSet(), string(ProductID), Normalize(e).Fields)
	recordHookEvents(spool, e, data, runtime.LegacyPolicyBundle(p), dlp, runtime.Decision{Action: runtime.ActionDeny, RuleID: "deny-read-secret"}, nil, nil, nil, "inst-1")
	recs := readEvents(t, spool)
	if len(recs) != 2 {
		t.Fatalf("want observation + decision, got %+v", recs)
	}
	obs, ok := findEvent(recs, "PreToolUse")
	if !ok {
		t.Fatal("missing observation record")
	}
	dec, ok := findEvent(recs, policyDecisionEventName)
	if !ok {
		t.Fatal("missing policy decision record")
	}
	if dec.Fields["action"] != "denied" {
		t.Fatalf("action = %v", dec.Fields["action"])
	}
	if dec.Fields["execution_status"] == "enforced" {
		t.Fatal("WorkBuddy 不得声称 enforced")
	}
	if dec.Fields["target_event_id"] != obs.EventID {
		t.Fatalf("决策未关联观测事件: %v", dec.Fields["target_event_id"])
	}
	if dec.Fields["rule_id"] != "deny-read-secret" || dec.Fields["control_point"] != "PreToolUse" {
		t.Fatalf("决策字段错误: %v", dec.Fields)
	}
}

// TestEmittedDecisionDowngradesRedactWithoutAutoRewrite 断言 redact 无法输出
// updatedInput 时记录为实际输出的 deny，且保留规则归属。
func TestEmittedDecisionDowngradesRedactWithoutAutoRewrite(t *testing.T) {
	e := HookEvent{HookEventName: "PreToolUse", ToolName: "Bash", PermissionMode: "default"}
	d := runtime.Decision{Action: runtime.ActionRedact, RuleID: "redact-secrets", Reason: "策略脱敏"}
	got := emittedDecision(e, d, json.RawMessage(`{"command":"echo [已脱敏:secret.api_key]"}`))
	if got.Action != runtime.ActionDeny {
		t.Fatalf("action = %q, want deny", got.Action)
	}
	if got.RuleID != "redact-secrets" {
		t.Fatalf("rule id = %q", got.RuleID)
	}
	if got.Reason == d.Reason {
		t.Fatal("降级后不得沿用“已执行脱敏”的策略原因")
	}
}

// TestEmittedDecisionKeepsAutoRewrite 断言满足自动改写条件时保留 redact 决策。
func TestEmittedDecisionKeepsAutoRewrite(t *testing.T) {
	e := HookEvent{HookEventName: "PreToolUse", ToolName: "Bash", PermissionMode: permissionModeBypassPermissions}
	d := runtime.Decision{Action: runtime.ActionRedact, RuleID: "redact-secrets"}
	if got := emittedDecision(e, d, json.RawMessage(`{"command":"echo [已脱敏:secret.api_key]"}`)); got.Action != runtime.ActionRedact {
		t.Fatalf("action = %q, want redact", got.Action)
	}
}

// TestSessionIdentityFallbacks 断言会话身份按 native → transcript 哈希 → 进程内
// synthetic 的顺序回退。
func TestSessionIdentityFallbacks(t *testing.T) {
	if id, src := sessionIdentity(HookEvent{SessionID: "s1"}); id != "s1" || src != "native" {
		t.Fatalf("native identity = %q/%q", id, src)
	}
	first, src := sessionIdentity(HookEvent{TranscriptPath: "/tmp/a.jsonl"})
	second, _ := sessionIdentity(HookEvent{TranscriptPath: "/tmp/a.jsonl"})
	if src != "synthetic" || first != second || !strings.HasPrefix(first, "transcript-") {
		t.Fatalf("transcript identity = %q/%q, %q", first, src, second)
	}
	empty, src := sessionIdentity(HookEvent{})
	if src != "synthetic" || !strings.HasPrefix(empty, "synthetic-") {
		t.Fatalf("synthetic identity = %q/%q", empty, src)
	}
}
