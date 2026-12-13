package cline

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// TestDetectCliVersion 断言从 PATH 中的 cline 可执行文件解析出版本。
func TestDetectCliVersion(t *testing.T) {
	dir := t.TempDir()
	body := []byte("#!/bin/sh\necho 3.0.76\n")
	script := filepath.Join(dir, "cline")
	if goruntime.GOOS == "windows" {
		// npm 全局安装的 CLI 在 Windows 上是 .cmd shim。
		body = []byte("@echo off\r\necho 3.0.76\r\n")
		script = filepath.Join(dir, "cline.cmd")
	}
	if err := os.WriteFile(script, body, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	version, reason := DetectCliVersion()
	if version != "3.0.76" || reason != "" {
		t.Fatalf("DetectCliVersion = %q, %q", version, reason)
	}
}

// TestDetectCliVersionMissing 断言未安装时返回空版本与原因，不猜测。
func TestDetectCliVersionMissing(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if version, reason := DetectCliVersion(); version != "" || reason == "" {
		t.Fatalf("缺少 cline 时必须返回空版本与原因，实际 %q, %q", version, reason)
	}
}

// TestCLICapabilities 断言 CLI 3.0.76 安装托管脚本后，CLI 表面与实测事件为
// supported，未在真实 CLI 触发的事件保持 pending_review。
func TestCLICapabilities(t *testing.T) {
	caps := capabilitiesFor("", "", hooksSwitch{enabled: true, known: true}, true, runtimeState{}, false,
		cliEvidence{version: "3.0.76", installed: true})
	byKey := map[string]adapter.Capability{}
	for _, capability := range caps {
		byKey[capability.Surface+"/"+capability.Name] = capability
	}
	surface := byKey["cli/hook:surface:cli"]
	if surface.State != adapter.CapabilitySupported || len(surface.Actions) != 1 || surface.Actions[0] != "observe" {
		t.Fatalf("hook:surface:cli = %+v", surface)
	}
	start := byKey["cli/hook:TaskStart"]
	if start.State != adapter.CapabilitySupported {
		t.Fatalf("CLI TaskStart 应为 supported: %+v", start)
	}
	pre := byKey["cli/hook:PreToolUse"]
	if pre.State != adapter.CapabilitySupported || strings.Join(pre.Actions, ",") != "observe,block" {
		t.Fatalf("CLI PreToolUse 应声明 observe+block: %+v", pre)
	}
	cancel := byKey["cli/hook:TaskCancel"]
	if cancel.State != adapter.CapabilityPendingReview {
		t.Fatalf("CLI TaskCancel 未实测，应保持 pending_review: %+v", cancel)
	}
	if strings.Contains(cancel.Reason, "supported") {
		t.Fatalf("reason 不得声称 supported: %q", cancel.Reason)
	}
	// 3.0.76 实测：脚本被发现，但 SIGINT/--timeout/TUI Escape 三条取消路径
	// 都不执行 TaskCancel 脚本；原因必须如实表述为客户端派发缺口。
	if !strings.Contains(cancel.Reason, "客户端派发缺口") {
		t.Fatalf("TaskCancel reason 应说明客户端派发缺口: %q", cancel.Reason)
	}
	if len(cancel.Actions) != 0 {
		t.Fatalf("未验证事件不得声明 actions: %+v", cancel)
	}
}

// TestCLICapabilitiesNotInstalled 断言 CLI 版本可用但未安装脚本时表面保持
// pending_review，不得把“支持 hooks”当成“已采集”。
func TestCLICapabilitiesNotInstalled(t *testing.T) {
	caps := capabilitiesFor("", "", hooksSwitch{enabled: true, known: true}, true, runtimeState{}, false,
		cliEvidence{version: "3.0.76", installed: false})
	for _, capability := range caps {
		if capability.Surface == "cli" && capability.Name == "hook:surface:cli" {
			if capability.State != adapter.CapabilityPendingReview {
				t.Fatalf("未安装脚本时 hook:surface:cli 应为 pending_review: %+v", capability)
			}
			return
		}
	}
	t.Fatal("缺少 hook:surface:cli 能力")
}

// TestInstallHooksTargetDirs 断言 TargetDirs 同时写入多个目录，manifest 记录
// 全部脚本，卸载按 manifest 清理两个目录。
func TestInstallHooksTargetDirs(t *testing.T) {
	home := fakeClineHome(t, "4.1.26", nil)
	stateDir := filepath.Join(t.TempDir(), "state")
	dirA := filepath.Join(home, ".cline", "hooks")
	dirB := filepath.Join(home, "Documents", "Cline", "Hooks")
	err := InstallHooks(home, stateDir, testExe, testConfig, ManagedHookEvents(), "global", nil,
		InstallOptions{TargetDirs: []string{dirA, dirB}})
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := ReadManifest(ManifestPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest.Entries) != len(ManagedHookEvents())*2 {
		t.Fatalf("manifest 条目数 = %d，期望 %d", len(manifest.Entries), len(ManagedHookEvents())*2)
	}
	hookFile := hookFileName("PreToolUse", goruntime.GOOS)
	for _, dir := range []string{dirA, dirB} {
		if _, err := os.Stat(filepath.Join(dir, hookFile)); err != nil {
			t.Fatalf("%s 缺少 %s 脚本: %v", dir, hookFile, err)
		}
	}
	if err := UninstallHooks(home, stateDir); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{dirA, dirB} {
		if _, err := os.Stat(filepath.Join(dir, hookFile)); !os.IsNotExist(err) {
			t.Fatalf("%s 卸载后仍保留脚本: %v", dir, err)
		}
	}
}
