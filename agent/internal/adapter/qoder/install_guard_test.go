package qoder

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSettingsHasForeignContent(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		foreign bool
	}{
		{name: "缺失文件", body: "", foreign: false},
		{name: "空对象", body: "{}\n", foreign: false},
		{name: "用户主题", body: `{"theme":"dark"}`, foreign: true},
		{name: "用户 hook 事件", body: `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"user.sh"}]}]}}`, foreign: true},
		{name: "Axivow 未管理事件", body: `{"hooks":{"UnknownEvent":[]}}`, foreign: true},
		{name: "空用户组", body: `{"hooks":{"Stop":[]}}`, foreign: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			if tc.body != "" {
				if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			foreign, _ := SettingsHasForeignContent(path, International)
			if foreign != tc.foreign {
				t.Fatalf("foreign = %v，期望 %v", foreign, tc.foreign)
			}
		})
	}
}

func TestSettingsHasForeignContentAxivowOnlyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := InstallHooks(path, International, "/opt/axivow-agent", "/etc/axivow/agent.yaml", HookTimeouts{}); err != nil {
		t.Fatal(err)
	}
	if foreign, _ := SettingsHasForeignContent(path, International); foreign {
		t.Fatal("只含 Axivow 自有 hook 的文件不应被判定为外来内容")
	}
}

func TestSettingsHasForeignContentCorruptFileIsForeign(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte("{ broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	foreign, reason := SettingsHasForeignContent(path, International)
	if !foreign || reason == "" {
		t.Fatalf("损坏文件应视为外来内容并给出原因，得到 foreign=%v reason=%q", foreign, reason)
	}
}

func TestResolveInHomeFindsWindowsNPMShim(t *testing.T) {
	home := t.TempDir()
	shim := filepath.Join(home, "AppData", "Roaming", "npm", "qoder.cmd")
	if err := os.MkdirAll(filepath.Dir(shim), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shim, []byte("@echo off\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path, reason := resolveInHomeForOS(home, International, "windows")
	if path != shim {
		t.Fatalf("path = %q reason = %q，期望 %q", path, reason, shim)
	}
}

func TestResolveInHomeRejectsNonExecutableOnUnix(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin", "qoder")
	if err := os.MkdirAll(filepath.Dir(bin), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if path, _ := resolveInHomeForOS(home, International, "linux"); path != "" {
		t.Fatalf("无执行位的文件不应被当作 CLI：%q", path)
	}
}
