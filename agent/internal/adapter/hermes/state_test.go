package hermes

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestStatePaths(t *testing.T) {
	home := t.TempDir()
	want := filepath.Join(home, ".axivow", IntegrationStateFile)
	if got := DefaultStatePath(home); got != want {
		t.Fatalf("DefaultStatePath = %q，期望 %q", got, want)
	}
	spool := filepath.Join(home, ".axivow", "events.jsonl")
	if got := StatePathForSpool(spool); got != want {
		t.Fatalf("StatePathForSpool = %q，期望 %q", got, want)
	}
	if got := StatePathForSpool(""); got != "" {
		t.Fatalf("空 spool 路径应返回空状态路径，得到 %q", got)
	}
}

func TestStateWriteRecordsInstallFacts(t *testing.T) {
	home := capabilityHome(t, "Hermes Agent v0.20.5 (2026.8.19) · build 1")
	installManagedHooks(t, home)
	path := DefaultStatePath(home)
	if err := WriteIntegrationState(path, home); err != nil {
		t.Fatalf("WriteIntegrationState: %v", err)
	}

	state, err := ReadIntegrationState(path)
	if err != nil {
		t.Fatalf("ReadIntegrationState: %v", err)
	}
	if state.Product != productID || state.Mode != stateModeHooks {
		t.Fatalf("状态基本字段错误: %+v", state)
	}
	if state.InstalledAt == nil || state.InstalledAt.IsZero() {
		t.Fatal("安装应写入 installed_at")
	}
	if state.LastHookEventAt != nil {
		t.Fatalf("尚未收到事件时不应写 last_hook_event_at: %v", state.LastHookEventAt)
	}
	if state.HermesVersion != "0.20.5" {
		t.Fatalf("hermes_version = %q", state.HermesVersion)
	}
	wantHash, err := CommandsHash(ConfigPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if state.CommandsHash != wantHash || wantHash == "" {
		t.Fatalf("commands_hash = %q，期望 %q", state.CommandsHash, wantHash)
	}
	if state.Integrity != HookStateOK {
		t.Fatalf("integrity = %q，期望 ok", state.Integrity)
	}
	if state.Consent != string(ConsentUntrusted) {
		t.Fatalf("consent = %q，期望 untrusted", state.Consent)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("状态文件权限 = %o，期望 600", mode)
	}
}

func TestStateDiscoveryOnlyMode(t *testing.T) {
	home := capabilityHome(t, "Hermes Agent v0.20.5 (2026.8.19) · build 1")
	path := DefaultStatePath(home)
	if err := WriteIntegrationState(path, home); err != nil {
		t.Fatalf("WriteIntegrationState: %v", err)
	}
	state, err := ReadIntegrationState(path)
	if err != nil {
		t.Fatal(err)
	}
	if state.Mode != stateModeDiscoveryOnly {
		t.Fatalf("mode = %q，期望 discovery_only", state.Mode)
	}
	if state.CommandsHash != "" {
		t.Fatalf("未安装时不应写命令指纹: %q", state.CommandsHash)
	}
	if state.Integrity != HookStateMissing {
		t.Fatalf("integrity = %q，期望 missing", state.Integrity)
	}
}

func TestStateRefreshPreservesFacts(t *testing.T) {
	home := capabilityHome(t, "Hermes Agent v0.20.5 (2026.8.19) · build 1")
	installManagedHooks(t, home)
	path := DefaultStatePath(home)
	if err := WriteIntegrationState(path, home); err != nil {
		t.Fatal(err)
	}
	before, err := ReadIntegrationState(path)
	if err != nil {
		t.Fatal(err)
	}

	observed := time.Now().UTC()
	if err := RefreshLastHookEvent(path, observed); err != nil {
		t.Fatalf("RefreshLastHookEvent: %v", err)
	}
	after, err := ReadIntegrationState(path)
	if err != nil {
		t.Fatal(err)
	}
	if after.LastHookEventAt == nil || !after.LastHookEventAt.Equal(observed) {
		t.Fatalf("last_hook_event_at = %v，期望 %v", after.LastHookEventAt, observed)
	}
	if after.InstalledAt == nil || !after.InstalledAt.Equal(*before.InstalledAt) {
		t.Fatal("刷新事件时间不应改动 installed_at")
	}
	if after.CommandsHash != before.CommandsHash || after.Integrity != before.Integrity || after.Consent != before.Consent || after.HermesVersion != before.HermesVersion {
		t.Fatalf("刷新事件时间不应改动其他事实: before=%+v after=%+v", before, after)
	}

	// 更早的时间不得回退已记录的观测时间。
	earlier := observed.Add(-time.Hour)
	if err := RefreshLastHookEvent(path, earlier); err != nil {
		t.Fatal(err)
	}
	again, err := ReadIntegrationState(path)
	if err != nil {
		t.Fatal(err)
	}
	if again.LastHookEventAt == nil || !again.LastHookEventAt.Equal(observed) {
		t.Fatalf("并发刷新不应回退时间: %v", again.LastHookEventAt)
	}
}

func TestStateCorruptDoesNotBlockHook(t *testing.T) {
	home := capabilityHome(t, "Hermes Agent v0.20.5 (2026.8.19) · build 1")
	path := DefaultStatePath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{ not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadIntegrationState(path); err == nil {
		t.Fatal("损坏状态应返回错误供能力探测降级")
	}

	input, err := os.ReadFile(filepath.Join("testdata", "hooks", "pre_tool_call.json"))
	if err != nil {
		t.Fatal(err)
	}
	spool := filepath.Join(home, ".axivow", "events.jsonl")
	if err := HandleHook(strings.NewReader(string(input)), io.Discard, runtime.DefaultObservePolicy(), spool, "inst-test"); err != nil {
		t.Fatalf("状态损坏不得阻断 Hook: %v", err)
	}

	state, err := ReadIntegrationState(path)
	if err != nil {
		t.Fatalf("Hook 执行后应重建可读状态: %v", err)
	}
	if state.LastHookEventAt == nil {
		t.Fatal("重建状态应记录 last_hook_event_at")
	}
	// 重建时未确认的事实保持缺失，不猜测安装时间或指纹。
	if state.InstalledAt != nil || state.CommandsHash != "" {
		t.Fatalf("重建状态不得伪造未知事实: %+v", state)
	}

	// 能力探测对损坏/重建状态只降级事实，不 panic、不返回版本之外的 unknown。
	byName := capabilitiesByName(home)
	if _, ok := byName["hook:runtime"]; !ok {
		t.Fatal("缺少 hook:runtime")
	}
}

func TestStateAtomicWriteLeavesNoTempFiles(t *testing.T) {
	home := capabilityHome(t, "Hermes Agent v0.20.5 (2026.8.19) · build 1")
	path := DefaultStatePath(home)
	if err := WriteIntegrationState(path, home); err != nil {
		t.Fatal(err)
	}
	matches, err := filepath.Glob(filepath.Join(filepath.Dir(path), "."+IntegrationStateFile+"-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 0 {
		t.Fatalf("原子写入后不应残留临时文件：%v", matches)
	}
}
