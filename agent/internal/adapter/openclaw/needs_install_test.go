package openclaw

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNeedsInstallSteadyStateIsReadOnly(t *testing.T) {
	f := newSteadyFixture(t, "2026.10.9")
	if NeedsInstall(f.cfg) {
		t.Fatal("稳态下 NeedsInstall 应为 false")
	}
	if len(f.cli.calls) != 0 {
		t.Fatalf("稳态校验不应启动写操作或额外 CLI：%v", f.cli.calls)
	}
	if *f.versionCalls != 0 {
		t.Fatalf("稳态校验不应执行版本探测，实际 %d 次", *f.versionCalls)
	}
	if f.cli.sawWrite() {
		t.Fatalf("稳态校验调用了写操作：%v", f.cli.calls)
	}
	// 配置、插件文件内容与修改时间都应保持不变。
	settingsInfo, err := os.Stat(f.settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	indexInfo, err := os.Stat(filepath.Join(f.pluginDir, "index.js"))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	if NeedsInstall(f.cfg) {
		t.Fatal("第二次稳态校验应为 false")
	}
	afterSettings, _ := os.Stat(f.settingsPath)
	afterIndex, _ := os.Stat(filepath.Join(f.pluginDir, "index.js"))
	if !afterSettings.ModTime().Equal(settingsInfo.ModTime()) || !afterIndex.ModTime().Equal(indexInfo.ModTime()) {
		t.Fatal("NeedsInstall 修改了文件")
	}
	if len(f.cli.calls) != 0 || *f.versionCalls != 0 {
		t.Fatalf("NeedsInstall 不应调用任何 CLI 或版本探测：calls=%v version=%d", f.cli.calls, *f.versionCalls)
	}
}

func TestNeedsInstallConfigDrift(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"missing entry", func(s map[string]any) {
			delete(s["plugins"].(map[string]any)["entries"].(map[string]any), AxivowPluginID)
		}},
		{"entry disabled", func(s map[string]any) {
			entry := s["plugins"].(map[string]any)["entries"].(map[string]any)[AxivowPluginID].(map[string]any)
			entry["enabled"] = false
		}},
		{"missing allow", func(s map[string]any) {
			s["plugins"].(map[string]any)["allow"] = []any{"other"}
		}},
		{"missing load path", func(s map[string]any) {
			load := s["plugins"].(map[string]any)["load"].(map[string]any)
			load["paths"] = []any{"/old/plugins"}
		}},
		{"missing conversation access", func(s map[string]any) {
			entry := s["plugins"].(map[string]any)["entries"].(map[string]any)[AxivowPluginID].(map[string]any)
			delete(entry, "hooks")
		}},
		{"plugins disabled", func(s map[string]any) {
			s["plugins"].(map[string]any)["enabled"] = false
		}},
		{"unexpected entry key", func(s map[string]any) {
			entry := s["plugins"].(map[string]any)["entries"].(map[string]any)[AxivowPluginID].(map[string]any)
			entry["extra"] = true
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newSteadyFixture(t, "2026.10.9")
			settings := openclawSettings(f.pluginDir, true)
			tc.mutate(settings)
			f.rewrite(settings)
			if !NeedsInstall(f.cfg) {
				t.Fatal("配置缺受管项时应返回 true")
			}
		})
	}
}

func TestNeedsInstallConfigHashDrift(t *testing.T) {
	f := newSteadyFixture(t, "2026.10.9")
	data, err := os.ReadFile(f.settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.settingsPath, append(data, []byte("\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	if !NeedsInstall(f.cfg) {
		t.Fatal("配置文件哈希变化时必须重新安装")
	}
}

func TestNeedsInstallOptionAndBridgeDrift(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*InstallConfig)
	}{
		{"timeout", func(c *InstallConfig) { c.HookTimeoutSeconds = 8 }},
		{"inflight", func(c *InstallConfig) { c.MaxObserveInflight = 10 }},
		{"exe path", func(c *InstallConfig) { c.ExePath = "/other/axivow-agent" }},
		{"config path", func(c *InstallConfig) { c.AxivowConfigPath = "/other/agent.yaml" }},
		{"helper state path", func(c *InstallConfig) { c.HelperStatePath = "/other/helper.json" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newSteadyFixture(t, "2026.10.9")
			changed := f.cfg
			tc.mutate(&changed)
			if !NeedsInstall(changed) {
				t.Fatal("选项变化时必须重新安装")
			}
		})
	}

	t.Run("bridge timeout tampered", func(t *testing.T) {
		f := newSteadyFixture(t, "2026.10.9")
		writeBridgeFile(f.pluginDir, f.cfg, "2026.10.9", 6000, 9)
		if !NeedsInstall(f.cfg) {
			t.Fatal("bridge.json 参数与选项不一致时必须重新安装")
		}
	})
	t.Run("bridge agent binary tampered", func(t *testing.T) {
		f := newSteadyFixture(t, "2026.10.9")
		changed := f.cfg
		changed.ExePath = "/tampered/agent"
		writeBridgeFile(f.pluginDir, changed, "2026.10.9", 7000, 9)
		if !NeedsInstall(f.cfg) {
			t.Fatal("bridge.json 的 agent 路径不一致时必须重新安装")
		}
	})
	t.Run("bridge malformed", func(t *testing.T) {
		f := newSteadyFixture(t, "2026.10.9")
		if err := os.WriteFile(filepath.Join(f.pluginDir, "bridge.json"), []byte("{bad"), 0o600); err != nil {
			t.Fatal(err)
		}
		if !NeedsInstall(f.cfg) {
			t.Fatal("bridge.json 损坏时必须重新安装")
		}
	})
}

func TestNeedsInstallPluginTampering(t *testing.T) {
	t.Run("missing file", func(t *testing.T) {
		f := newSteadyFixture(t, "2026.10.9")
		if err := os.Remove(filepath.Join(f.pluginDir, "index.js")); err != nil {
			t.Fatal(err)
		}
		if !NeedsInstall(f.cfg) {
			t.Fatal("插件文件缺失时必须重新安装")
		}
	})
	t.Run("modified file", func(t *testing.T) {
		f := newSteadyFixture(t, "2026.10.9")
		path := filepath.Join(f.pluginDir, "index.js")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(data, []byte("\n// tampered\n")...), 0o600); err != nil {
			t.Fatal(err)
		}
		if !NeedsInstall(f.cfg) {
			t.Fatal("插件文件被修改时必须重新安装")
		}
	})
	t.Run("extra file", func(t *testing.T) {
		f := newSteadyFixture(t, "2026.10.9")
		if err := os.WriteFile(filepath.Join(f.pluginDir, "extra.js"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if !NeedsInstall(f.cfg) {
			t.Fatal("受管目录出现额外文件时必须重新安装")
		}
	})
	t.Run("missing plugin dir", func(t *testing.T) {
		f := newSteadyFixture(t, "2026.10.9")
		if err := os.RemoveAll(f.pluginDir); err != nil {
			t.Fatal(err)
		}
		if !NeedsInstall(f.cfg) {
			t.Fatal("插件目录缺失时必须重新安装")
		}
	})
}

func TestNeedsInstallDoesNotRepairByWriting(t *testing.T) {
	f := newSteadyFixture(t, "2026.10.9")
	if err := os.Remove(filepath.Join(f.pluginDir, "index.js")); err != nil {
		t.Fatal(err)
	}
	if !NeedsInstall(f.cfg) {
		t.Fatal("插件缺失时应返回 true")
	}
	if _, err := os.Stat(filepath.Join(f.pluginDir, "index.js")); !os.IsNotExist(err) {
		t.Fatal("NeedsInstall 不应自行写回插件文件")
	}
	if f.cli.sawWrite() {
		t.Fatalf("NeedsInstall 不应调用写操作：%v", f.cli.calls)
	}
}
