package hermes

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	hermesadapter "github.com/UzJu/Axivow/agent/internal/adapter/hermes"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// 用于验证发现结果绝不会把凭证或提示原文带入快照的合成哨兵值。
const (
	secretAPIKey = "sk-hermes-sentinel-api-key-123"
	secretEnv    = "HERMES_SENTINEL_ENV_VALUE"
	secretAuth   = "hermes-sentinel-auth-token"
	secretPrompt = "hermes-sentinel-cron-prompt"
	secretSoul   = "hermes-sentinel-soul-content"
)

func TestDiscoverHermesAssets(t *testing.T) {
	home := t.TempDir()
	hermesHome := testHermesHome(home)

	writeTestFile(t, filepath.Join(hermesHome, "skills", "demo", "SKILL.md"), "# Demo skill\n")
	writeTestFile(t, filepath.Join(hermesHome, "optional-skills", "opt", "SKILL.md"), "# Optional skill\n")
	writeTestFile(t, filepath.Join(hermesHome, "plugins", "demo", "plugin.yaml"),
		"name: demo-plugin\nversion: 1.2.3\napi_key: "+secretAPIKey+"\n")
	writeTestFile(t, filepath.Join(hermesHome, "hooks", "audit", "HOOK.yaml"),
		"name: audit-hook\nversion: 0.0.1\n")
	writeTestFile(t, filepath.Join(hermesHome, "cron", "jobs.json"), `{
  "jobs": [
    {"id": "job-1", "name": "daily", "enabled": true,
     "schedule": {"kind": "cron", "expr": "0 9 * * *"},
     "prompt": "`+secretPrompt+`"}
  ],
  "updated_at": "2026-10-31T00:00:00Z"
}`)
	writeTestFile(t, filepath.Join(hermesHome, "config.yaml"),
		"mcp_servers:\n  filesystem:\n    command: npx\n    api_key: "+secretAPIKey+"\n  time:\n    command: uvx\napi_key: "+secretAPIKey+"\n")
	// 以下文件都属于禁止读取的敏感来源，只用于断言发现结果不含其内容。
	writeTestFile(t, filepath.Join(hermesHome, "auth.json"), `{"token":"`+secretAuth+`"}`)
	writeTestFile(t, filepath.Join(hermesHome, ".env"), "SECRET="+secretEnv+"\n")
	writeTestFile(t, filepath.Join(hermesHome, "SOUL.md"), "# soul\n"+secretSoul+"\n")

	snap := Discover(context.Background(), noBinaryOptions(home))
	if !snap.Complete {
		t.Fatal("完整目录的扫描应标记 complete")
	}
	if snap.SourceScope != "hermes" {
		t.Fatalf("SourceScope = %q", snap.SourceScope)
	}
	if snap.ScanID == "" || snap.ObservedAt.IsZero() {
		t.Fatalf("快照元数据缺失: %+v", snap)
	}

	skill := findAssetByName(t, snap, inventory.AssetSkill, "demo")
	if skill.SourcePath != filepath.Join(hermesHome, "skills", "demo", "SKILL.md") {
		t.Fatalf("skill SourcePath = %q", skill.SourcePath)
	}
	if skill.SourceScope != scopedScope("hermes-user-skills", home) {
		t.Fatalf("skill SourceScope = %q", skill.SourceScope)
	}
	assertHermesProductFields(t, skill)

	optional := findAssetByName(t, snap, inventory.AssetSkill, "opt")
	if optional.SourceScope != scopedScope("hermes-optional-skills", home) {
		t.Fatalf("optional skill SourceScope = %q", optional.SourceScope)
	}
	if optionalFlag, ok := optional.Metadata["optional"].(bool); !ok || !optionalFlag {
		t.Fatalf("optional skill metadata = %+v", optional.Metadata)
	}

	plugin := findAssetByName(t, snap, inventory.AssetPlugin, "demo-plugin")
	if plugin.SourcePath != filepath.Join(hermesHome, "plugins", "demo", "plugin.yaml") {
		t.Fatalf("plugin SourcePath = %q", plugin.SourcePath)
	}
	if plugin.Version != "1.2.3" {
		t.Fatalf("plugin Version = %q", plugin.Version)
	}
	assertHermesProductFields(t, plugin)

	hook := findAssetByName(t, snap, inventory.AssetHook, "audit-hook")
	if hook.SourcePath != filepath.Join(hermesHome, "hooks", "audit", "HOOK.yaml") {
		t.Fatalf("hook SourcePath = %q", hook.SourcePath)
	}
	assertHermesProductFields(t, hook)

	cronJob := findAssetByName(t, snap, inventory.AssetPrompt, "daily")
	if cronJob.SourcePath != filepath.Join(hermesHome, "cron", "jobs.json") {
		t.Fatalf("cron SourcePath = %q", cronJob.SourcePath)
	}
	if cronJob.Metadata["job_id"] != "job-1" || cronJob.Metadata["schedule_kind"] != "cron" {
		t.Fatalf("cron metadata = %+v", cronJob.Metadata)
	}

	for _, name := range []string{"filesystem", "time"} {
		server := findAssetByName(t, snap, inventory.AssetMCPServer, name)
		if server.SourcePath != filepath.Join(hermesHome, "config.yaml") {
			t.Fatalf("mcp %s SourcePath = %q", name, server.SourcePath)
		}
		assertHermesProductFields(t, server)
	}

	assertNoSecrets(t, snap)
}

func TestDiscoverMCPWrapperFormHasNoGhostAsset(t *testing.T) {
	home := t.TempDir()
	writeTestFile(t, filepath.Join(testHermesHome(home), "config.yaml"),
		"mcp_servers:\n  mcpServers:\n    filesystem:\n      command: npx\n    time:\n      command: uvx\n")

	snap := Discover(context.Background(), noBinaryOptions(home))
	if !snap.Complete {
		t.Fatal("包装形态的 mcpServers 应完整扫描")
	}
	findAssetByName(t, snap, inventory.AssetMCPServer, "filesystem")
	findAssetByName(t, snap, inventory.AssetMCPServer, "time")

	count := 0
	for _, a := range snap.Assets {
		if a.AssetType != inventory.AssetMCPServer {
			continue
		}
		count++
		if name, _ := a.Metadata["name"].(string); name == "mcpServers" {
			t.Fatal("包装键 mcpServers 不应被当作 MCP server 资产")
		}
	}
	if count != 2 {
		t.Fatalf("包装形态应产出 2 个 MCP 资产，实际 %d 个: %+v", count, snap.Assets)
	}
}

func TestDiscoverMarksIncompleteOnMalformedConfig(t *testing.T) {
	home := t.TempDir()
	writeTestFile(t, filepath.Join(testHermesHome(home), "config.yaml"), "mcp_servers: [\n")

	snap := Discover(context.Background(), noBinaryOptions(home))
	if snap.Complete {
		t.Fatal("损坏的 config.yaml 不应被标记为 complete")
	}
	broken := findAssetByKey(t, snap, inventory.AssetMCPServer, "hermes:mcp-config")
	if broken.PermissionState != inventory.PermissionUnsupported {
		t.Fatalf("损坏配置的状态 = %q", broken.PermissionState)
	}
	if broken.Metadata["reason"] == nil {
		t.Fatal("损坏配置应附带原因")
	}
	assertNoSecrets(t, snap)
}

func TestDiscoverEmptyHomeComplete(t *testing.T) {
	home := t.TempDir()
	snap := Discover(context.Background(), noBinaryOptions(home))
	if !snap.Complete {
		t.Fatal("无 Hermes 目录应属于成功的空扫描")
	}
	if len(snap.Assets) != 0 {
		t.Fatalf("空 home 不应产生资产: %+v", snap.Assets)
	}
}

// noBinaryOptions 让既有测试不依赖宿主机是否安装 Hermes；注入的 lookPath 是
// 权威来源，找不到即视为没有可执行文件。
func noBinaryOptions(home string) Options {
	return Options{
		Home: home,
		lookPath: func(string) (string, error) {
			return "", exec.ErrNotFound
		},
	}
}

// TestDiscoverReportsCLIInstallEvidence 验证有可执行文件与本地版本时产出 1 个
// CLI 安装表面，并写入 ProductVersion 与安装元数据。
func TestDiscoverReportsCLIInstallEvidence(t *testing.T) {
	home := t.TempDir()
	opts := Options{
		Home: home,
		lookPath: func(name string) (string, error) {
			if name != "hermes" {
				t.Fatalf("探测了意外的命令 %q", name)
			}
			return "/fake/bin/hermes", nil
		},
		detectVersion: func(repoDir string) (string, string) {
			if want := filepath.Join(testHermesHome(home), "hermes-agent"); repoDir != want {
				t.Fatalf("版本来源 = %q，应为本地安装目录 %q", repoDir, want)
			}
			return "0.20.5", ""
		},
	}
	snap := Discover(context.Background(), opts)
	if !snap.Complete {
		t.Fatal("版本探测成功时快照应完整")
	}
	install := findAssetByKey(t, snap, inventory.AssetAgent, "hermes:install:cli")
	if install.ProductVersion != "0.20.5" {
		t.Fatalf("ProductVersion = %q", install.ProductVersion)
	}
	if install.SourcePath != "/fake/bin/hermes" {
		t.Fatalf("SourcePath = %q", install.SourcePath)
	}
	if install.Metadata["surface"] != "cli" || install.Metadata["install_path"] != "/fake/bin/hermes" {
		t.Fatalf("安装元数据 = %+v", install.Metadata)
	}
	assertHermesProductFields(t, install)
}

// TestDiscoverVersionFailureKeepsInstallAsset 验证版本探测失败仍保留安装资产，
// 写入 version_error，并让来源标记不完整。
func TestDiscoverVersionFailureKeepsInstallAsset(t *testing.T) {
	opts := Options{
		Home: t.TempDir(),
		lookPath: func(string) (string, error) {
			return "/fake/bin/hermes", nil
		},
		detectVersion: func(string) (string, string) {
			return "", "本地 git describe 失败"
		},
	}
	snap := Discover(context.Background(), opts)
	if snap.Complete {
		t.Fatal("版本探测失败必须使来源不完整")
	}
	install := findAssetByKey(t, snap, inventory.AssetAgent, "hermes:install:cli")
	if install.ProductVersion != "" {
		t.Fatalf("失败时不得猜测版本: %q", install.ProductVersion)
	}
	if reason, _ := install.Metadata["version_error"].(string); reason == "" {
		t.Fatalf("version_error 不能为空: %+v", install.Metadata)
	}
}

// TestDiscoverWithoutCLIDoesNotReportInstall 明确语义：只有 ~/.hermes 配置目录、
// 没有可执行文件也没有 hermes-agent 安装目录时，不产出 AssetAgent。
func TestDiscoverWithoutCLIDoesNotReportInstall(t *testing.T) {
	home := t.TempDir()
	writeTestFile(t, filepath.Join(testHermesHome(home), "config.yaml"),
		"mcp_servers:\n  filesystem:\n    command: npx\n")

	snap := Discover(context.Background(), noBinaryOptions(home))
	if !snap.Complete {
		t.Fatal("无 CLI 但配置可读应属于成功的空安装发现")
	}
	for _, a := range snap.Assets {
		if a.AssetType == inventory.AssetAgent {
			t.Fatalf("没有可执行文件时不得产出安装资产: %+v", a)
		}
	}
	findAssetByName(t, snap, inventory.AssetMCPServer, "filesystem")
}

// TestDiscoverReadsLocalGitDescribe 使用真实本地 git 仓库验证版本来自
// git describe --tags --always，而不是执行 hermes --version。
func TestDiscoverReadsLocalGitDescribe(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("测试机没有 git")
	}
	home := t.TempDir()
	repo := filepath.Join(testHermesHome(home), "hermes-agent")
	writeTestFile(t, filepath.Join(repo, "README.md"), "hermes\n")
	runGit(t, repo, "init", "-q")
	runGit(t, repo, "-c", "user.email=test@example.com", "-c", "user.name=test", "add", "README.md")
	runGit(t, repo, "-c", "user.email=test@example.com", "-c", "user.name=test", "commit", "-q", "-m", "init")
	runGit(t, repo, "tag", "v0.22.5")

	// lookPath 返回一个无法执行的包装脚本：版本必须来自本地 git，而不是执行它。
	bin := filepath.Join(home, "bin", "hermes")
	writeTestFile(t, bin, "#!/bin/sh\nexit 127\n")
	snap := Discover(context.Background(), Options{
		Home: home,
		lookPath: func(string) (string, error) {
			return bin, nil
		},
	})
	if !snap.Complete {
		t.Fatalf("本地 git describe 成功时应完整: %+v", snap)
	}
	install := findAssetByKey(t, snap, inventory.AssetAgent, "hermes:install:cli")
	if install.ProductVersion != "0.22.5" {
		t.Fatalf("ProductVersion = %q，期望 git describe 的 v0.22.5", install.ProductVersion)
	}
	if install.Metadata["repo_path"] != repo {
		t.Fatalf("repo_path = %+v，期望 %q", install.Metadata["repo_path"], repo)
	}
}

// TestDiscoverRepoCheckoutWithoutBinaryIsInstallEvidence 验证只有 git checkout
// 安装目录、没有可执行文件时仍记录 CLI 安装表面。
func TestDiscoverRepoCheckoutWithoutBinaryIsInstallEvidence(t *testing.T) {
	home := t.TempDir()
	repo := filepath.Join(testHermesHome(home), "hermes-agent")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	snap := Discover(context.Background(), Options{
		Home:     home,
		lookPath: func(string) (string, error) { return "", exec.ErrNotFound },
		detectVersion: func(repoDir string) (string, string) {
			if repoDir != repo {
				t.Fatalf("版本来源 = %q，期望 %q", repoDir, repo)
			}
			return "0.22.5", ""
		},
	})
	if !snap.Complete {
		t.Fatal("本地安装目录提供版本时应完整")
	}
	install := findAssetByKey(t, snap, inventory.AssetAgent, "hermes:install:cli")
	if install.SourcePath != repo || install.Metadata["install_path"] != repo {
		t.Fatalf("安装路径 = %q / %+v", install.SourcePath, install.Metadata)
	}
	if install.ProductVersion != "0.22.5" {
		t.Fatalf("ProductVersion = %q", install.ProductVersion)
	}
}

// TestLocalInstallVersionFallbacks 验证 git 不可用时的本地版本回退顺序。
func TestLocalInstallVersionFallbacks(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{
			name:  "version_info",
			files: map[string]string{"version_info": "0.23.1\n"},
			want:  "0.23.1",
		},
		{
			name: "install-stamp",
			files: map[string]string{
				"install-stamp.json": `{"baseVersion":"0.22.5","displayVersion":"0.22.5","source":"git"}`,
			},
			want: "0.22.5",
		},
		{
			name:  "pyproject",
			files: map[string]string{"pyproject.toml": "[project]\nname = \"hermes-agent\"\nversion = \"0.22.7\"\n"},
			want:  "0.22.7",
		},
		{
			name:  "hermes_cli __version__",
			files: map[string]string{"hermes_cli/__init__.py": "__version__ = \"0.21.9\"\n"},
			want:  "0.21.9",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := t.TempDir()
			for name, content := range tc.files {
				writeTestFile(t, filepath.Join(repo, name), content)
			}
			version, reason := hermesadapter.LocalVersionAt(repo)
			if version != tc.want {
				t.Fatalf("version = %q（%s），期望 %q", version, reason, tc.want)
			}
		})
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func testHermesHome(home string) string {
	return hermesadapter.HermesHome(home)
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func findAssetByName(t *testing.T, snap inventory.Snapshot, assetType inventory.AssetType, name string) inventory.Asset {
	t.Helper()
	for _, a := range snap.Assets {
		if a.AssetType != assetType {
			continue
		}
		if got, _ := a.Metadata["name"].(string); got == name {
			return a
		}
	}
	t.Fatalf("未找到 %s 资产 %q，现有资产: %+v", assetType, name, snap.Assets)
	return inventory.Asset{}
}

func findAssetByKey(t *testing.T, snap inventory.Snapshot, assetType inventory.AssetType, key string) inventory.Asset {
	t.Helper()
	for _, a := range snap.Assets {
		if a.AssetType == assetType && a.SourceKey == key {
			return a
		}
	}
	t.Fatalf("未找到 %s 资产 %q，现有资产: %+v", assetType, key, snap.Assets)
	return inventory.Asset{}
}

func assertHermesProductFields(t *testing.T, a inventory.Asset) {
	t.Helper()
	if a.AgentProduct != "hermes" {
		t.Fatalf("%s AgentProduct = %q", a.AssetType, a.AgentProduct)
	}
	if a.AdapterVersion != "0.1.0" {
		t.Fatalf("%s AdapterVersion = %q", a.AssetType, a.AdapterVersion)
	}
	if a.PermissionState != inventory.PermissionObserved {
		t.Fatalf("%s PermissionState = %q", a.AssetType, a.PermissionState)
	}
	if a.AssetID == "" || len(a.AssetID) != 32 {
		t.Fatalf("%s AssetID = %q，应为 32 位十六进制", a.AssetType, a.AssetID)
	}
}

func assertNoSecrets(t *testing.T, snap inventory.Snapshot) {
	t.Helper()
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{secretAPIKey, secretEnv, secretAuth, secretPrompt, secretSoul} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("快照泄漏了敏感值 %q", secret)
		}
	}
}
