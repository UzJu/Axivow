package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

func TestRecordHookSessionPIDPreservesFreshClientAndNegativeCache(t *testing.T) {
	calls := fakeProcessEnumeration(t, []platform.Process{
		testProc(4200, 4190, "axivow-agent"),
		testProc(4190, 4180, "sh"),
		testProc(4180, 4170, "codex"),
	})
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	if err := RecordSessionPID(spool, "sess-fresh", ProductCodex, 4200, PIDKindHook); err != nil {
		t.Fatal(err)
	}
	first, err := LoadSessionPID(dir, "sess-fresh")
	if err != nil {
		t.Fatal(err)
	}
	if *calls != 1 || first.PID != 4180 || first.EffectivePIDKind() != PIDKindClient || first.ClientPID != 4180 {
		t.Fatalf("首次解析异常: calls=%d rec=%+v", *calls, first)
	}
	if err := RecordHookSessionPID(spool, "sess-fresh", ProductCodex, 4300); err != nil {
		t.Fatal(err)
	}
	after, err := LoadSessionPID(dir, "sess-fresh")
	if err != nil {
		t.Fatal(err)
	}
	if *calls != 1 {
		t.Fatalf("fresh client 存在时 hook 写入不应枚举，实际 %d", *calls)
	}
	if after.PID != 4180 || after.EffectivePIDKind() != PIDKindClient || after.ClientPID != 4180 || after.HookPID != 4300 {
		t.Fatalf("hook 写入破坏了 fresh client: %+v", after)
	}
	if !after.ObservedAt.Equal(first.ObservedAt) {
		t.Fatalf("hook 写入不应刷新 client observed_at: %v != %v", after.ObservedAt, first.ObservedAt)
	}

	failCalls := fakeProcessEnumeration(t, []platform.Process{
		testProc(4400, 4390, "sh"),
		testProc(4390, 1, "zsh"),
	})
	spoolNeg := filepath.Join(t.TempDir(), "events.jsonl")
	if err := RecordSessionPID(spoolNeg, "sess-neg", ProductCodex, 4200, PIDKindHook); err != nil {
		t.Fatal(err)
	}
	failed, err := LoadSessionPID(filepath.Dir(spoolNeg), "sess-neg")
	if err != nil {
		t.Fatal(err)
	}
	if *failCalls != 1 || failed.LastResolveFailedAt == nil {
		t.Fatalf("负缓存未建立: calls=%d rec=%+v", *failCalls, failed)
	}
	if err := RecordHookSessionPID(spoolNeg, "sess-neg", ProductCodex, 4400); err != nil {
		t.Fatal(err)
	}
	afterNeg, err := LoadSessionPID(filepath.Dir(spoolNeg), "sess-neg")
	if err != nil {
		t.Fatal(err)
	}
	if *failCalls != 1 || afterNeg.HookPID != 4400 || afterNeg.LastResolveFailedAt != nil {
		t.Fatalf("新 hook PID 不应沿用旧负缓存: calls=%d rec=%+v", *failCalls, afterNeg)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := ResolveSessionClientPIDContextFrom(ctx, spoolNeg, "sess-neg", ProductCodex, 4500); err != nil {
		t.Fatal(err)
	}
	if *failCalls != 2 {
		t.Fatalf("新 hook PID 应重新解析一次，实际 %d", *failCalls)
	}
	retried, err := LoadSessionPID(filepath.Dir(spoolNeg), "sess-neg")
	if err != nil {
		t.Fatal(err)
	}
	if retried.LastResolveFailedAt == nil || retried.LastResolveFailedHookPID != 4500 {
		t.Fatalf("负缓存应绑定触发失败的 hook PID: %+v", retried)
	}
	if err := ResolveSessionClientPIDContextFrom(ctx, spoolNeg, "sess-neg", ProductCodex, 4500); err != nil {
		t.Fatal(err)
	}
	if *failCalls != 2 {
		t.Fatalf("同一 hook PID 的负缓存应抑制重复解析，实际 %d", *failCalls)
	}
}

func TestResolveSessionClientPIDReusesFreshClientCache(t *testing.T) {
	calls := fakeProcessEnumeration(t, []platform.Process{
		testProc(4200, 4190, "axivow-agent"),
		testProc(4190, 4180, "sh"),
		testProc(4180, 4170, "codex"),
	})
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	if err := RecordHookSessionPID(spool, "sess-cache", ProductCodex, 4200); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := ResolveSessionClientPIDContextFrom(ctx, spool, "sess-cache", ProductCodex, 4200); err != nil {
		t.Fatal(err)
	}
	if *calls != 1 {
		t.Fatalf("首次解析应枚举一次，实际 %d", *calls)
	}
	for _, pid := range []int{4300, 4400, 4500} {
		// Real hook flow records the new hook PID (O(1)) before resolution;
		// the fresh client cache stays valid for that recorded hook PID.
		if err := RecordHookSessionPID(spool, "sess-cache", ProductCodex, pid); err != nil {
			t.Fatal(err)
		}
		if err := ResolveSessionClientPIDContextFrom(ctx, spool, "sess-cache", ProductCodex, pid); err != nil {
			t.Fatal(err)
		}
	}
	if *calls != 1 {
		t.Fatalf("fresh client 复用不应再枚举，实际 %d", *calls)
	}
	rec, err := LoadSessionPID(dir, "sess-cache")
	if err != nil {
		t.Fatal(err)
	}
	if rec.PID != 4180 || rec.EffectivePIDKind() != PIDKindClient || rec.ClientPID != 4180 {
		t.Fatalf("最终记录异常: %+v", rec)
	}
}

func TestResolveSessionClientPIDExpiredCacheAndProductSwitch(t *testing.T) {
	dir := t.TempDir()
	sessions := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	stale := time.Now().Add(-11 * time.Minute).UTC()
	oldClient, _ := json.Marshal(map[string]any{
		"session_id": "sess-expired", "product": ProductCodex,
		"pid": 4180, "pid_kind": PIDKindClient, "observed_at": stale,
	})
	if err := os.WriteFile(filepath.Join(sessions, sessionFileName("sess-expired")), oldClient, 0o600); err != nil {
		t.Fatal(err)
	}
	calls := fakeProcessEnumeration(t, []platform.Process{
		testProc(4200, 4190, "axivow-agent"),
		testProc(4190, 4180, "sh"),
		testProc(4180, 4170, "codex"),
	})
	spool := filepath.Join(dir, "events.jsonl")
	if err := ResolveSessionClientPIDContextFrom(context.Background(), spool, "sess-expired", ProductCodex, 4200); err != nil {
		t.Fatal(err)
	}
	if *calls != 1 {
		t.Fatalf("过期缓存应重新枚举一次，实际 %d", *calls)
	}
	rec, err := LoadSessionPID(dir, "sess-expired")
	if err != nil {
		t.Fatal(err)
	}
	if rec.PID != 4180 || rec.EffectivePIDKind() != PIDKindClient || time.Since(rec.ObservedAt) > time.Minute {
		t.Fatalf("过期缓存未刷新: %+v", rec)
	}

	// 产品切换：旧 codex client 记录不能用于 claude 解析。
	staleCalls := fakeProcessEnumeration(t, []platform.Process{
		testProc(5200, 5190, "axivow-agent"),
		testProc(5190, 5180, "sh"),
		testProc(5180, 5170, "claude"),
	})
	if err := ResolveSessionClientPIDContextFrom(context.Background(), spool, "sess-expired", ProductClaudeCode, 5200); err != nil {
		t.Fatal(err)
	}
	if *staleCalls != 1 {
		t.Fatalf("产品切换应重新枚举一次，实际 %d", *staleCalls)
	}
	switched, err := LoadSessionPID(dir, "sess-expired")
	if err != nil {
		t.Fatal(err)
	}
	if switched.EffectiveProduct() != ProductClaudeCode || switched.PID != 5180 || switched.EffectivePIDKind() != PIDKindClient {
		t.Fatalf("产品切换后记录异常: %+v", switched)
	}
	if err := RecordHookSessionPID(spool, "sess-expired", ProductCodex, 6000); err != nil {
		t.Fatal(err)
	}
	reset, err := LoadSessionPID(dir, "sess-expired")
	if err != nil {
		t.Fatal(err)
	}
	if reset.EffectiveProduct() != ProductCodex || reset.PID != 6000 ||
		reset.EffectivePIDKind() != PIDKindHook || reset.ClientPID != 0 {
		t.Fatalf("hook 产品切换应清除旧产品 client: %+v", reset)
	}
}

func TestResolveSessionClientPIDRejectsReusedClientPID(t *testing.T) {
	dir := t.TempDir()
	sessions := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	oldStart := time.Now().Add(-30 * time.Minute).UTC()
	reusedStart := time.Now().UTC()
	stale := time.Now().Add(-11 * time.Minute).UTC()
	data, _ := json.Marshal(map[string]any{
		"session_id": "sess-reuse", "product": ProductCodex,
		"pid": 4180, "pid_kind": PIDKindClient, "observed_at": stale,
		"client_pid": 4180, "client_start_time": oldStart,
	})
	if err := os.WriteFile(filepath.Join(sessions, sessionFileName("sess-reuse")), data, 0o600); err != nil {
		t.Fatal(err)
	}
	procs := []platform.Process{
		{PID: 4180, PPID: 1, Name: "codex", Executable: "/usr/local/bin/codex", StartTime: &reusedStart},
		testProc(1, 0, "launchd"),
	}
	calls := fakeProcessEnumeration(t, procs)
	spool := filepath.Join(dir, "events.jsonl")
	if err := ResolveSessionClientPID(spool, "sess-reuse", ProductCodex); err != nil {
		t.Fatal(err)
	}
	if *calls != 1 {
		t.Fatalf("应枚举一次，实际 %d", *calls)
	}
	rec, err := LoadSessionPID(dir, "sess-reuse")
	if err != nil {
		t.Fatal(err)
	}
	if rec.LastResolveFailedAt == nil {
		t.Fatalf("PID 复用应被拒绝并记录失败: %+v", rec)
	}
	if rec.EffectivePIDKind() != PIDKindClient || !rec.ObservedAt.Equal(stale) {
		t.Fatalf("复用的 PID 不应刷新为有效 client: %+v", rec)
	}
}

func TestResolveSessionClientPIDTransientEnumerationErrorRecovers(t *testing.T) {
	calls := 0
	fail := true
	restore := SetSessionProcessEnumeratorForTest(func() ([]platform.Process, error) {
		calls++
		if fail {
			return nil, errors.New("探针不可用")
		}
		return []platform.Process{
			testProc(4200, 4190, "axivow-agent"),
			testProc(4190, 4180, "sh"),
			testProc(4180, 4170, "codex"),
		}, nil
	})
	defer restore()
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	if err := RecordHookSessionPID(spool, "sess-transient", ProductCodex, 4200); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := ResolveSessionClientPIDContextFrom(ctx, spool, "sess-transient", ProductCodex, 4200); err != nil {
		t.Fatal(err)
	}
	failed, err := LoadSessionPID(dir, "sess-transient")
	if err != nil {
		t.Fatal(err)
	}
	if failed.HookPID != 4200 || failed.LastResolveFailedAt != nil {
		t.Fatalf("枚举出错不应写入负缓存: %+v", failed)
	}
	if calls != 1 {
		t.Fatalf("calls = %d，期望 1", calls)
	}
	fail = false
	if err := ResolveSessionClientPIDContextFrom(ctx, spool, "sess-transient", ProductCodex, 4200); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("瞬时失败恢复后应重新枚举，实际 %d 次", calls)
	}
	rec, err := LoadSessionPID(dir, "sess-transient")
	if err != nil {
		t.Fatal(err)
	}
	if rec.ClientPID != 4180 || rec.EffectivePIDKind() != PIDKindClient {
		t.Fatalf("恢复后未解析出客户端: %+v", rec)
	}
}

func TestResolveSessionClientPIDRevalidatesFreshClientForNewClientInstance(t *testing.T) {
	dir := t.TempDir()
	sessions := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	oldObserved := time.Now().Add(-2 * time.Minute).UTC()
	oldStart := time.Now().Add(-10 * time.Minute).UTC()
	newStart := time.Now().UTC()
	data, _ := json.Marshal(map[string]any{
		"session_id": "sess-new-client", "product": ProductCodex,
		"pid": 4180, "pid_kind": PIDKindClient, "observed_at": oldObserved,
		"hook_pid": 4200, "client_pid": 4180, "client_start_time": oldStart,
	})
	if err := os.WriteFile(filepath.Join(sessions, sessionFileName("sess-new-client")), data, 0o600); err != nil {
		t.Fatal(err)
	}
	newHook := 5200
	calls := 0
	restore := SetSessionProcessEnumeratorForTest(func() ([]platform.Process, error) {
		calls++
		return []platform.Process{
			testProc(newHook, 5190, "axivow-agent"),
			testProc(5190, 5180, "sh"),
			{PID: 5180, PPID: 1, Name: "codex", Executable: "/usr/local/bin/codex", StartTime: &newStart},
		}, nil
	})
	defer restore()
	spool := filepath.Join(dir, "events.jsonl")
	if err := ResolveSessionClientPIDContextFrom(context.Background(), spool, "sess-new-client", ProductCodex, newHook); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("新客户端实例应重新解析一次，实际 %d", calls)
	}
	rec, err := LoadSessionPID(dir, "sess-new-client")
	if err != nil {
		t.Fatal(err)
	}
	if rec.ClientPID != 5180 || rec.HookPID != newHook || rec.EffectivePIDKind() != PIDKindClient {
		t.Fatalf("未更新为新客户端实例: %+v", rec)
	}
}

func TestResolveSessionClientPIDRevalidatesUnboundHookPID(t *testing.T) {
	dir := t.TempDir()
	sessions := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	newStart := time.Now().UTC()
	data, _ := json.Marshal(map[string]any{
		"session_id": "sess-unbound-hook", "product": ProductCodex,
		"pid": 4180, "pid_kind": PIDKindClient, "observed_at": time.Now().UTC(),
		"hook_pid": 4200, "client_pid": 4180,
	})
	if err := os.WriteFile(filepath.Join(sessions, sessionFileName("sess-unbound-hook")), data, 0o600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	restore := SetSessionProcessEnumeratorForTest(func() ([]platform.Process, error) {
		calls++
		return []platform.Process{
			testProc(5300, 5290, "axivow-agent"),
			testProc(5290, 5280, "sh"),
			{PID: 5280, PPID: 1, Name: "codex", Executable: "/usr/local/bin/codex", StartTime: &newStart},
		}, nil
	})
	defer restore()
	spool := filepath.Join(dir, "events.jsonl")
	if err := ResolveSessionClientPIDContextFrom(context.Background(), spool, "sess-unbound-hook", ProductCodex, 5300); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("未绑定的新 hook PID 应触发重新解析，实际 %d", calls)
	}
	rec, err := LoadSessionPID(dir, "sess-unbound-hook")
	if err != nil {
		t.Fatal(err)
	}
	if rec.ClientPID != 5280 || rec.HookPID != 5300 {
		t.Fatalf("record = %+v", rec)
	}
}

func TestOldFormatSessionRecordReadableAndCleanable(t *testing.T) {
	dir := t.TempDir()
	sessions := filepath.Join(dir, "sessions")
	if err := os.MkdirAll(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	fresh := time.Now().UTC()
	expired := fresh.Add(-48 * time.Hour)
	write := func(id, kind string, observed time.Time) string {
		data, _ := json.Marshal(map[string]any{
			"session_id": id, "pid": 4242, "pid_kind": kind, "observed_at": observed,
		})
		path := filepath.Join(sessions, sessionFileName(id))
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	hookPath := write("old-hook", PIDKindHook, fresh)
	write("old-client", PIDKindClient, fresh)
	expiredPath := write("old-expired", PIDKindHook, expired)
	if err := os.Chtimes(expiredPath, expired, expired); err != nil {
		t.Fatal(err)
	}
	if rec, err := LoadSessionPID(dir, "old-hook"); err != nil || rec.HookPID != 4242 || rec.ClientPID != 0 {
		t.Fatalf("旧 hook 记录读取异常: %+v err=%v", rec, err)
	}
	if rec, err := LoadSessionPID(dir, "old-client"); err != nil || rec.ClientPID != 4242 || rec.HookPID != 0 {
		t.Fatalf("旧 client 记录读取异常: %+v err=%v", rec, err)
	}
	if got := ListSessionPIDs(dir); len(got) != 3 {
		t.Fatalf("旧格式记录应可列出: %+v", got)
	}
	if got := ListSessionPIDsWindow(dir, fresh, time.Hour, 10); len(got) != 2 {
		t.Fatalf("旧格式窗口读取异常: %+v", got)
	}
	removed, failed := CleanupSessionRecords(dir, fresh, 24*time.Hour, 10)
	if removed != 1 || failed != 0 {
		t.Fatalf("旧格式清理结果 removed=%d failed=%d", removed, failed)
	}
	if _, err := os.Stat(expiredPath); !os.IsNotExist(err) {
		t.Fatalf("过期旧记录未清理: %v", err)
	}
	if _, err := os.Stat(hookPath); err != nil {
		t.Fatalf("新鲜旧记录不应删除: %v", err)
	}
}
