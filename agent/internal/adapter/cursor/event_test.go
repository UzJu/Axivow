package cursor

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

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

func TestDuplicateAcrossScopesRecordsOnce(t *testing.T) {
	spoolPath := filepath.Join(t.TempDir(), "events.jsonl")
	policy := cursorToolInputPolicy(runtime.ModeBlock, runtime.ActionDeny)
	input := cursorPreToolInput(t, false)

	first, err := runCursorHook(t, policy, input, spoolPath)
	if err != nil {
		t.Fatalf("第一次 HandleHook: %v", err)
	}
	second, err := runCursorHook(t, policy, input, spoolPath)
	if err != nil {
		t.Fatalf("第二次 HandleHook: %v", err)
	}
	if first == "" || first != second {
		t.Fatalf("两次都应输出相同决策: first=%q second=%q", first, second)
	}
	records := readSpool(t, spoolPath)
	if got := countRecords(records, eventPreToolUse); got != 1 {
		t.Fatalf("同一事件应只记录一次，实际 %d 条", got)
	}
	if got := countRecords(records, "AxivowPolicyDecision"); got != 1 {
		t.Fatalf("同一事件应只记录一条决策，实际 %d 条", got)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(spoolPath), "cursor-dedupe.jsonl")); err != nil {
		t.Fatalf("去重文件未创建: %v", err)
	}
}

func TestDedupeExpires(t *testing.T) {
	spoolPath := filepath.Join(t.TempDir(), "events.jsonl")
	policy := cursorToolInputPolicy(runtime.ModeBlock, runtime.ActionDeny)
	input := cursorPreToolInput(t, false)

	if _, err := runCursorHook(t, policy, input, spoolPath); err != nil {
		t.Fatalf("第一次 HandleHook: %v", err)
	}
	ageDedupeEntries(t, spoolPath, dedupeTTL+time.Second)
	if _, err := runCursorHook(t, policy, input, spoolPath); err != nil {
		t.Fatalf("第二次 HandleHook: %v", err)
	}
	records := readSpool(t, spoolPath)
	if got := countRecords(records, eventPreToolUse); got != 2 {
		t.Fatalf("TTL 过期后应再次记录，实际 %d 条观测事件", got)
	}
	if got := countRecords(records, "AxivowPolicyDecision"); got != 2 {
		t.Fatalf("TTL 过期后应再次记录决策，实际 %d 条", got)
	}
}

// mutateFixture 读取夹具后覆盖指定顶层字段，用于构造同一 generation 内不同操作。
func mutateFixture(t *testing.T, fixture string, changes map[string]any) string {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(readFixture(t, fixture), &payload); err != nil {
		t.Fatalf("解析夹具 %s 失败: %v", fixture, err)
	}
	for key, value := range changes {
		payload[key] = value
	}
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("编码夹具 %s 失败: %v", fixture, err)
	}
	return string(data)
}

// TestDedupeKeyKeepsDistinctOperations：14/21 事件没有 tool_use_id/tool_call_id，
// 同一 generation 内的不同 command/file_path 不能被去重吞掉；完全相同的重复仍只
// 记录一次。
func TestDedupeKeyKeepsDistinctOperations(t *testing.T) {
	cases := []struct {
		name     string
		fixture  string
		changes  []map[string]any
		wantRows int
	}{
		{
			name:    "shell-different-command",
			fixture: "before_shell_execution",
			changes: []map[string]any{
				{"command": "npm test -- --runInBand"},
				{"command": "npm run build"},
			},
			wantRows: 2,
		},
		{
			name:    "read-different-file",
			fixture: "before_read_file",
			changes: []map[string]any{
				{"file_path": "/work/acme/src/a.go"},
				{"file_path": "/work/acme/src/b.go"},
			},
			wantRows: 2,
		},
		{
			name:    "edit-different-file",
			fixture: "after_file_edit",
			changes: []map[string]any{
				{"file_path": "/work/acme/src/a.go"},
				{"file_path": "/work/acme/src/b.go"},
			},
			wantRows: 2,
		},
		{
			name:     "identical-duplicate",
			fixture:  "before_shell_execution",
			changes:  []map[string]any{{}, {}},
			wantRows: 1,
		},
	}
	policy := runtime.Policy{Version: "1", Mode: runtime.ModeObserve}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spoolPath := filepath.Join(t.TempDir(), "events.jsonl")
			for _, change := range tc.changes {
				if _, err := runCursorHook(t, policy, mutateFixture(t, tc.fixture, change), spoolPath); err != nil {
					t.Fatalf("HandleHook: %v", err)
				}
			}
			records := readSpool(t, spoolPath)
			if got := countRecords(records, fixtureEvents[tc.fixture]); got != tc.wantRows {
				t.Fatalf("观测事件 = %d 条，期望 %d 条", got, tc.wantRows)
			}
		})
	}
}

func TestClaimEventRejectsConcurrentDuplicates(t *testing.T) {
	spoolPath := filepath.Join(t.TempDir(), "events.jsonl")
	const workers = 6
	start := make(chan struct{})
	results := make(chan bool, workers)
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			fresh, err := claimEvent(spoolPath, "same-key")
			results <- fresh
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("并发 claimEvent 出错: %v", err)
		}
	}
	freshCount := 0
	for fresh := range results {
		if fresh {
			freshCount++
		}
	}
	if freshCount != 1 {
		t.Fatalf("并发去重放行 %d 次，期望恰好 1 次", freshCount)
	}
}

func TestClaimEventRecoversStaleLock(t *testing.T) {
	spoolPath := filepath.Join(t.TempDir(), "events.jsonl")
	lockPath := filepath.Join(filepath.Dir(spoolPath), "cursor-dedupe.jsonl.lock")
	if err := os.WriteFile(lockPath, []byte("stale"), 0o600); err != nil {
		t.Fatalf("准备陈旧锁失败: %v", err)
	}
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(lockPath, old, old); err != nil {
		t.Fatalf("设置陈旧锁时间失败: %v", err)
	}
	fresh, err := claimEvent(spoolPath, "key-after-stale-lock")
	if err != nil {
		t.Fatalf("陈旧锁应被清理: %v", err)
	}
	if !fresh {
		t.Fatal("陈旧锁清理后首次 claim 应为 fresh")
	}
	if _, statErr := os.Stat(lockPath); !os.IsNotExist(statErr) {
		t.Fatalf("claim 结束后锁文件应被释放，stat 错误=%v", statErr)
	}
}

// ageDedupeEntries 把去重文件的条目时间整体调老，模拟 TTL 过期，避免测试等待 10 秒。
func ageDedupeEntries(t *testing.T, spoolPath string, age time.Duration) {
	t.Helper()
	path := filepath.Join(filepath.Dir(spoolPath), "cursor-dedupe.jsonl")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取去重文件失败: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	aged := make([]string, 0, len(lines))
	stamp := time.Now().UTC().Add(-age)
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var entry dedupeEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("解析去重条目失败: %v", err)
		}
		entry.ObservedAt = stamp
		encoded, err := json.Marshal(entry)
		if err != nil {
			t.Fatalf("编码去重条目失败: %v", err)
		}
		aged = append(aged, string(encoded))
	}
	if err := os.WriteFile(path, []byte(strings.Join(aged, "\n")+"\n"), 0o600); err != nil {
		t.Fatalf("写回去重文件失败: %v", err)
	}
}
