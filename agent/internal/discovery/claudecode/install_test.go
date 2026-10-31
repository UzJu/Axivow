package claudecode

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func TestResolveClaudeBinaryFallsBackToUserLocal(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin", "claude")
	writeFixture(t, bin, "#!/bin/sh\n")
	if err := os.Chmod(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := resolveClaudeBinary(home, func(string) (string, error) { return "", exec.ErrNotFound })
	if err != nil {
		t.Fatalf("resolveClaudeBinary: %v", err)
	}
	if got != bin {
		t.Fatalf("got %q, want %q", got, bin)
	}
}

func TestResolveClaudeBinaryNotFound(t *testing.T) {
	got, err := resolveClaudeBinary(t.TempDir(), func(string) (string, error) { return "", exec.ErrNotFound })
	if !errors.Is(err, exec.ErrNotFound) || got != "" {
		t.Fatalf("got %q err %v, want ErrNotFound", got, err)
	}
}

// TestDiscoveryInstallAsset 验证 CLI 安装资产记录产品、版本与安装路径。
func TestDiscoveryInstallAsset(t *testing.T) {
	home := t.TempDir()
	opts := testOptions(home)
	opts.lookPath = func(name string) (string, error) {
		if name != "claude" {
			return "", exec.ErrNotFound
		}
		return "/opt/claude/bin/claude", nil
	}
	opts.runVersion = func(_ context.Context, path string) ([]byte, error) {
		if path != "/opt/claude/bin/claude" {
			t.Fatalf("版本命令使用了错误路径 %q", path)
		}
		return []byte("2.1.287 (Claude Code)\n"), nil
	}

	snapshot := Discover(context.Background(), opts)
	if !snapshot.Complete {
		t.Fatal("正常安装发现应标记 complete")
	}
	a := findAsset(t, snapshot, inventory.AssetAgent, "claude:cli")
	if a.PermissionState != inventory.PermissionObserved {
		t.Fatalf("permission_state = %s，期望 observed", a.PermissionState)
	}
	if a.ProductVersion != "2.1.287" {
		t.Fatalf("product_version = %q，期望 2.1.287", a.ProductVersion)
	}
	if a.SourcePath != "/opt/claude/bin/claude" {
		t.Fatalf("安装路径 = %q", a.SourcePath)
	}
	if a.AgentProduct != productID {
		t.Fatalf("agent_product = %q", a.AgentProduct)
	}
}

// TestDiscoveryInstallAssetVersionFailure 验证版本读取失败时扫描不完整。
func TestDiscoveryInstallAssetVersionFailure(t *testing.T) {
	home := t.TempDir()
	opts := testOptions(home)
	opts.lookPath = func(string) (string, error) { return "/opt/claude/bin/claude", nil }
	opts.runVersion = func(context.Context, string) ([]byte, error) {
		return nil, context.DeadlineExceeded
	}

	snapshot := Discover(context.Background(), opts)
	if snapshot.Complete {
		t.Fatal("版本读取失败时不应标记 complete")
	}
	a := findAsset(t, snapshot, inventory.AssetAgent, "claude:cli")
	if _, ok := a.Metadata["version_error"]; !ok {
		t.Fatal("应记录 version_error 原因")
	}
}

// TestDiscoveryInstallNotFound 验证 PATH 中没有 claude 时属于成功扫描且没有
// 该资产，不产生 not_found 占位 Agent 资产。
func TestDiscoveryInstallNotFound(t *testing.T) {
	snapshot := Discover(context.Background(), testOptions(t.TempDir()))
	if !snapshot.Complete {
		t.Fatal("PATH 中没有 claude 属于可确认结果，不应使扫描不完整")
	}
	if agents := findAssets(snapshot, inventory.AssetAgent); len(agents) != 0 {
		t.Fatalf("未安装 Claude Code 时不应产生 Agent 资产：%#v", agents)
	}
}

// TestDiscoveryInstallResolveFailure 验证解析可执行文件失败时扫描不完整，
// 但不产生占位 Agent 资产。
func TestDiscoveryInstallResolveFailure(t *testing.T) {
	opts := testOptions(t.TempDir())
	opts.lookPath = func(string) (string, error) { return "", errors.New("permission denied") }
	snapshot := Discover(context.Background(), opts)
	if snapshot.Complete {
		t.Fatal("解析 claude 失败时不应标记 complete")
	}
	if agents := findAssets(snapshot, inventory.AssetAgent); len(agents) != 0 {
		t.Fatalf("检查失败时不应产生 Agent 资产：%#v", agents)
	}
}

// TestDiscoverySurfaceEvidence 验证只有找到实际证据的运行表面才产生资产；
// 没有证据的表面不产生 unsupported 资产，扫描仍保持完整。
func TestDiscoverySurfaceEvidence(t *testing.T) {
	home := t.TempDir()
	evidence := filepath.Join(home, "Applications", "Claude.app")
	if err := os.MkdirAll(evidence, 0o755); err != nil {
		t.Fatal(err)
	}
	opts := testOptions(home)
	opts.surfaceProbes = []surfaceProbe{
		{Surface: "desktop", Patterns: []string{evidence}},
		{Surface: "vs-code", Patterns: []string{filepath.Join(home, "missing-extension")}},
	}

	snapshot := Discover(context.Background(), opts)
	if !snapshot.Complete {
		t.Fatal("没有证据的表面属于成功扫描，不应标记不完整")
	}
	agents := findAssets(snapshot, inventory.AssetAgent)
	if len(agents) != 1 {
		t.Fatalf("Agent 资产数 = %d，期望仅 desktop 一项：%#v", len(agents), agents)
	}
	desktop := findAsset(t, snapshot, inventory.AssetAgent, "claude:desktop")
	if desktop.PermissionState != inventory.PermissionObserved {
		t.Fatalf("desktop permission_state = %s", desktop.PermissionState)
	}
	if desktop.SourcePath != evidence {
		t.Fatalf("desktop 证据路径 = %q", desktop.SourcePath)
	}
	for _, a := range agents {
		if a.SourceKey == "claude:vs-code" {
			t.Fatalf("无证据的 vs-code 不应产生 Agent 资产：%#v", a)
		}
	}
}

// TestDiscoverySurfaceProbeErrorIsIncomplete 验证检查安装证据失败时扫描不完整，
// 且不产生占位资产。
func TestDiscoverySurfaceProbeErrorIsIncomplete(t *testing.T) {
	opts := testOptions(t.TempDir())
	opts.surfaceProbes = []surfaceProbe{{Surface: "desktop", Patterns: []string{filepath.Join(t.TempDir(), "[")}}}
	snapshot := Discover(context.Background(), opts)
	if snapshot.Complete {
		t.Fatal("检查安装证据失败时不应标记 complete")
	}
	if agents := findAssets(snapshot, inventory.AssetAgent); len(agents) != 0 {
		t.Fatalf("检查失败时不应产生 Agent 资产：%#v", agents)
	}
}

// TestParseVersionOutput 验证版本输出解析的常见形式。
func TestParseVersionOutput(t *testing.T) {
	cases := map[string]string{
		"2.1.287 (Claude Code)": "2.1.287",
		"Claude Code v2.1.287":  "2.1.287",
		"unknown":               "unknown",
	}
	for input, want := range cases {
		if got := parseVersionOutput(input); got != want {
			t.Errorf("parseVersionOutput(%q) = %q，期望 %q", input, got, want)
		}
	}
}
