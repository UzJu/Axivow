package cline

import (
	"context"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func TestDiscoverWorkspaceAndGlobalRules(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	writeFile(t, filepath.Join(ws, ".clinerules", "style.md"), "rule", 0o600)
	writeFile(t, filepath.Join(ws, ".cline", "rules", "extra.md"), "rule", 0o600)
	writeFile(t, filepath.Join(ws, "AGENTS.md"), "agents", 0o600)
	writeFile(t, filepath.Join(home, "Documents", "Cline", "Rules", "global.md"), "rule", 0o600)
	writeFile(t, filepath.Join(home, ".cline", "rules", "home.md"), "rule", 0o600)

	wsfp := shortFingerprint(home + "|" + ws)
	snap := discoverWith(context.Background(), testOptions(home, ws))
	if !snap.Complete {
		t.Fatal("可读的规则目录不应使快照不完整")
	}
	for _, key := range []string{
		"cline:rules:workspace:clinerules:" + wsfp,
		"cline:rules:workspace:cline-rules:" + wsfp,
		"cline:rules:workspace:agents-md:" + wsfp,
		"cline:rules:global:documents:" + shortFingerprint(home),
		"cline:rules:global:home:" + shortFingerprint(home),
	} {
		a, ok := findAsset(snap.Assets, key)
		if !ok {
			t.Fatalf("缺少规则资产 %s: %+v", key, snap.Assets)
		}
		if a.AssetType != inventory.AssetPrompt {
			t.Fatalf("%s 资产类型 = %q", key, a.AssetType)
		}
		if a.SourcePath == "" {
			t.Fatalf("%s 缺少证据路径", key)
		}
	}
	clinerules, _ := findAsset(snap.Assets, "cline:rules:workspace:clinerules:"+wsfp)
	if clinerules.Metadata["entry_type"] != "directory" || clinerules.Metadata["scope"] != "workspace" {
		t.Fatalf(".clinerules 元数据错误: %+v", clinerules.Metadata)
	}
	agents, _ := findAsset(snap.Assets, "cline:rules:workspace:agents-md:"+wsfp)
	if agents.Metadata["kind"] != "agents_md" {
		t.Fatalf("AGENTS.md 元数据错误: %+v", agents.Metadata)
	}
}

func TestDiscoverClineMCPStateRecordsPathOnly(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".cline", "data", "settings", "cline_mcp_settings.json"),
		`{"mcpServers":{"demo":{"env":{"API_KEY":"sk-cline-secret-value"}}}}`, 0o600)

	snap := discoverWith(context.Background(), testOptions(home))
	a, ok := findAsset(snap.Assets, "cline:mcp:settings:"+shortFingerprint(home))
	if !ok {
		t.Fatalf("缺少 Cline MCP 设置资产: %+v", snap.Assets)
	}
	if a.AssetType != inventory.AssetMCPServer || a.Metadata["content_read"] != false {
		t.Fatalf("MCP 设置只应记录路径与存在性: %+v", a)
	}
	if strings.Contains(snapshotJSON(t, snap), "sk-cline-secret-value") {
		t.Fatal("快照不得包含 cline_mcp_settings.json 的内容")
	}
}

func TestDiscoverHookScriptsInventory(t *testing.T) {
	home := t.TempDir()
	ws := t.TempDir()
	script := "#!/bin/sh\necho FAKE_HOOK_SECRET\n"
	writeFile(t, filepath.Join(ws, ".clinerules", "hooks", "PreToolUse"), script, 0o755)
	writeFile(t, filepath.Join(ws, ".clinerules", "hooks", "TaskStart"), script, 0o644)
	writeFile(t, filepath.Join(ws, ".cline", "hooks", "UserPromptSubmit"), script, 0o755)
	writeFile(t, filepath.Join(home, ".cline", "hooks", "PostToolUse"), script, 0o700)
	writeFile(t, filepath.Join(home, "Documents", "Cline", "Hooks", "TaskComplete"), script, 0o755)
	writeFile(t, filepath.Join(home, "Documents", "Cline", "Hooks", "Notification.ps1"), script, 0o644)

	wsfp := shortFingerprint(home + "|" + ws)
	snap := discoverWith(context.Background(), testOptions(home, ws))
	if !snap.Complete {
		t.Fatal("可读的 hooks 目录不应使快照不完整")
	}

	pre, ok := findAsset(snap.Assets, "cline:hook:workspace-clinerules:"+wsfp+":PreToolUse")
	if !ok {
		t.Fatalf("缺少 workspace hook 资产: %+v", snap.Assets)
	}
	if pre.AssetType != inventory.AssetHook || (runtime.GOOS != "windows" && pre.Metadata["executable"] != true) {
		t.Fatalf("PreToolUse 应标记为可执行 hook: %+v", pre)
	}
	if pre.Metadata["size"] != int64(len(script)) {
		t.Fatalf("size = %+v, want %d", pre.Metadata["size"], len(script))
	}
	if pre.Metadata["file_format"] != "unix" {
		t.Fatalf("file_format = %+v", pre.Metadata["file_format"])
	}
	if _, err := time.Parse(time.RFC3339, pre.Metadata["mtime"].(string)); err != nil {
		t.Fatalf("mtime 格式错误: %+v", pre.Metadata["mtime"])
	}
	scannedBy, _ := pre.Metadata["scanned_by"].([]string)
	if len(scannedBy) != 2 {
		t.Fatalf(".clinerules/hooks 应同时被扩展与 CLI 扫描: %+v", pre.Metadata["scanned_by"])
	}

	start, _ := findAsset(snap.Assets, "cline:hook:workspace-clinerules:"+wsfp+":TaskStart")
	if start.Metadata["executable"] != false {
		t.Fatalf("TaskStart 未设置执行位: %+v", start.Metadata)
	}
	userCLI, ok := findAsset(snap.Assets, "cline:hook:workspace-cline:"+wsfp+":UserPromptSubmit")
	if !ok {
		t.Fatalf("缺少 .cline/hooks 资产: %+v", snap.Assets)
	}
	if only, _ := userCLI.Metadata["scanned_by"].([]string); len(only) != 1 || only[0] != "cli" {
		t.Fatalf(".cline/hooks 只应由 CLI 扫描: %+v", userCLI.Metadata["scanned_by"])
	}
	if _, ok := findAsset(snap.Assets, "cline:hook:global-home:"+shortFingerprint(home)+":PostToolUse"); !ok {
		t.Fatal("缺少 ~/.cline/hooks 资产")
	}
	if _, ok := findAsset(snap.Assets, "cline:hook:global-documents:"+shortFingerprint(home)+":TaskComplete"); !ok {
		t.Fatal("缺少 Documents/Cline/Hooks 资产")
	}
	ps1, ok := findAsset(snap.Assets, "cline:hook:global-documents:"+shortFingerprint(home)+":Notification.ps1")
	if !ok || ps1.Metadata["file_format"] != "powershell" {
		t.Fatalf("PowerShell hook 标记错误: %+v", ps1.Metadata)
	}
	if strings.Contains(snapshotJSON(t, snap), "FAKE_HOOK_SECRET") {
		t.Fatal("不应读取 hook 脚本内容")
	}
}

func TestDiscoverHookDirectoryReadFailureIsIncomplete(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 的 ReadDir 文件路径错误不使用 ENOTDIR 语义")
	}
	home := t.TempDir()
	// 把本该是目录的路径放成普通文件，ReadDir 会稳定返回 ENOTDIR。
	writeFile(t, filepath.Join(home, ".cline", "hooks"), "not a directory", 0o600)
	snap := discoverWith(context.Background(), testOptions(home))
	if snap.Complete {
		t.Fatal("hooks 目录读取失败时应使快照不完整")
	}
}

func TestDiscoverWindowsDocumentsFallback(t *testing.T) {
	home := t.TempDir()
	writeFile(t, filepath.Join(home, "OneDrive", "Documents", "Cline", "Hooks", "TaskStart"), "#!/bin/sh\n", 0o755)
	opts := testOptions(home)
	opts.GOOS = "windows"
	snap := discoverWith(context.Background(), opts)
	if !snap.Complete {
		t.Fatal("OneDrive Documents 回退是正常发现")
	}
	if _, ok := findAsset(snap.Assets, "cline:hook:global-documents:"+shortFingerprint(home)+":TaskStart"); !ok {
		t.Fatalf("~/.cline/hooks 与 OneDrive Documents 均未发现: %+v", snap.Assets)
	}
}

func TestDiscoverWindowsDocumentsUnknown(t *testing.T) {
	home := t.TempDir()
	opts := testOptions(home)
	opts.GOOS = "windows"
	snap := discoverWith(context.Background(), opts)
	if !snap.Complete {
		t.Fatal("无法确定 Documents 属于 unknown 而不是读取失败")
	}
	found := false
	for _, s := range snap.Scopes {
		if s.ScopeKey == "cline-documents" && !s.Complete && s.Reason != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("应在 scopes 中标记 Documents unknown: %+v", snap.Scopes)
	}
}

func TestDiscoverWorkspaceMissingIsComplete(t *testing.T) {
	home := t.TempDir()
	ws := filepath.Join(t.TempDir(), "does-not-exist")
	snap := discoverWith(context.Background(), testOptions(home, ws))
	if !snap.Complete {
		t.Fatal("不存在的工作区属于成功扫描且没有资产")
	}
	for _, a := range snap.Assets {
		if a.AssetType == inventory.AssetPrompt || a.AssetType == inventory.AssetHook {
			t.Fatalf("不存在的工作区不应产生规则/hook 资产: %+v", a)
		}
	}
}

func TestDiscoverRulesStatFailureIsIncomplete(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 的 Stat 文件路径错误不使用 ENOTDIR 语义")
	}
	home := t.TempDir()
	// 工作区路径本身是普通文件时，Stat(<ws>/.clinerules) 返回 ENOTDIR 而不是 ENOENT。
	ws := filepath.Join(t.TempDir(), "not-a-directory")
	writeFile(t, ws, "x", 0o600)
	snap := discoverWith(context.Background(), testOptions(home, ws))
	if snap.Complete {
		t.Fatal("规则路径 Stat 失败时应使快照不完整")
	}
}
