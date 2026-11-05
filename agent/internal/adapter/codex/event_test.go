package codex

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// testSecret 会被内置 secret.api_key 规则命中；任何记录中出现它即视为泄漏。
const testSecret = "sk-ant-api0123456789abcdef"

// runCodexHook 调用 HandleHook 并返回 stdout 与错误，spool 为空串时不写记录。
func runCodexHook(t *testing.T, p runtime.Policy, input, spool string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := HandleHook(strings.NewReader(input), &out, p, spool, "codex-inst-test")
	return out.String(), err
}

func readSpoolRecords(t *testing.T, path string) []runtime.EventRecord {
	t.Helper()
	records, _, err := runtime.ReadEventRecords(path, 0)
	if err != nil {
		t.Fatalf("读取 spool 失败: %v", err)
	}
	return records
}

func findEvent(records []runtime.EventRecord, name string) (runtime.EventRecord, bool) {
	for _, rec := range records {
		if rec.NativeEventName == name {
			return rec, true
		}
	}
	return runtime.EventRecord{}, false
}

func mustFindEvent(t *testing.T, records []runtime.EventRecord, name string) runtime.EventRecord {
	t.Helper()
	rec, ok := findEvent(records, name)
	if !ok {
		t.Fatalf("spool 中没有 %s 事件: %+v", name, records)
	}
	return rec
}

func jsonInput(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func fieldString(t *testing.T, rec runtime.EventRecord, key string) string {
	t.Helper()
	value, ok := rec.Fields[key].(string)
	if !ok {
		t.Fatalf("字段 %q 不是字符串: %v", key, rec.Fields[key])
	}
	return value
}

func preToolUseSecretInput(t *testing.T, permissionMode string) string {
	t.Helper()
	return jsonInput(t, map[string]any{
		"hook_event_name": "PreToolUse",
		"session_id":      "sess-secret",
		"turn_id":         fixtureTurnID,
		"permission_mode": permissionMode,
		"tool_name":       "Bash",
		"tool_use_id":     fixtureToolID,
		"tool_input":      map[string]any{"command": "echo " + testSecret},
	})
}

// TestHandleHookParseFailureRecordsGap 断言畸形输入只写覆盖缺口、stdout 为空，
// 且缺口不携带原始载荷。
func TestHandleHookParseFailureRecordsGap(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	// 截断的 JSON：包含测试密钥片段，但整体无法解析。
	broken := `{"hook_event_name":"PreToolUse","session_id":"s1","tool_input":{"command":"echo ` + testSecret
	out, err := runCodexHook(t, runtime.DefaultObservePolicy(), broken, spool)
	if err == nil {
		t.Fatal("畸形输入应返回错误")
	}
	if out != "" {
		t.Fatalf("解析失败时 stdout 必须为空，实际: %q", out)
	}
	records := readSpoolRecords(t, spool)
	if len(records) != 1 {
		t.Fatalf("解析失败只应写一条覆盖缺口，实际 %d 条: %+v", len(records), records)
	}
	gap := records[0]
	if gap.NativeEventName != coverageGapEventName {
		t.Fatalf("事件名 = %q", gap.NativeEventName)
	}
	if gap.Fields["reason"] != gapReasonUnparseable {
		t.Fatalf("gap reason = %v", gap.Fields["reason"])
	}
	if detail, _ := gap.Fields["detail"].(string); detail == "" {
		t.Fatal("gap detail 应包含错误概述")
	}
	data, readErr := os.ReadFile(spool)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if strings.Contains(string(data), testSecret) {
		t.Fatalf("覆盖缺口泄漏原始载荷: %s", data)
	}
}

// TestHandleHookOversizeInputRecordsGap 断言超过 1 MiB 的输入不解析、不写
// stdout，只记录覆盖缺口。
func TestHandleHookOversizeInputRecordsGap(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	input := `{"hook_event_name":"UserPromptSubmit","prompt":"` + strings.Repeat("a", maxHookInput+16) + `"}`
	out, err := runCodexHook(t, runtime.DefaultObservePolicy(), input, spool)
	if err == nil {
		t.Fatal("超限输入应返回错误")
	}
	if out != "" {
		t.Fatalf("超限输入不得写 stdout，实际长度 %d", len(out))
	}
	records := readSpoolRecords(t, spool)
	if len(records) != 1 || records[0].NativeEventName != coverageGapEventName {
		t.Fatalf("应只写一条覆盖缺口: %+v", records)
	}
	if records[0].Fields["reason"] != gapReasonOversize {
		t.Fatalf("gap reason = %v", records[0].Fields["reason"])
	}
}

// TestHandleHookOversizeToolResponseTruncates 断言超大 tool_response 截断为
// 前缀并标记，而不是丢弃整个事件。
func TestHandleHookOversizeToolResponseTruncates(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	input := jsonInput(t, map[string]any{
		"hook_event_name": "PostToolUse",
		"session_id":      "sess-trunc",
		"turn_id":         fixtureTurnID,
		"tool_name":       "Bash",
		"tool_use_id":     fixtureToolID,
		"tool_input":      map[string]any{"command": "ls"},
		"tool_response":   map[string]any{"stdout": strings.Repeat("x", maxToolResponseBytes+512)},
	})
	if _, err := runCodexHook(t, runtime.DefaultObservePolicy(), input, spool); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	records := readSpoolRecords(t, spool)
	obs := mustFindEvent(t, records, "PostToolUse")
	if obs.Fields[truncatedField] != true {
		t.Fatalf("缺少 %s 标记: %v", truncatedField, obs.Fields[truncatedField])
	}
	prefix := fieldString(t, obs, toolResponseField)
	if len(prefix) > maxToolResponseBytes {
		t.Fatalf("截断后仍有 %d 字节，超过上限 %d", len(prefix), maxToolResponseBytes)
	}
	if prefix == "" {
		t.Fatal("截断后应保留前缀")
	}
	var truncated *runtime.FieldCoverage
	for i := range obs.Coverage {
		if obs.Coverage[i].Path == toolResponseField {
			truncated = &obs.Coverage[i]
		}
	}
	if truncated == nil || truncated.State != coverageTruncated {
		t.Fatalf("coverage 缺少 truncated 记录: %+v", obs.Coverage)
	}
}

// TestSessionIdentityFallback 覆盖 session_id → transcript_path → 进程内 synthetic。
func TestSessionIdentityFallback(t *testing.T) {
	if id, source := sessionIdentity(HookEvent{SessionID: "native-1"}); id != "native-1" || source != "native" {
		t.Fatalf("session_id 优先: %q/%q", id, source)
	}
	const transcript = "/home/dev/.codex/sessions/rollout-1.jsonl"
	sum := sha256.Sum256([]byte(transcript))
	want := "transcript-" + hex.EncodeToString(sum[:8])
	for i := 0; i < 2; i++ {
		id, source := sessionIdentity(HookEvent{TranscriptPath: transcript})
		if id != want || source != "synthetic" {
			t.Fatalf("transcript 派生 key = %q/%q，期望 %q/synthetic", id, source, want)
		}
	}
	id, source := sessionIdentity(HookEvent{})
	if source != "synthetic" || !strings.HasPrefix(id, "synthetic-") {
		t.Fatalf("无会话证据时应使用进程内 synthetic key: %q/%q", id, source)
	}

	// HandleHook 层验证：只有 transcript_path 时记录派生 session 与来源。
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	input := jsonInput(t, map[string]any{
		"hook_event_name": "UserPromptSubmit",
		"transcript_path": transcript,
		"prompt":          "普通输入",
	})
	if _, err := runCodexHook(t, runtime.DefaultObservePolicy(), input, spool); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	obs := mustFindEvent(t, readSpoolRecords(t, spool), "UserPromptSubmit")
	if obs.NativeSessionID != want || obs.SessionSource != "synthetic" {
		t.Fatalf("spool session = %q/%q", obs.NativeSessionID, obs.SessionSource)
	}
}

// TestMissingTurnIDMarked 断言 turn_id 缺失时写入显式标记，供 Span 退回事件序配对。
func TestMissingTurnIDMarked(t *testing.T) {
	without := filepath.Join(t.TempDir(), "without.jsonl")
	input := jsonInput(t, map[string]any{
		"hook_event_name": "UserPromptSubmit",
		"session_id":      "sess-turn",
		"prompt":          "普通输入",
	})
	if _, err := runCodexHook(t, runtime.DefaultObservePolicy(), input, without); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if _, ok := mustFindEvent(t, readSpoolRecords(t, without), "UserPromptSubmit").Fields[turnIDField]; ok {
		t.Fatal("缺失的 turn_id 不应被伪造成存在")
	}
	if got := mustFindEvent(t, readSpoolRecords(t, without), "UserPromptSubmit").Fields[turnIDMissingField]; got != true {
		t.Fatalf("%s = %v，期望 true", turnIDMissingField, got)
	}

	with := filepath.Join(t.TempDir(), "with.jsonl")
	input = jsonInput(t, map[string]any{
		"hook_event_name": "UserPromptSubmit",
		"session_id":      "sess-turn",
		"turn_id":         fixtureTurnID,
		"prompt":          "普通输入",
	})
	if _, err := runCodexHook(t, runtime.DefaultObservePolicy(), input, with); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	obs := mustFindEvent(t, readSpoolRecords(t, with), "UserPromptSubmit")
	if _, ok := obs.Fields[turnIDMissingField]; ok {
		t.Fatalf("turn_id 存在时不应写入缺失标记: %v", obs.Fields)
	}
	if obs.Fields[turnIDField] != fixtureTurnID {
		t.Fatalf("turn_id = %v", obs.Fields[turnIDField])
	}
}

// TestHandleHookUsesPlatformDetectors 断言 DLP 使用平台策略规则集：自定义分类
// 能被脱敏，不被内置规则集的缺失静默漏检。
func TestHandleHookUsesPlatformDetectors(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	p := runtime.Policy{
		Version: "1", Mode: runtime.ModeBlock, Products: []string{productID},
		Detectors: []runtime.DetectorSpec{{
			Category: "custom.acme_token", Name: "ACME token", Pattern: `ACME-[0-9]{6}`,
		}},
	}
	input := jsonInput(t, map[string]any{
		"hook_event_name": "UserPromptSubmit",
		"session_id":      "sess-custom",
		"prompt":          "使用 ACME-123456 登录",
	})
	out, err := runCodexHook(t, p, input, spool)
	if err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if strings.TrimSpace(out) != "" {
		t.Fatalf("本地规则已移除，自定义 detector 不应产生同步决策: %q", out)
	}
	data, readErr := os.ReadFile(spool)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if strings.Contains(string(data), "ACME-123456") {
		t.Fatalf("自定义分类未被脱敏: %s", data)
	}
	if !strings.Contains(string(data), "[已脱敏:custom.acme_token]") {
		t.Fatalf("spool 缺少自定义分类占位符: %s", data)
	}
}

// TestEventRecordNativeIDs 断言 spool 记录保留原生产品 ID，且未知 schema 版本留空。
func TestEventRecordNativeIDs(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	if _, err := runCodexHook(t, runtime.DefaultObservePolicy(), readFixtureString(t, "pre_tool_use"), spool); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	if _, err := runCodexHook(t, runtime.DefaultObservePolicy(), readFixtureString(t, "subagent_start"), spool); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	records := readSpoolRecords(t, spool)
	pre := mustFindEvent(t, records, "PreToolUse")
	if pre.NativeToolID != fixtureToolID || pre.NativeAgentID != "" {
		t.Fatalf("PreToolUse native id = %q/%q", pre.NativeAgentID, pre.NativeToolID)
	}
	sub := mustFindEvent(t, records, "SubagentStart")
	if sub.NativeAgentID != fixtureAgentID {
		t.Fatalf("SubagentStart NativeAgentID = %q", sub.NativeAgentID)
	}
	for _, rec := range records {
		if rec.NativeSchemaVersion != "" {
			t.Fatalf("Codex schema 版本未知，应留空: %q", rec.NativeSchemaVersion)
		}
	}
}

// readFixtureString 返回夹具原文，供 HandleHook 直接消费。
func readFixtureString(t *testing.T, name string) string {
	t.Helper()
	return string(readFixture(t, name))
}

// TestHandleHookCodexSelfProtection 断言 Codex 下删除自身配置始终 deny，
// 不受策略 observe 影响。
func TestHandleHookCodexSelfProtection(t *testing.T) {
	t.Setenv("CODEX_HOME", filepath.Join(t.TempDir(), ".codex"))
	spool := filepath.Join(t.TempDir(), "events.jsonl")
	input := jsonInput(t, map[string]any{
		"hook_event_name": "PreToolUse",
		"session_id":      "sess-selfprotect",
		"permission_mode": "default",
		"tool_name":       "Bash",
		"tool_use_id":     fixtureToolID,
		"tool_input":      map[string]any{"command": "rm -rf ~/.codex"},
	})
	out, err := runCodexHook(t, runtime.DefaultObservePolicy(), input, spool)
	if err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	hso := hookSpecific(t, decodeOutput(t, []byte(out)))
	if hso["permissionDecision"] != "deny" {
		t.Fatalf("自保护应 deny: %v", hso)
	}
	reason, _ := hso["permissionDecisionReason"].(string)
	if !strings.HasPrefix(reason, "Axivow Security blocked: ") {
		t.Fatalf("自保护 deny 缺少品牌: %q", reason)
	}
	dec := mustFindEvent(t, readSpoolRecords(t, spool), policyDecisionEventName)
	if dec.Fields["rule_id"] != runtime.SelfProtectionRuleID {
		t.Fatalf("自保护决策规则归属错误: %v", dec.Fields)
	}
}
