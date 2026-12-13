package integration

import (
	"path/filepath"
	"testing"
)

// TestCursorInstallMarkerLivesInUserHome 固定安装状态文件的位置约定：无论
// 调用方传入什么 axivow 状态目录（例如自定义 spool 目录），
// cursor-integration.json 必须写在目标用户自己的 ~/.axivow 下。Hook 进程按
// $HOME 解析该标记，per-user helper 与 purge 也写同一位置；如果安装侧跟随
// 自定义 spool/policy 目录，Hook 会把刚安装的集成当成未安装并静默跳过。
func TestCursorInstallMarkerLivesInUserHome(t *testing.T) {
	home := t.TempDir()
	foreignStateDir := filepath.Join(t.TempDir(), "custom-spool")

	paths := NewCursor().Paths(home, foreignStateDir)
	want := filepath.Join(home, ".axivow", "cursor-integration.json")
	if paths.ProductStatePath != want {
		t.Fatalf("ProductStatePath = %q，期望固定为用户 home 下的 %q", paths.ProductStatePath, want)
	}
	if paths.SettingsPath != filepath.Join(home, ".cursor", "hooks.json") {
		t.Fatalf("SettingsPath = %q", paths.SettingsPath)
	}
}

// TestCursorInstallMarkerReadableByHookGate 断言安装写入的标记能被 Hook 门禁
// 在同样的 $HOME 解析规则下读出：安装与 Hook 不得使用两套状态路径。
func TestCursorInstallMarkerReadableByHookGate(t *testing.T) {
	home := t.TempDir()
	foreignStateDir := filepath.Join(t.TempDir(), "custom-spool")

	original := cursorDetectVersion
	cursorDetectVersion = func(string) (string, string) { return "3.22.12", "test" }
	t.Cleanup(func() { cursorDetectVersion = original })

	adapter := NewCursor()
	paths := adapter.Paths(home, foreignStateDir)
	adapter.Configure(CursorSettings{
		Enabled:        true,
		Scope:          "user",
		TimeoutSeconds: 10,
		// Hook 进程按 $HOME 解析出的路径，必须与安装写入的路径一致。
		StatePath:    filepath.Join(home, ".axivow", "cursor-integration.json"),
		EvidencePath: filepath.Join(foreignStateDir, "cursor-runtime.json"),
	})
	opts := InstallOptions{
		Home:             home,
		ExePath:          "/opt/axivow/axivow-agent",
		AxivowConfigPath: filepath.Join(home, ".axivow", "agent.yaml"),
		SettingsPath:     paths.SettingsPath,
		ProductStatePath: paths.ProductStatePath,
	}
	if err := adapter.Install(opts); err != nil {
		t.Fatalf("Install: %v", err)
	}

	allowed, reason := adapter.HookAllowed(HookGateInput{
		Home:      home,
		EventName: "preToolUse",
		SpoolPath: filepath.Join(foreignStateDir, "events.jsonl"),
	})
	if !allowed {
		t.Fatalf("安装后 Hook 门禁应放行，实际被拒绝：%s", reason)
	}
}
