package integration

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	qoderadapter "github.com/UzJu/Axivow/agent/internal/adapter/qoder"
)

// 产品不存在时安装器不得创建 Hook；旧版本留下的自有文件要在下一次安装时清掉，
// 否则它们会被发现层当成产品证据，在控制台形成“无安装证据”的产品卡片。

func TestClineInstallSkipsAbsentProduct(t *testing.T) {
	home := t.TempDir()
	a := NewCline()
	paths := a.Paths(home, filepath.Join(home, ".axivow"))
	err := a.Install(InstallOptions{
		Home:             home,
		ExePath:          "/opt/axivow/axivow-agent",
		AxivowConfigPath: "/etc/axivow/agent.yaml",
		SettingsPath:     paths.SettingsPath,
		ProductStatePath: paths.ProductStatePath,
		InstallScope:     "global",
	})
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if got := a.LastInstallOutcome(); got.Status != InstallStatusSkipped || got.Reason == "" {
		t.Fatalf("outcome = %+v，期望 skipped 且带原因", got)
	}
	if _, err := os.Stat(paths.SettingsPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("未安装产品不应创建 Hook 目录：%v", err)
	}
	if _, err := os.Stat(paths.ProductStatePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("未安装产品不应写清单：%v", err)
	}
}

func TestClineInstallRemovesOwnedHooksWhenProductGone(t *testing.T) {
	home := clineTestHome(t)
	extDir := filepath.Join(home, ".vscode", "extensions", "saoudrizwan.claude-dev-4.1.26")
	if err := os.MkdirAll(extDir, 0o700); err != nil {
		t.Fatal(err)
	}
	a := NewCline()
	paths := a.Paths(home, filepath.Join(home, ".axivow"))
	opts := InstallOptions{
		Home:             home,
		ExePath:          "/opt/axivow/axivow-agent",
		AxivowConfigPath: "/etc/axivow/agent.yaml",
		SettingsPath:     paths.SettingsPath,
		ProductStatePath: paths.ProductStatePath,
		InstallScope:     "global",
	}
	if err := a.Install(opts); err != nil {
		t.Fatalf("首次 Install: %v", err)
	}
	if entries, err := os.ReadDir(paths.SettingsPath); err != nil || len(entries) == 0 {
		t.Fatalf("首次安装应写入 Hook：%v", err)
	}
	if err := os.RemoveAll(extDir); err != nil {
		t.Fatal(err)
	}
	if err := a.Install(opts); err != nil {
		t.Fatalf("再次 Install: %v", err)
	}
	if got := a.LastInstallOutcome(); got.Status != InstallStatusSkipped || !strings.Contains(got.Reason, "removed Axivow-owned hooks") {
		t.Fatalf("产品已移除时应 skipped 且说明已清理，得到 %+v", got)
	}
	if entries, err := os.ReadDir(paths.SettingsPath); err == nil && len(entries) != 0 {
		t.Fatalf("产品移除后应清理自有 Hook，仍剩 %d 个文件", len(entries))
	}
	if _, err := os.Stat(paths.ProductStatePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("产品移除后应清理清单：%v", err)
	}
}

func TestQoderInstallSkipsAbsentProduct(t *testing.T) {
	home := t.TempDir()
	settings := filepath.Join(home, ".qoder", "settings.json")
	state := filepath.Join(home, ".qoder", "qoder-integration.json")
	a := NewQoder()
	err := a.Install(InstallOptions{
		Home:               home,
		ExePath:            "/opt/axivow/axivow-agent",
		AxivowConfigPath:   "/etc/axivow/agent.yaml",
		SettingsPath:       settings,
		ProductStatePath:   state,
		HookTimeoutSeconds: 10,
	})
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if got := a.LastInstallOutcome(); got.Status != InstallStatusSkipped || got.Reason == "" {
		t.Fatalf("outcome = %+v，期望 skipped 且带原因", got)
	}
	if _, err := os.Stat(settings); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("未安装产品不应创建 settings.json：%v", err)
	}
	if _, err := os.Stat(filepath.Dir(settings)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("未安装产品不应创建配置目录：%v", err)
	}
}

func TestQoderInstallRemovesOwnedHooksForAbsentProduct(t *testing.T) {
	home := t.TempDir()
	settings := filepath.Join(home, ".qoder", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	// 模拟旧版本 Axivow 为未安装产品写下的 settings.json。
	if err := qoderadapter.InstallHooks(settings, qoderadapter.International, "/opt/axivow/axivow-agent", "/etc/axivow/agent.yaml", qoderadapter.HookTimeouts{}); err != nil {
		t.Fatal(err)
	}
	a := NewQoder()
	state := filepath.Join(home, ".qoder", "qoder-integration.json")
	if err := a.Install(InstallOptions{
		Home:               home,
		ExePath:            "/opt/axivow/axivow-agent",
		AxivowConfigPath:   "/etc/axivow/agent.yaml",
		SettingsPath:       settings,
		ProductStatePath:   state,
		HookTimeoutSeconds: 10,
	}); err != nil {
		t.Fatalf("Install: %v", err)
	}
	if got := a.LastInstallOutcome(); got.Status != InstallStatusSkipped || !strings.Contains(got.Reason, "removed Axivow-owned hooks") {
		t.Fatalf("产品不存在时应 skipped 且说明已清理，得到 %+v", got)
	}
	data, err := os.ReadFile(settings)
	if err != nil {
		t.Fatalf("用户 settings.json 不应被删除：%v", err)
	}
	if strings.Contains(string(data), "--managed-by") {
		t.Fatalf("旧版自有 hook 应被清理：\n%s", data)
	}
}
