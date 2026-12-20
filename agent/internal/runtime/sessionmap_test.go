package runtime

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

// fakeProcessEnumeration replaces the probe with a synthetic process table and
// returns a counter of how often it was called.
func fakeProcessEnumeration(t *testing.T, procs []platform.Process) *int {
	t.Helper()
	calls := new(int)
	prev := enumerateSessionProcesses
	enumerateSessionProcesses = func() ([]platform.Process, error) {
		*calls = *calls + 1
		return procs, nil
	}
	t.Cleanup(func() { enumerateSessionProcesses = prev })
	return calls
}

func fakeProcessEnumerationError(t *testing.T) *int {
	t.Helper()
	calls := new(int)
	prev := enumerateSessionProcesses
	enumerateSessionProcesses = func() ([]platform.Process, error) {
		*calls = *calls + 1
		return nil, errors.New("探针不可用")
	}
	t.Cleanup(func() { enumerateSessionProcesses = prev })
	return calls
}

func testProc(pid, ppid int, name string) platform.Process {
	return platform.Process{PID: pid, PPID: ppid, Name: name, Executable: "/usr/local/bin/" + name}
}

func TestRecordAndLoadSessionPID(t *testing.T) {
	fakeProcessEnumeration(t, nil)
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	if err := RecordSessionPID(spool, "sess-1", ProductHermes, 4242, PIDKindHook); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
	rec, err := LoadSessionPID(dir, "sess-1")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.PID != 4242 || rec.SessionID != "sess-1" || rec.Product != ProductHermes {
		t.Fatalf("record = %+v", rec)
	}
	if rec.Product != ProductHermes || rec.PIDKind != PIDKindHook {
		t.Fatalf("产品/进程类型未持久化: %+v", rec)
	}
	if rec.EffectiveProduct() != ProductHermes || rec.EffectivePIDKind() != PIDKindHook {
		t.Fatalf("Effective* 与记录不一致: %+v", rec)
	}
	if time.Since(rec.ObservedAt) > time.Minute {
		t.Fatalf("observed_at 过旧: %v", rec.ObservedAt)
	}
	if _, err := LoadSessionPID(dir, "sess-2"); err == nil {
		t.Fatal("未知会话不应返回记录")
	}
}

func TestRecordSessionPIDDefaultsProductAndKind(t *testing.T) {
	fakeProcessEnumeration(t, nil)
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	if err := RecordSessionPID(spool, "sess-1", "", 4242, ""); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
	rec, err := LoadSessionPID(dir, "sess-1")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.Product != ProductClaudeCode || rec.PIDKind != PIDKindHook {
		t.Fatalf("空产品/类型应按 claude-code/hook 落盘: %+v", rec)
	}
}

func TestLoadSessionPIDLegacyRecordDefaults(t *testing.T) {
	dir := t.TempDir()
	sessions := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	// Task 8 之前写入的记录只有 session_id/pid/observed_at；只能按 claude-code
	// 解释，不能当成未知产品。
	legacy := map[string]any{
		"session_id":  "sess-1",
		"pid":         4242,
		"observed_at": time.Now().UTC(),
	}
	data, _ := json.Marshal(legacy)
	path := filepath.Join(sessions, sessionFileName("sess-1"))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	rec, err := LoadSessionPID(dir, "sess-1")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.EffectiveProduct() != ProductClaudeCode {
		t.Fatalf("历史记录应按 claude-code 兼容: %q", rec.EffectiveProduct())
	}
	if rec.EffectivePIDKind() != PIDKindHook {
		t.Fatalf("历史记录应按 hook 兼容: %q", rec.EffectivePIDKind())
	}
	if rec.Product != ProductClaudeCode {
		t.Fatalf("历史记录 Product = %q，期望 claude-code", rec.Product)
	}
}

func TestLoadSessionPIDDefaultsLegacyProduct(t *testing.T) {
	// 历史记录没有 product 字段；只能按 claude-code 解释，不能当成未知产品。
	dir := t.TempDir()
	sessions := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]any{
		"session_id":  "sess-legacy",
		"pid":         4242,
		"observed_at": time.Now().UTC(),
	})
	if err := os.WriteFile(filepath.Join(sessions, sessionFileName("sess-legacy")), data, 0o600); err != nil {
		t.Fatal(err)
	}
	rec, err := LoadSessionPID(dir, "sess-legacy")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.Product != "claude-code" {
		t.Fatalf("历史记录 Product = %q，期望 claude-code", rec.Product)
	}
}

func TestLoadSessionPIDRejectsMismatchedSession(t *testing.T) {
	dir := t.TempDir()
	sessions := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(SessionPID{SessionID: "other", PID: 1, ObservedAt: time.Now()})
	path := filepath.Join(sessions, sessionFileName("sess-1"))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSessionPID(dir, "sess-1"); err == nil {
		t.Fatal("内容与会话不匹配时应拒绝")
	}
}

func TestRecordSessionPIDStoresResolvedClient(t *testing.T) {
	fakeProcessEnumeration(t, []platform.Process{
		testProc(4200, 4190, "axivow-agent"), // hook
		testProc(4190, 4180, "sh"),
		testProc(4180, 4170, "codex"), // 客户端祖先
	})
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	if err := RecordSessionPID(spool, "sess-1", ProductCodex, 4200, PIDKindHook); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
	rec, err := LoadSessionPID(dir, "sess-1")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.PID != 4180 {
		t.Fatalf("pid = %d，期望记录解析出的客户端 4180", rec.PID)
	}
	if rec.PIDKind != PIDKindClient {
		t.Fatalf("pid_kind = %q，期望 client", rec.PIDKind)
	}
	if rec.Product != ProductCodex {
		t.Fatalf("product = %q", rec.Product)
	}
}

func TestRecordSessionPIDKeepsHookWhenNoClientAncestor(t *testing.T) {
	fakeProcessEnumeration(t, []platform.Process{
		testProc(4200, 4190, "axivow-agent"),
		testProc(4190, 1, "sh"),
	})
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	if err := RecordSessionPID(spool, "sess-1", ProductCodex, 4200, PIDKindHook); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
	rec, err := LoadSessionPID(dir, "sess-1")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.PID != 4200 || rec.PIDKind != PIDKindHook {
		t.Fatalf("未找到客户端祖先时应保留 hook 记录: %+v", rec)
	}
}

func TestRecordSessionPIDFallsBackWhenEnumerationFails(t *testing.T) {
	fakeProcessEnumerationError(t)
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	if err := RecordSessionPID(spool, "sess-1", ProductCodex, 4200, PIDKindHook); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
	rec, err := LoadSessionPID(dir, "sess-1")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.PID != 4200 || rec.PIDKind != PIDKindHook {
		t.Fatalf("探针失败时应回退为 hook 记录: %+v", rec)
	}
}

func TestRecordSessionPIDReusesFreshClientRecord(t *testing.T) {
	calls := fakeProcessEnumeration(t, []platform.Process{
		testProc(4200, 4190, "axivow-agent"),
		testProc(4190, 4180, "sh"),
		testProc(4180, 4170, "codex"),
	})
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	if err := RecordSessionPID(spool, "sess-1", ProductCodex, 4200, PIDKindHook); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
	if *calls != 1 {
		t.Fatalf("首次记录应枚举一次，实际 %d 次", *calls)
	}
	// 后续 hook 进程 PID 不同，但同一会话已有新鲜 client 记录。
	if err := RecordSessionPID(spool, "sess-1", ProductCodex, 4300, PIDKindHook); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
	if *calls != 1 {
		t.Fatalf("已有新鲜 client 记录时不应重复枚举，实际 %d 次", *calls)
	}
	rec, err := LoadSessionPID(dir, "sess-1")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.PID != 4180 || rec.PIDKind != PIDKindClient {
		t.Fatalf("新鲜 client 记录不应被覆盖: %+v", rec)
	}
}

func TestRecordSessionPIDExplicitClientKindSkipsEnumeration(t *testing.T) {
	calls := fakeProcessEnumeration(t, []platform.Process{
		testProc(4180, 4170, "codex"),
	})
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	if err := RecordSessionPID(spool, "sess-1", ProductCodex, 4180, PIDKindClient); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
	if *calls != 0 {
		t.Fatalf("已解析的 client 记录不应枚举进程表，实际 %d 次", *calls)
	}
	rec, err := LoadSessionPID(dir, "sess-1")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.PID != 4180 || rec.PIDKind != PIDKindClient {
		t.Fatalf("record = %+v", rec)
	}
}

func TestRecordSessionPIDNegativeCacheSkipsEnumeration(t *testing.T) {
	calls := fakeProcessEnumeration(t, []platform.Process{
		testProc(4200, 4190, "axivow-agent"),
		testProc(4190, 1, "sh"),
	})
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	if err := RecordSessionPID(spool, "sess-1", ProductCodex, 4200, PIDKindHook); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
	if *calls != 1 {
		t.Fatalf("首次记录应枚举一次，实际 %d 次", *calls)
	}
	rec, err := LoadSessionPID(dir, "sess-1")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.LastResolveFailedAt == nil {
		t.Fatal("解析失败应记录 last_resolve_failed_at")
	}
	// 同一会话的新 hook PID 不应被绑定到旧 hook PID 的负缓存抑制。
	if err := RecordSessionPID(spool, "sess-1", ProductCodex, 4300, PIDKindHook); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
	if *calls != 2 {
		t.Fatalf("新 hook PID 应重新枚举，实际 %d 次", *calls)
	}
	after, err := LoadSessionPID(dir, "sess-1")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if after.PID != 4300 || after.EffectivePIDKind() != PIDKindHook ||
		after.LastResolveFailedHookPID != 4300 {
		t.Fatalf("新 hook PID 的失败记录异常: %+v", after)
	}
}

func TestRecordSessionPIDNegativeCacheExpires(t *testing.T) {
	calls := fakeProcessEnumeration(t, []platform.Process{
		testProc(4200, 4190, "axivow-agent"),
		testProc(4190, 4180, "sh"),
		testProc(4180, 4170, "codex"),
	})
	dir := t.TempDir()
	sessions := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	stale := time.Now().Add(-11 * time.Minute).UTC()
	data, _ := json.Marshal(map[string]any{
		"session_id":             "sess-1",
		"product":                ProductCodex,
		"pid":                    4200,
		"pid_kind":               PIDKindHook,
		"observed_at":            stale,
		"last_resolve_failed_at": stale,
	})
	if err := os.WriteFile(filepath.Join(sessions, sessionFileName("sess-1")), data, 0o600); err != nil {
		t.Fatal(err)
	}
	spool := filepath.Join(dir, "events.jsonl")
	if err := RecordSessionPID(spool, "sess-1", ProductCodex, 4200, PIDKindHook); err != nil {
		t.Fatalf("RecordSessionPID: %v", err)
	}
	if *calls != 1 {
		t.Fatalf("负缓存过期后应重新枚举，实际 %d 次", *calls)
	}
	rec, err := LoadSessionPID(dir, "sess-1")
	if err != nil {
		t.Fatalf("LoadSessionPID: %v", err)
	}
	if rec.PID != 4180 || rec.EffectivePIDKind() != PIDKindClient {
		t.Fatalf("过期后应重新解析出客户端: %+v", rec)
	}
	if rec.LastResolveFailedAt != nil {
		t.Fatalf("解析成功后应清除 last_resolve_failed_at: %v", rec.LastResolveFailedAt)
	}
}

func TestListSessionPIDsSkipsInvalidRecords(t *testing.T) {
	fakeProcessEnumeration(t, nil)
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	for _, session := range []string{"sess-a", "sess-b"} {
		if err := RecordSessionPID(spool, session, ProductClaudeCode, 7000, PIDKindClient); err != nil {
			t.Fatalf("RecordSessionPID(%s): %v", session, err)
		}
	}
	sessions := filepath.Join(dir, "sessions")
	if err := os.WriteFile(filepath.Join(sessions, "broken.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessions, "empty.json"), []byte(`{"session_id":""}`), 0o600); err != nil {
		t.Fatal(err)
	}
	records := ListSessionPIDs(dir)
	if len(records) != 2 {
		t.Fatalf("ListSessionPIDs 返回 %d 条，期望 2 条: %+v", len(records), records)
	}
	ids := map[string]bool{}
	for _, rec := range records {
		ids[rec.SessionID] = true
		if rec.PID != 7000 || rec.EffectivePIDKind() != PIDKindClient {
			t.Errorf("session 记录异常: %+v", rec)
		}
	}
	if !ids["sess-a"] || !ids["sess-b"] {
		t.Errorf("缺失会话记录: %+v", ids)
	}
	if got := ListSessionPIDs(t.TempDir()); len(got) != 0 {
		t.Errorf("没有 sessions 目录时应返回空列表: %+v", got)
	}
}

// RecordHookSessionPID 必须在同步路径外：只写记录，不枚举进程表。
func TestRecordHookSessionPIDDoesNotEnumerate(t *testing.T) {
	calls := fakeProcessEnumeration(t, []platform.Process{testProc(4242, 1, "node")})
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	if err := RecordHookSessionPID(spool, "s1", "claude-code", 4242); err != nil {
		t.Fatal(err)
	}
	if *calls != 0 {
		t.Fatalf("Hook 同步路径不得枚举进程表，实际 %d 次", *calls)
	}
	rec, err := LoadSessionPID(dir, "s1")
	if err != nil || rec.PID != 4242 || rec.PIDKind != PIDKindHook {
		t.Fatalf("记录错误: %+v err=%v", rec, err)
	}
}

// 后台解析只枚举一次，并写回客户端 PID。
func TestResolveSessionClientPIDWalksOnce(t *testing.T) {
	calls := fakeProcessEnumeration(t, []platform.Process{
		testProc(4242, 1, "node"),
		testProc(1, 0, "codex"),
	})
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	if err := RecordHookSessionPID(spool, "s1", "codex", 4242); err != nil {
		t.Fatal(err)
	}
	if err := ResolveSessionClientPID(spool, "s1", "codex"); err != nil {
		t.Fatal(err)
	}
	if *calls != 1 {
		t.Fatalf("后台解析应枚举一次，实际 %d", *calls)
	}
	rec, err := LoadSessionPID(dir, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if rec.PIDKind != PIDKindClient || rec.PID != 1 {
		t.Fatalf("解析结果 = %+v", rec)
	}
}
