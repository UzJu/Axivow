// Cursor Hook 跨来源去重测试：键判别字段、TTL、并发与陈旧锁。
package cursor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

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
	if first != "" || first != second {
		t.Fatalf("未实机验证的 Cursor 只能输出空意见: first=%q second=%q", first, second)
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
// 同一 generation 内的不同 command/file_path、并行子代理与回复正文不能被去重
// 吞掉；完全相同的重复仍只记录一次。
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
			name:    "parallel-subagent-stop-different-summary",
			fixture: "subagent_stop",
			changes: []map[string]any{
				{"summary": "worker A finished"},
				{"summary": "worker B finished"},
			},
			wantRows: 2,
		},
		{
			name:    "same-generation-after-agent-response",
			fixture: "after_agent_response",
			changes: []map[string]any{
				{"text": "first assistant response"},
				{"text": "second assistant response"},
			},
			wantRows: 2,
		},
		{
			name:    "different-prompts",
			fixture: "before_submit_prompt",
			changes: []map[string]any{
				{"prompt": "first user prompt"},
				{"prompt": "second user prompt"},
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
