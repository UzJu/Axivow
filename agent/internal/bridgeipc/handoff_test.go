package bridgeipc

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/judgebridge"
	"github.com/UzJu/Axivow/agent/internal/modsbridge"
)

func testState(modsCap, judgeCap string) State {
	return State{
		Version:     1,
		ModsBridge:  &modsbridge.State{URL: "http://127.0.0.1:4111/v1/mods", Capability: modsCap},
		JudgeBridge: &judgebridge.State{URL: "http://127.0.0.1:4112", Capability: judgeCap},
	}
}

func TestWriteReadHandoffIs0600AndChowned(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	if err := Write(root, home, testState("mods-cap", "judge-cap")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	path := Path(root, home)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 && runtime.GOOS != "windows" {
		t.Fatalf("handoff 权限 = %o，期望 600", info.Mode().Perm())
	}
	dirInfo, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	if dirInfo.Mode().Perm() != 0o755 && runtime.GOOS != "windows" {
		t.Fatalf("handoff 目录权限 = %o，期望 755", dirInfo.Mode().Perm())
	}
	state, err := Read(root, home)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if state.ModsBridge == nil || state.ModsBridge.Capability != "mods-cap" {
		t.Fatalf("mods 状态错误: %+v", state.ModsBridge)
	}
	if state.JudgeBridge == nil || state.JudgeBridge.Capability != "judge-cap" {
		t.Fatalf("judge 状态错误: %+v", state.JudgeBridge)
	}
}

func TestSyncOnceWritesHomeFiles(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	if err := Write(root, home, testState("mods-cap", "judge-cap")); err != nil {
		t.Fatal(err)
	}
	ok, err := SyncOnceFrom(root, home)
	if err != nil {
		t.Fatalf("SyncOnceFrom: %v", err)
	}
	if !ok {
		t.Fatal("handoff 存在时应同步")
	}
	modsPath := filepath.Join(home, ".axivow", "mods-bridge.json")
	modsState, err := modsbridge.LoadState(modsPath)
	if err != nil {
		t.Fatalf("读取 mods-bridge.json: %v", err)
	}
	if modsState.Capability != "mods-cap" {
		t.Fatalf("mods capability = %q", modsState.Capability)
	}
	info, err := os.Stat(modsPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 && runtime.GOOS != "windows" {
		t.Fatalf("mods-bridge.json 权限 = %o，期望 600", info.Mode().Perm())
	}
	judgePath := judgebridge.StatePath(home)
	judgeState, err := judgebridge.LoadState(judgePath)
	if err != nil {
		t.Fatalf("读取 judge-bridge.json: %v", err)
	}
	if judgeState.Capability != "judge-cap" {
		t.Fatalf("judge capability = %q", judgeState.Capability)
	}
}

func TestSyncOnceMissingHandoffTouchesNothing(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	ok, err := SyncOnceFrom(root, home)
	if err != nil {
		t.Fatalf("SyncOnceFrom: %v", err)
	}
	if ok {
		t.Fatal("handoff 不存在时不应报告已同步")
	}
	if _, err := os.Stat(filepath.Join(home, ".axivow")); !os.IsNotExist(err) {
		t.Fatalf("handoff 缺失时不应创建用户目录，err=%v", err)
	}
}

func TestSyncOnceUpdatesRotatedCapability(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	if err := Write(root, home, testState("old-cap", "judge-cap")); err != nil {
		t.Fatal(err)
	}
	if _, err := SyncOnceFrom(root, home); err != nil {
		t.Fatal(err)
	}
	if err := Write(root, home, testState("new-cap", "judge-cap")); err != nil {
		t.Fatal(err)
	}
	if _, err := SyncOnceFrom(root, home); err != nil {
		t.Fatal(err)
	}
	modsState, err := modsbridge.LoadState(filepath.Join(home, ".axivow", "mods-bridge.json"))
	if err != nil {
		t.Fatal(err)
	}
	if modsState.Capability != "new-cap" {
		t.Fatalf("capability 未更新: %q", modsState.Capability)
	}
}

func TestWriteHomeFilesPreservesAbsentSection(t *testing.T) {
	home := t.TempDir()
	if err := WriteHomeFiles(home, testState("mods-cap", "judge-cap")); err != nil {
		t.Fatal(err)
	}
	// 后续 handoff 只带 Mods：judge-bridge.json 必须保留。
	if err := WriteHomeFiles(home, State{Version: 1, ModsBridge: &modsbridge.State{URL: "http://127.0.0.1:4111/v1/mods", Capability: "mods-cap"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := judgebridge.LoadState(judgebridge.StatePath(home)); err != nil {
		t.Fatalf("judge-bridge.json 不应被删除: %v", err)
	}
}
