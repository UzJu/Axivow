package openclaw

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// TestDiscoverEnumeratesSkillsFromCLI 验证 `openclaw skills list --json` 是清单
// 权威来源：bundled/custodian/plugin 与本地 SKILL.md 都会成为 Skill 资产，
// 且与 config entry、目录证据按名称合并而不是重复上报。
func TestDiscoverEnumeratesSkillsFromCLI(t *testing.T) {
	opts := fixtureOptions(t, newConfigFixture(t).cfg)
	opts.RunSkills = func(context.Context, string, string) ([]byte, error) {
		return []byte(`{
			"workspaceDir": "/home/spike/.openclaw/workspace",
			"managedSkillsDir": "/home/spike/.openclaw/skills",
			"skills": [
				{"name":"summarizer","description":"Summarize text.","eligible":true,"disabled":false,"modelVisible":true,"userInvocable":true,"commandVisible":true,"source":"openclaw-extra","bundled":false,"homepage":"https://example.com/docs?token=ignore"},
				{"name":"add-model-provider","description":"Add a provider.","eligible":true,"disabled":false,"modelVisible":true,"userInvocable":true,"commandVisible":true,"source":"openclaw-custodian","bundled":true},
				{"name":"1password","description":"Read secrets.","eligible":false,"disabled":false,"modelVisible":false,"userInvocable":true,"commandVisible":false,"source":"openclaw-bundled","bundled":true,"homepage":"https://developer.1password.com/docs/cli/","missing":{"bins":["op"],"anyBins":[],"env":[],"config":[],"os":[]}},
				{"name":"reviewer","description":"Review code.","eligible":true,"disabled":false,"source":"openclaw-extra","bundled":false}
			]
		}`), nil
	}

	snap := Discover(context.Background(), opts)
	if !snap.Complete {
		t.Fatalf("清单读取成功时应完整: %+v", snap)
	}

	summarizer := assetByKey(snap, "openclaw:skill:summarizer")
	if summarizer == nil {
		t.Fatalf("缺少 summarizer: %v", assetKeys(snap))
	}
	if summarizer.Metadata["name"] != "summarizer" || summarizer.Metadata["eligible"] != true {
		t.Fatalf("summarizer 元数据 = %+v", summarizer.Metadata)
	}
	if summarizer.Metadata["description"] != "Summarize text." {
		t.Fatalf("description = %v", summarizer.Metadata["description"])
	}
	if summarizer.Metadata["enabled"] != true {
		t.Fatalf("config entry 的启用状态应合并到清单资产: %+v", summarizer.Metadata)
	}

	password := assetByKey(snap, "openclaw:skill:1password")
	if password == nil || password.Metadata["eligible"] != false {
		t.Fatalf("1password = %+v", password)
	}
	if bins, _ := password.Metadata["missing_bins"].([]string); len(bins) != 1 || bins[0] != "op" {
		t.Fatalf("missing_bins = %v", password.Metadata["missing_bins"])
	}
	if host := password.Metadata["homepage_host"]; host != "https://developer.1password.com" {
		t.Fatalf("homepage_host = %v，应只保留 scheme+host", host)
	}

	reviewer := assetByKey(snap, "openclaw:skill:reviewer")
	if reviewer == nil {
		t.Fatal("缺少 reviewer")
	}
	if reviewer.SourcePath == "" || !strings.HasSuffix(reviewer.SourcePath, filepath.Join("reviewer", "SKILL.md")) {
		t.Fatalf("reviewer 应合并本地 SKILL.md 路径: %+v", reviewer)
	}
	reviewers := 0
	for _, a := range snap.Assets {
		if a.Metadata["name"] == "reviewer" {
			reviewers++
		}
	}
	if reviewers != 1 {
		t.Fatalf("reviewer 资产数 = %d，期望按名称合并为 1", reviewers)
	}

	// 清单之外的本地目录仍作为独立证据保留（extraDirs 根的 SKILL.md）。
	if countType(snap, inventory.AssetSkill) != 5 {
		t.Fatalf("skill 资产数 = %d，期望 5: %v", countType(snap, inventory.AssetSkill), assetKeys(snap))
	}
}

// TestDiscoverMergesPackageSkillDirs 验证 bundled、custodian 与扩展 Skill 能从
// 安装包目录补齐 SKILL.md 路径。`skills list --json` 只给名称不给路径，缺少
// 这一步这些资产就没有 SourcePath，内容永远不会被上传。
func TestDiscoverMergesPackageSkillDirs(t *testing.T) {
	opts := fixtureOptions(t, newConfigFixture(t).cfg)
	home := opts.Home
	pkg := filepath.Join(home, ".npm-global", "lib", "node_modules", "openclaw")
	writeSkill := func(dir string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("# skill\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeSkill(filepath.Join(pkg, "skills", "1password"))
	writeSkill(filepath.Join(pkg, "custodian-skills", "add-model-provider"))
	writeSkill(filepath.Join(pkg, "dist", "extensions", "browser", "skills", "browser-automation"))
	if err := os.WriteFile(filepath.Join(pkg, "package.json"), []byte(`{"name":"openclaw","version":"2026.12.3"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	entry := filepath.Join(pkg, "openclaw.mjs")
	if err := os.WriteFile(entry, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, ".npm-global", "bin", "openclaw")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(entry, bin); err != nil {
		if runtime.GOOS == "windows" {
			// 普通 Windows 用户默认没有 SeCreateSymbolicLinkPrivilege。
			t.Skipf("当前用户无法创建符号链接: %v", err)
		}
		t.Fatal(err)
	}
	opts.LookPath = func(string) (string, error) { return bin, nil }
	opts.RunSkills = func(context.Context, string, string) ([]byte, error) {
		return []byte(`{"skills":[
			{"name":"1password","source":"openclaw-bundled","bundled":true},
			{"name":"add-model-provider","source":"openclaw-custodian","bundled":true},
			{"name":"browser-automation","source":"openclaw-extra","bundled":false}
		]}`), nil
	}

	snap := Discover(context.Background(), opts)
	for _, name := range []string{"1password", "add-model-provider", "browser-automation"} {
		asset := assetByKey(snap, "openclaw:skill:"+name)
		if asset == nil {
			t.Fatalf("缺少 %s: %v", name, assetKeys(snap))
		}
		if !strings.HasSuffix(asset.SourcePath, filepath.Join(name, "SKILL.md")) {
			t.Fatalf("%s 应合并包内 SKILL.md 路径: %+v", name, asset)
		}
		if asset.Metadata["skill_md"] != asset.SourcePath {
			t.Fatalf("%s skill_md = %v, path = %q", name, asset.Metadata["skill_md"], asset.SourcePath)
		}
	}
}

// TestDiscoverSkillListFailureMarksIncomplete 验证清单读取失败不能当作空清单，
// 且 config entry 与目录证据仍然上报。
func TestDiscoverSkillListFailureMarksIncomplete(t *testing.T) {
	opts := fixtureOptions(t, newConfigFixture(t).cfg)
	opts.RunSkills = func(context.Context, string, string) ([]byte, error) {
		return nil, errors.New("openclaw skills list failed")
	}
	snap := Discover(context.Background(), opts)
	if snap.Complete {
		t.Fatal("清单读取失败必须标记来源不完整")
	}
	if assetByKey(snap, "openclaw:skill:summarizer") == nil {
		t.Fatal("清单不可用时仍应保留 config entry 的 Skill 资产")
	}
	reviewers := 0
	for _, a := range snap.Assets {
		if a.Metadata["name"] == "reviewer" && strings.HasPrefix(a.SourceKey, "openclaw:skill-dir:") {
			reviewers++
			if a.SourcePath == "" {
				t.Fatalf("目录 Skill 应保留 SKILL.md 路径: %+v", a)
			}
		}
	}
	if reviewers != 1 {
		t.Fatalf("reviewer 目录资产数 = %d，期望 1: %v", reviewers, assetKeys(snap))
	}
}
