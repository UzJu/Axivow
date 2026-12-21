package openclaw

import (
	"context"
	"testing"
)

// 安装期 CLI 探测失败（状态版本为空）后，插件写入旧版实时网关版本时
// NeedsInstall 必须触发一次重装；Install 采纳该实时版本并写入旧版配置形态，
// 下一轮 ensure 回到稳态而不是循环。
func TestNeedsInstallUnknownVersionAdoptsLegacyBridgeVersion(t *testing.T) {
	f := newSteadyFixture(t, "")
	f.setBridgeVersion("2026.4.15")
	if !NeedsInstall(f.cfg) {
		t.Fatal("实时网关版本不支持 conversation access 时必须重装收敛")
	}
	if *f.versionCalls != 0 {
		t.Fatalf("NeedsInstall 不应执行版本探测，实际 %d 次", *f.versionCalls)
	}
	f.fake.patches = nil
	if err := Install(context.Background(), f.cfg); err != nil {
		t.Fatalf("Install: %v", err)
	}
	state, err := readIntegrationState(f.statePath)
	if err != nil {
		t.Fatal(err)
	}
	if state.OpenClawVersion != "2026.4.15" || !state.OpenClawVersionProbed {
		t.Fatalf("Install 应采纳 bridge 实时版本：%+v", state)
	}
	if len(f.fake.patches) != 1 {
		t.Fatalf("patches = %d, want 1", len(f.fake.patches))
	}
	entry := f.fake.patches[0]["plugins"].(map[string]any)["entries"].(map[string]any)[AxivowPluginID].(map[string]any)
	if _, hasHooks := entry["hooks"]; hasHooks {
		t.Fatalf("旧版网关配置不应写入 hooks.allowConversationAccess: %v", entry)
	}
	// fake CLI 不真正写磁盘；同步模拟真实 patch 后的配置形态。
	f.rewrite(openclawSettings(f.pluginDir, false))
	f.fake.patches = nil
	f.cli.reset()
	*f.versionCalls = 0
	if NeedsInstall(f.cfg) {
		t.Fatal("采纳实时旧版版本后应回到稳态")
	}
	if *f.versionCalls != 0 || len(f.cli.calls) != 0 {
		t.Fatalf("稳态不应调用 CLI：version=%d calls=%v", *f.versionCalls, f.cli.calls)
	}
}

// 已知状态版本与 bridge 实时版本不一致，但 CLI 探测失败时，Install 应采纳
// bridge 中的实时版本（而不是写回空版本导致下一轮继续漂移）。
func TestInstallAdoptsLiveBridgeVersionWhenProbeFails(t *testing.T) {
	f := newSteadyFixture(t, "2026.10.9")
	f.setBridgeVersion("2026.12.5")
	*f.version = ""
	f.fake.patches = nil
	if err := Install(context.Background(), f.cfg); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if *f.versionCalls != 1 {
		t.Fatalf("Install 应尝试 CLI 探测一次，实际 %d 次", *f.versionCalls)
	}
	state, err := readIntegrationState(f.statePath)
	if err != nil {
		t.Fatal(err)
	}
	if state.OpenClawVersion != "2026.12.5" {
		t.Fatalf("探测失败时应采纳 bridge 实时版本，state=%+v", state)
	}
	f.fake.patches = nil
	f.cli.reset()
	*f.versionCalls = 0
	if NeedsInstall(f.cfg) {
		t.Fatal("采纳 bridge 实时版本后应回到稳态")
	}
	if *f.versionCalls != 0 || len(f.cli.calls) != 0 {
		t.Fatalf("稳态不应调用 CLI：version=%d calls=%v", *f.versionCalls, f.cli.calls)
	}
}
