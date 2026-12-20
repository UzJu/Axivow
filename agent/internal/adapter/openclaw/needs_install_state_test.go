package openclaw

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestNeedsInstallStateDrift(t *testing.T) {
	t.Run("missing state", func(t *testing.T) {
		f := newSteadyFixture(t, "2026.10.9")
		if err := os.Remove(f.statePath); err != nil {
			t.Fatal(err)
		}
		if !NeedsInstall(f.cfg) {
			t.Fatal("状态缺失时必须重新安装")
		}
	})
	t.Run("corrupt state", func(t *testing.T) {
		f := newSteadyFixture(t, "2026.10.9")
		if err := os.WriteFile(f.statePath, []byte("{broken"), 0o600); err != nil {
			t.Fatal(err)
		}
		if !NeedsInstall(f.cfg) {
			t.Fatal("状态损坏时必须重新安装")
		}
	})
	t.Run("installing mode", func(t *testing.T) {
		f := newSteadyFixture(t, "2026.10.9")
		f.updateState(func(s *integrationState) { s.Mode = "installing" })
		if !NeedsInstall(f.cfg) {
			t.Fatal("mode=installing 时必须重新安装")
		}
	})
	t.Run("empty config hash", func(t *testing.T) {
		f := newSteadyFixture(t, "2026.10.9")
		f.updateState(func(s *integrationState) { s.ConfigHash = "" })
		if !NeedsInstall(f.cfg) {
			t.Fatal("缺少配置哈希时必须重新安装")
		}
	})
	t.Run("plugin version drift", func(t *testing.T) {
		f := newSteadyFixture(t, "2026.10.9")
		f.updateState(func(s *integrationState) { s.PluginVersion = "0.0.0-old" })
		if !NeedsInstall(f.cfg) {
			t.Fatal("插件版本变化时必须重新安装")
		}
	})
	t.Run("state version drift", func(t *testing.T) {
		f := newSteadyFixture(t, "2026.10.9")
		f.updateState(func(s *integrationState) { s.OpenClawVersion = "2026.4.15" })
		if !NeedsInstall(f.cfg) {
			t.Fatal("状态记录的 OpenClaw 版本与受管配置不一致时必须重新安装")
		}
	})
	t.Run("missing binary identity", func(t *testing.T) {
		f := newSteadyFixture(t, "2026.10.9")
		f.updateState(func(s *integrationState) { s.OpenClawBinaryID = "" })
		if !NeedsInstall(f.cfg) {
			t.Fatal("缺少 CLI 文件身份时必须重新安装以刷新状态")
		}
		if *f.versionCalls != 0 {
			t.Fatalf("NeedsInstall 不应执行版本探测，实际 %d 次", *f.versionCalls)
		}
	})
}

func TestNeedsInstallVersionDriftAndLegacy(t *testing.T) {
	t.Run("gateway binary upgraded", func(t *testing.T) {
		f := newSteadyFixture(t, "2026.10.9")
		f.replaceBinary("2026.12.5")
		if !NeedsInstall(f.cfg) {
			t.Fatal("OpenClaw CLI 二进制变化时必须重新安装并探测版本")
		}
		if *f.versionCalls != 0 {
			t.Fatalf("NeedsInstall 不应执行版本探测，实际 %d 次", *f.versionCalls)
		}
	})
	t.Run("binary replaced same version", func(t *testing.T) {
		f := newSteadyFixture(t, "2026.10.9")
		f.replaceBinary("2026.10.9")
		if !NeedsInstall(f.cfg) {
			t.Fatal("CLI 文件身份变化时必须重新安装")
		}
		if err := Install(context.Background(), f.cfg); err != nil {
			t.Fatalf("Install: %v", err)
		}
		if *f.versionCalls != 1 {
			t.Fatalf("重装应探测一次版本，实际 %d 次", *f.versionCalls)
		}
		*f.versionCalls = 0
		f.cli.reset()
		if NeedsInstall(f.cfg) {
			t.Fatal("刷新状态后应回到稳态")
		}
		if *f.versionCalls != 0 || len(f.cli.calls) != 0 {
			t.Fatalf("稳态不应再调用 CLI：version=%d calls=%v", *f.versionCalls, f.cli.calls)
		}
	})
	t.Run("legacy steady", func(t *testing.T) {
		f := newSteadyFixture(t, "2026.4.15")
		if NeedsInstall(f.cfg) {
			t.Fatal("旧版稳态下不应重新安装")
		}
		f.replaceBinary("2026.10.9")
		if !NeedsInstall(f.cfg) {
			t.Fatal("旧版升级后必须重新安装以写入 allowConversationAccess")
		}
	})
	t.Run("legacy with unexpected hooks", func(t *testing.T) {
		f := newSteadyFixture(t, "2026.4.15")
		settings := openclawSettings(f.pluginDir, false)
		entry := settings["plugins"].(map[string]any)["entries"].(map[string]any)[AxivowPluginID].(map[string]any)
		entry["hooks"] = map[string]any{"allowConversationAccess": true}
		f.rewrite(settings)
		if !NeedsInstall(f.cfg) {
			t.Fatal("旧版出现不应存在的 hooks 配置时必须重新安装")
		}
	})
}

func TestNeedsInstallBinaryReplacementSameMetadata(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 文件身份不包含 dev/ino，仅校验路径、大小、mtime 与权限位")
	}
	f := newSteadyFixture(t, "2026.10.9")
	fixed := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(f.binPath, fixed, fixed); err != nil {
		t.Fatal(err)
	}
	f.reinstall()
	oldInfo, err := os.Stat(f.binPath)
	if err != nil {
		t.Fatal(err)
	}
	oldData, err := os.ReadFile(f.binPath)
	if err != nil {
		t.Fatal(err)
	}
	oldID := openClawBinaryIdentity(f.binPath)
	replacement := filepath.Join(filepath.Dir(f.binPath), "openclaw-cli-replacement")
	if err := os.WriteFile(replacement, bytes.Repeat([]byte{'x'}, len(oldData)), oldInfo.Mode().Perm()); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(replacement, oldInfo.Mode().Perm()); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(replacement, fixed, fixed); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, f.binPath); err != nil {
		t.Fatal(err)
	}
	newInfo, err := os.Stat(f.binPath)
	if err != nil {
		t.Fatal(err)
	}
	if newInfo.Size() != oldInfo.Size() || !newInfo.ModTime().Equal(oldInfo.ModTime()) ||
		newInfo.Mode().Perm() != oldInfo.Mode().Perm() {
		t.Fatalf("替换文件应保持相同可移植元数据：old=%v new=%v", oldInfo.Mode(), newInfo.Mode())
	}
	if openClawBinaryIdentity(f.binPath) == oldID {
		t.Fatal("Unix 二进制身份应包含 dev/ino 以识别同路径替换")
	}
	if !NeedsInstall(f.cfg) {
		t.Fatal("同路径同大小同 mtime 的 CLI 替换必须触发重新安装")
	}
	if *f.versionCalls != 0 {
		t.Fatalf("NeedsInstall 不应执行版本探测，实际 %d 次", *f.versionCalls)
	}
}

func TestNeedsInstallBridgeGatewayVersionDrift(t *testing.T) {
	for _, version := range []string{"2026.12.5", "2026.4.15"} {
		t.Run("plugin refreshed "+version, func(t *testing.T) {
			f := newSteadyFixture(t, "2026.10.9")
			f.setBridgeVersion(version)
			if !NeedsInstall(f.cfg) {
				t.Fatal("bridge.json 的实时网关版本与状态不一致时必须重新安装")
			}
			if *f.versionCalls != 0 || len(f.cli.calls) != 0 {
				t.Fatalf("NeedsInstall 应保持只读且不探测版本：version=%d calls=%v", *f.versionCalls, f.cli.calls)
			}
		})
	}
	t.Run("bridge version cleared", func(t *testing.T) {
		f := newSteadyFixture(t, "2026.10.9")
		f.setBridgeVersion("")
		if !NeedsInstall(f.cfg) {
			t.Fatal("已知状态版本时 bridge.json 版本为空必须重新安装")
		}
	})
	t.Run("plugin refresh converges after reinstall", func(t *testing.T) {
		f := newSteadyFixture(t, "2026.10.9")
		f.setBridgeVersion("2026.12.5")
		*f.version = "2026.12.5"
		f.reinstall()
		state, err := readIntegrationState(f.statePath)
		if err != nil {
			t.Fatal(err)
		}
		if state.OpenClawVersion != "2026.12.5" {
			t.Fatalf("重装后状态版本 = %q，期望 2026.12.5", state.OpenClawVersion)
		}
		if NeedsInstall(f.cfg) {
			t.Fatal("重装后应回到稳态")
		}
		f.setBridgeVersion("2026.12.5")
		if NeedsInstall(f.cfg) {
			t.Fatal("插件写入相同实时版本后仍应保持稳态")
		}
		if *f.versionCalls != 0 || len(f.cli.calls) != 0 {
			t.Fatalf("稳态不应调用 CLI：version=%d calls=%v", *f.versionCalls, f.cli.calls)
		}
	})
}

func TestNeedsInstallUnknownVersionConverges(t *testing.T) {
	t.Run("probe failure steady state", func(t *testing.T) {
		f := newSteadyFixture(t, "")
		if NeedsInstall(f.cfg) {
			t.Fatal("版本探测失败写入的已知但版本未知状态应保持稳态，不得无限重装")
		}
		state, err := readIntegrationState(f.statePath)
		if err != nil {
			t.Fatal(err)
		}
		if !state.OpenClawVersionProbed || state.OpenClawVersion != "" {
			t.Fatalf("状态应记录已探测且版本未知：%+v", state)
		}
		if *f.versionCalls != 0 || len(f.cli.calls) != 0 {
			t.Fatalf("NeedsInstall 不应调用 CLI：version=%d calls=%v", *f.versionCalls, f.cli.calls)
		}
	})
	t.Run("plugin refresh after unknown version does not loop", func(t *testing.T) {
		f := newSteadyFixture(t, "")
		f.setBridgeVersion("2026.10.9")
		if NeedsInstall(f.cfg) {
			t.Fatal("已知但版本未知时插件刷新 bridge.json 不应触发重装循环")
		}
		if *f.versionCalls != 0 {
			t.Fatalf("NeedsInstall 不应执行版本探测，实际 %d 次", *f.versionCalls)
		}
	})
	t.Run("unknown version still repairs config drift", func(t *testing.T) {
		f := newSteadyFixture(t, "")
		f.rewrite(openclawSettings(f.pluginDir, false))
		if !NeedsInstall(f.cfg) {
			t.Fatal("已知但版本未知状态仍应修复受管配置漂移")
		}
	})
	t.Run("legacy state missing probe marker refreshes once", func(t *testing.T) {
		f := newSteadyFixture(t, "2026.10.9")
		f.updateState(func(s *integrationState) { s.OpenClawVersionProbed = false })
		if !NeedsInstall(f.cfg) {
			t.Fatal("旧状态缺少版本探测标记时必须重新安装一次")
		}
		if *f.versionCalls != 0 {
			t.Fatalf("NeedsInstall 不应执行版本探测，实际 %d 次", *f.versionCalls)
		}
		f.reinstall()
		state, err := readIntegrationState(f.statePath)
		if err != nil {
			t.Fatal(err)
		}
		if !state.OpenClawVersionProbed || state.OpenClawVersion != "2026.10.9" {
			t.Fatalf("刷新后状态版本语义错误：%+v", state)
		}
		if NeedsInstall(f.cfg) {
			t.Fatal("刷新后应回到稳态")
		}
	})
	t.Run("unknown version repaired after binary upgrade", func(t *testing.T) {
		f := newSteadyFixture(t, "")
		f.replaceBinary("2026.12.5")
		if !NeedsInstall(f.cfg) {
			t.Fatal("二进制身份变化时必须重新安装以重新探测版本")
		}
		if err := Install(context.Background(), f.cfg); err != nil {
			t.Fatalf("Install: %v", err)
		}
		if *f.versionCalls != 1 {
			t.Fatalf("重装应探测一次版本，实际 %d 次", *f.versionCalls)
		}
		state, err := readIntegrationState(f.statePath)
		if err != nil {
			t.Fatal(err)
		}
		if state.OpenClawVersion != "2026.12.5" {
			t.Fatalf("升级重装后状态版本 = %q，期望 2026.12.5", state.OpenClawVersion)
		}
		f.cli.reset()
		if NeedsInstall(f.cfg) {
			t.Fatal("升级重装后应回到稳态")
		}
	})
}

func TestNeedsInstallConservativeFallback(t *testing.T) {
	t.Run("missing cli", func(t *testing.T) {
		f := newSteadyFixture(t, "2026.10.9")
		findOpenClawBinary = func(string) (string, string) { return "", "not found" }
		if !NeedsInstall(f.cfg) {
			t.Fatal("CLI 不可解析时必须回退完整 Install")
		}
	})
	t.Run("config unreadable", func(t *testing.T) {
		f := newSteadyFixture(t, "2026.10.9")
		if err := os.WriteFile(f.settingsPath, []byte("{not json"), 0o600); err != nil {
			t.Fatal(err)
		}
		f.refreshHash()
		// 非严格 JSON 会回退到只读 CLI；fakeCLI 不支持该查询，必须保守返回 true。
		if !NeedsInstall(f.cfg) {
			t.Fatal("配置无法解析时必须回退完整 Install")
		}
	})
	t.Run("empty paths", func(t *testing.T) {
		if !NeedsInstall(InstallConfig{Home: t.TempDir()}) {
			t.Fatal("缺少 ProductStatePath 时必须回退完整 Install")
		}
	})
}
