package cursor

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

// testSecret 命中内置 secret.api_key 检测器。
const testSecret = "sk-ant-0123456789abcdef"

// hookPayload 构造带公共字段的 Cursor Hook 输入；extra 覆盖或补充事件字段。
func hookPayload(t *testing.T, event string, extra map[string]any) string {
	t.Helper()
	base := map[string]any{
		"conversation_id": "conv-1",
		"generation_id":   "gen-1",
		"hook_event_name": event,
		"cursor_version":  "3.2.16",
		"workspace_roots": []string{"/work/acme"},
	}
	for key, value := range extra {
		base[key] = value
	}
	data, err := json.Marshal(base)
	if err != nil {
		t.Fatalf("构造输入失败: %v", err)
	}
	return string(data)
}

func cursorToolInputPolicy(mode runtime.Mode, action runtime.Action) runtime.Policy {
	return runtime.Policy{
		Version: "1",
		Mode:    mode,
		Rules: []runtime.Rule{{
			ID: "cursor-test-rule", Priority: 100, Event: eventPreToolUse,
			Field: "tool_input", Detector: "secret.api_key",
			Action: action, Replacement: "[REDACTED]",
		}},
	}
}

func cursorPreToolInput(t *testing.T, unknown bool) string {
	t.Helper()
	extra := map[string]any{
		"tool_name":   "Shell",
		"tool_use_id": "toolu-1",
		"cwd":         "/work/acme",
		"tool_input": map[string]any{
			"command":     "echo " + testSecret,
			"description": "search",
		},
	}
	if unknown {
		extra["future_field"] = map[string]any{"nested": true}
	}
	return hookPayload(t, eventPreToolUse, extra)
}

func runCursorHook(t *testing.T, p runtime.Policy, input, spoolPath string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := HandleHook(strings.NewReader(input), &out, p, spoolPath, "cursor-inst")
	return out.String(), err
}

func readSpool(t *testing.T, path string) []runtime.EventRecord {
	t.Helper()
	records, _, err := runtime.ReadEventRecords(path, 0)
	if err != nil {
		t.Fatalf("读取 spool 失败: %v", err)
	}
	return records
}

func countRecords(records []runtime.EventRecord, name string) int {
	count := 0
	for _, rec := range records {
		if rec.NativeEventName == name {
			count++
		}
	}
	return count
}

func coverageState(rec runtime.EventRecord, path string) runtime.CoverageState {
	for _, item := range rec.Coverage {
		if item.Path == path {
			return item.State
		}
	}
	return ""
}

func assertNoTestSecret(t *testing.T, label string, data []byte) {
	t.Helper()
	if bytes.Contains(data, []byte(testSecret)) {
		t.Fatalf("%s 泄漏了测试密钥", label)
	}
}

func TestHandleHookRedactsAndRecords(t *testing.T) {
	spoolPath := filepath.Join(t.TempDir(), "events.jsonl")
	input := cursorPreToolInput(t, true)
	out, err := runCursorHook(t, cursorToolInputPolicy(runtime.ModeBlock, runtime.ActionRedact), input, spoolPath)
	if err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if !strings.Contains(out, `"permission":"allow"`) || !strings.Contains(out, `"updated_input"`) {
		t.Fatalf("redact 应输出 allow 与 updated_input，输出=%q", out)
	}
	if !strings.Contains(out, "[REDACTED]") {
		t.Fatalf("应应用策略 replacement，输出=%q", out)
	}
	assertNoTestSecret(t, "stdout", []byte(out))

	raw, err := os.ReadFile(spoolPath)
	if err != nil {
		t.Fatalf("读取 spool 文件失败: %v", err)
	}
	assertNoTestSecret(t, "spool", raw)

	records := readSpool(t, spoolPath)
	if len(records) != 2 {
		t.Fatalf("spool 记录数 = %d，期望观测事件 + 决策 2 条: %+v", len(records), records)
	}
	obs := records[0]
	if obs.NativeEventName != eventPreToolUse {
		t.Fatalf("首条记录事件名 = %q", obs.NativeEventName)
	}
	if obs.AgentProduct != productID {
		t.Fatalf("agent_product = %q，期望 cursor", obs.AgentProduct)
	}
	if obs.ProductVersion != "3.2.16" {
		t.Fatalf("product_version = %q", obs.ProductVersion)
	}
	if obs.NativeSessionID != "conv-1" || obs.SessionSource != "conversation_id" {
		t.Fatalf("session = (%q, %q)，期望 (conv-1, conversation_id)", obs.NativeSessionID, obs.SessionSource)
	}
	if obs.NativeToolID != "toolu-1" {
		t.Fatalf("native_tool_id = %q", obs.NativeToolID)
	}
	if _, ok := obs.Fields["_axivow_dlp"]; !ok {
		t.Fatalf("观测事件缺少 _axivow_dlp 元数据: %v", obs.Fields)
	}
	if want := len(runtime.KnownFieldNamesFor(productID)); len(obs.Coverage) != want {
		t.Fatalf("coverage 条目 = %d，期望 %d（逐字段覆盖完整）", len(obs.Coverage), want)
	}
	if state := coverageState(obs, "tool_input"); state != runtime.CoverageObserved {
		t.Fatalf("tool_input coverage = %q，期望 observed", state)
	}
	if len(obs.Raw) == 0 {
		t.Fatal("Raw 必须由原始 stdin 字节脱敏后生成")
	}
	if !bytes.Contains(obs.Raw, []byte("future_field")) {
		t.Fatalf("Raw 丢失未声明字段，说明不是原始字节: %s", obs.Raw)
	}
	assertNoTestSecret(t, "Raw", obs.Raw)

	dec := records[1]
	if dec.NativeEventName != "AxivowPolicyDecision" {
		t.Fatalf("第二条记录事件名 = %q", dec.NativeEventName)
	}
	if dec.Fields["action"] != "redacted" || dec.Fields["execution_status"] != "emitted_redact" {
		t.Fatalf("决策标签 = (%v, %v)，期望 (redacted, emitted_redact)", dec.Fields["action"], dec.Fields["execution_status"])
	}
	if dec.Fields["target_event_id"] != obs.EventID {
		t.Fatalf("target_event_id 未指向观测事件")
	}
}

// TestHandleHookRecordsEvidenceAndOmitsUserEmail：成功后必须写 spool 同目录的
// 运行证据（即使状态文件不可写），且契约声明不采集的 user_email 不得进入 Raw。
func TestHandleHookRecordsEvidenceAndOmitsUserEmail(t *testing.T) {
	spoolPath := filepath.Join(t.TempDir(), "events.jsonl")
	evidencePath := EvidencePathFor(spoolPath)
	var payload map[string]any
	if err := json.Unmarshal([]byte(cursorPreToolInput(t, false)), &payload); err != nil {
		t.Fatalf("解析载荷: %v", err)
	}
	payload["user_email"] = "dev@example.test"
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("编码载荷: %v", err)
	}
	input := string(data)
	var out bytes.Buffer
	err = HandleHookWithOptions(strings.NewReader(input), &out,
		runtime.Policy{Version: "1", Mode: runtime.ModeObserve}, spoolPath, "cursor-inst",
		RuntimeOptions{RedactAllowUpdatedInput: true, EvidencePath: evidencePath})
	if err != nil {
		t.Fatalf("HandleHookWithOptions: %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("Observe 事件不应输出决策，实际 %q", out.String())
	}
	records := readSpool(t, spoolPath)
	if len(records) != 1 {
		t.Fatalf("spool 记录数 = %d，期望 1", len(records))
	}
	obs := records[0]
	if bytes.Contains(obs.Raw, []byte("dev@example.test")) || bytes.Contains(obs.Raw, []byte("user_email")) {
		t.Fatalf("Raw 不得包含 user_email: %s", obs.Raw)
	}
	if _, ok := obs.Fields["user_email"]; ok {
		t.Fatalf("Fields 不得包含 user_email: %v", obs.Fields)
	}
	at, err := ReadHookEvidence(evidencePath)
	if err != nil || at == nil {
		t.Fatalf("成功后应写入运行证据文件：at=%v err=%v", at, err)
	}
}

// TestHandleHookStateWriteFailureIsDiagnosed：状态文件不可写时必须留下 stderr
// 诊断，并改用证据文件兜底，不能静默把 hook:runtime 留在 pending_review。
func TestHandleHookStateWriteFailureIsDiagnosed(t *testing.T) {
	spoolPath := filepath.Join(t.TempDir(), "events.jsonl")
	evidencePath := EvidencePathFor(spoolPath)
	missingState := filepath.Join(t.TempDir(), "no-such-dir", "cursor-integration.json")

	old := os.Stderr
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	os.Stderr = writer
	defer func() { os.Stderr = old }()

	input := hookPayload(t, eventSessionStart, map[string]any{"is_background_agent": false})
	if err := HandleHookWithOptions(strings.NewReader(input), io.Discard,
		runtime.Policy{Version: "1", Mode: runtime.ModeObserve}, spoolPath, "cursor-inst",
		RuntimeOptions{RedactAllowUpdatedInput: true, StatePath: missingState, EvidencePath: evidencePath}); err != nil {
		t.Fatalf("HandleHookWithOptions: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("关闭 stderr 管道: %v", err)
	}
	diagnostic, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("读取 stderr 诊断: %v", err)
	}
	if !strings.Contains(string(diagnostic), "写入 last_hook_event_at 失败") {
		t.Fatalf("状态写入失败必须打印诊断，stderr=%q", diagnostic)
	}
	if at, err := ReadHookEvidence(evidencePath); err != nil || at == nil {
		t.Fatalf("状态失败时证据文件应兜底：at=%v err=%v", at, err)
	}
}

func TestHandleHookDenyOutput(t *testing.T) {
	spoolPath := filepath.Join(t.TempDir(), "events.jsonl")
	input := cursorPreToolInput(t, false)
	out, err := runCursorHook(t, cursorToolInputPolicy(runtime.ModeBlock, runtime.ActionDeny), input, spoolPath)
	if err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	var decision map[string]any
	if err := json.Unmarshal([]byte(out), &decision); err != nil {
		t.Fatalf("deny 输出不是单个 JSON 对象: %v (%q)", err, out)
	}
	if decision["permission"] != "deny" {
		t.Fatalf("permission = %v，期望 deny", decision["permission"])
	}
	if message, _ := decision["user_message"].(string); message == "" {
		t.Fatalf("deny 必须带 user_message: %v", decision)
	}
	assertNoTestSecret(t, "stdout", []byte(out))

	records := readSpool(t, spoolPath)
	if len(records) != 2 {
		t.Fatalf("spool 记录数 = %d", len(records))
	}
	dec := records[1]
	if dec.NativeEventName != "AxivowPolicyDecision" {
		t.Fatalf("决策记录事件名 = %q", dec.NativeEventName)
	}
	if dec.Fields["action"] != "denied" || dec.Fields["execution_status"] != "emitted_deny" {
		t.Fatalf("决策标签 = (%v, %v)，期望 (denied, emitted_deny)", dec.Fields["action"], dec.Fields["execution_status"])
	}
}

func TestHandleHookParseFailureRecordsGap(t *testing.T) {
	spoolPath := filepath.Join(t.TempDir(), "events.jsonl")
	// 畸形 JSON，且携带测试密钥，证明未检查内容不会上报。
	input := `{"hook_event_name":"preToolUse","tool_input":{"command":"` + testSecret
	out, err := runCursorHook(t, cursorToolInputPolicy(runtime.ModeBlock, runtime.ActionDeny), input, spoolPath)
	if err == nil {
		t.Fatal("畸形 JSON 应返回诊断错误")
	}
	if out != "" {
		t.Fatalf("解析失败时 stdout 必须为空，实际 %q", out)
	}
	raw, readErr := os.ReadFile(spoolPath)
	if readErr != nil {
		t.Fatalf("覆盖缺口未写入 spool: %v", readErr)
	}
	assertNoTestSecret(t, "spool", raw)
	records := readSpool(t, spoolPath)
	if len(records) != 1 || records[0].NativeEventName != "AxivowCoverageGap" {
		t.Fatalf("应只记录一条 AxivowCoverageGap: %+v", records)
	}
	if records[0].AgentProduct != productID {
		t.Fatalf("覆盖缺口 agent_product = %q", records[0].AgentProduct)
	}
	if reason, _ := records[0].Fields["reason"].(string); reason == "" {
		t.Fatalf("覆盖缺口缺少 reason: %v", records[0].Fields)
	}
	if state := coverageState(records[0], "native_payload"); state != runtime.CoverageNotCollected {
		t.Fatalf("native_payload coverage = %q，期望 not_collected", state)
	}
}

func TestHandleHookOversizeTruncates(t *testing.T) {
	spoolPath := filepath.Join(t.TempDir(), "events.jsonl")
	input := `{"hook_event_name":"preToolUse","tool_input":{"command":"` +
		strings.Repeat(testSecret, 1<<17) + `"}}`
	if len(input) <= maxHookInput {
		t.Fatalf("测试输入 %d 字节未超过上限 %d", len(input), maxHookInput)
	}
	out, err := runCursorHook(t, cursorToolInputPolicy(runtime.ModeBlock, runtime.ActionDeny), input, spoolPath)
	if err == nil {
		t.Fatal("超限输入应返回诊断错误")
	}
	if out != "" {
		t.Fatalf("超限时 stdout 必须为空，实际长度 %d", len(out))
	}
	raw, readErr := os.ReadFile(spoolPath)
	if readErr != nil {
		t.Fatalf("超限覆盖缺口未写入 spool: %v", readErr)
	}
	assertNoTestSecret(t, "spool", raw)
	records := readSpool(t, spoolPath)
	if len(records) != 1 || records[0].NativeEventName != "AxivowCoverageGap" {
		t.Fatalf("应只记录超限覆盖缺口: %+v", records)
	}
	if reason, _ := records[0].Fields["reason"].(string); !strings.Contains(reason, "1 MiB") {
		t.Fatalf("超限 reason = %q，应说明 1 MiB 上限", reason)
	}
}
