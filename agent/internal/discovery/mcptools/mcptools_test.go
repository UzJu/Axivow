package mcptools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func writeBaseline(t *testing.T, dir, content string) string {
	t.Helper()
	path := filepath.Join(dir, BaselineFileName)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const baselineTwoTools = `{
  "version": "mcp-tool-v1",
  "tools": [
    {
      "server": "github",
      "tool": "search",
      "scope": "model_visible",
      "hash": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
      "hash_version": "mcp-tool-v1",
      "description_bytes": 120,
      "truncated": true,
      "is_deferred": true,
      "first_seen": "2026-11-01T10:00:00Z",
      "last_seen": "2026-11-01T11:00:00Z",
      "observations": 3,
      "changes": 1,
      "description": "DESCRIPTION-ORIGINAL-SHOULD-NOT-LEAK",
      "env": {"GITHUB_TOKEN": "SECRET-ENV-VALUE"},
      "headers": {"Authorization": "SECRET-HEADER-VALUE"}
    },
    {
      "server": "fs",
      "tool": "read",
      "scope": "model_visible",
      "hash": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
      "hash_version": "mcp-tool-v1",
      "description_bytes": 10,
      "truncated": false,
      "first_seen": "2026-11-01T10:00:00Z",
      "last_seen": "2026-11-01T10:30:00Z",
      "observations": 1,
      "changes": 0
    }
  ]
}`

func TestCollectBuildsAssetsFromBaseline(t *testing.T) {
	dir := t.TempDir()
	path := writeBaseline(t, dir, baselineTwoTools)
	result := Collect(Options{
		BaselinePath: path,
		Servers: []ServerRef{
			{Name: "github", AssetID: "server-github"},
			{Name: "other", AssetID: "server-other"},
		},
		Now: time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC),
	})
	if !result.Loaded || result.Incomplete {
		t.Fatalf("Loaded/Incomplete = %v/%v", result.Loaded, result.Incomplete)
	}
	if len(result.Assets) != 2 {
		t.Fatalf("资产数 = %d，期望 2", len(result.Assets))
	}
	byKey := make(map[string]inventory.Asset, len(result.Assets))
	for _, asset := range result.Assets {
		byKey[asset.SourceKey] = asset
	}
	wantKey := "claude-code:mcp-tool:github:search:model_visible"
	github, ok := byKey[wantKey]
	if !ok {
		t.Fatalf("缺少 %q: %#v", wantKey, result.Assets)
	}
	if github.AssetType != inventory.AssetMCPTool {
		t.Fatalf("AssetType = %q", github.AssetType)
	}
	if github.AssetID != AssetID(wantKey) {
		t.Fatalf("AssetID 不稳定: %q", github.AssetID)
	}
	if github.SourceScope != "mcp-tool:model_visible" {
		t.Fatalf("SourceScope = %q", github.SourceScope)
	}
	if github.ContentHash != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("ContentHash = %q", github.ContentHash)
	}
	if github.SourceHash != SourceHash("github", "search", "model_visible", github.ContentHash) {
		t.Fatalf("SourceHash = %q", github.SourceHash)
	}
	if github.Version != "aaaaaaaaaaaa" {
		t.Fatalf("Version = %q", github.Version)
	}
	if github.SourcePath != path {
		t.Fatalf("SourcePath = %q", github.SourcePath)
	}
	if github.PermissionState != inventory.PermissionObserved || github.AgentProduct != "claude-code" {
		t.Fatalf("资产基础字段错误: %+v", github)
	}
	for _, field := range []string{"server", "tool", "scope", "hash_version", "hash", "description_bytes", "truncated", "is_deferred", "first_seen", "last_seen", "observations", "changes"} {
		if _, ok := github.Metadata[field]; !ok {
			t.Fatalf("metadata 缺少字段 %q: %#v", field, github.Metadata)
		}
	}
	if github.Metadata["server"] != "github" || github.Metadata["tool"] != "search" || github.Metadata["scope"] != "model_visible" {
		t.Fatalf("server/tool/scope = %#v", github.Metadata)
	}
	if github.Metadata["description_bytes"] != 120 || github.Metadata["truncated"] != true || github.Metadata["is_deferred"] != true {
		t.Fatalf("有界元数据错误: %#v", github.Metadata)
	}
	if github.Metadata["observations"] != int64(3) || github.Metadata["changes"] != 1 {
		t.Fatalf("观测计数错误: %#v", github.Metadata)
	}
	if github.Metadata["removal_judged"] != false {
		t.Fatalf("被动清单不得判定移除: %#v", github.Metadata["removal_judged"])
	}
	if !strings.Contains(github.Metadata["first_seen"].(string), "2026-11-01T10:00:00Z") {
		t.Fatalf("first_seen = %#v", github.Metadata["first_seen"])
	}
	if github.Metadata["configured"] != true {
		t.Fatalf("github 应标记为已配置: %#v", github.Metadata)
	}
	if len(github.Relationships) != 1 || github.Relationships[0].DstAssetID != "server-github" {
		t.Fatalf("关系 = %#v", github.Relationships)
	}
	fs := byKey["claude-code:mcp-tool:fs:read:model_visible"]
	if fs.Metadata["configured"] != false || len(fs.Relationships) != 0 {
		t.Fatalf("fs 不应关联配置中的 server: %#v %#v", fs.Metadata, fs.Relationships)
	}
	if fs.Metadata["is_deferred"] != "unknown" {
		t.Fatalf("缺少 is_deferred 时应标 unknown: %#v", fs.Metadata["is_deferred"])
	}
	if len(result.UnobservedServers) != 1 || result.UnobservedServers[0] != "other" {
		t.Fatalf("未观测 server = %#v", result.UnobservedServers)
	}
	foundCoverage := false
	for _, coverage := range result.Coverage {
		if coverage.Path == "mcp_tool.server.other" && coverage.State == CoverageNotObserved {
			foundCoverage = true
		}
	}
	if !foundCoverage {
		t.Fatalf("缺少未观测 server 的 coverage: %#v", result.Coverage)
	}

	// 描述原文、env/header 值绝不进入资产。
	data, err := json.Marshal(result.Assets)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"DESCRIPTION-ORIGINAL-SHOULD-NOT-LEAK", "SECRET-ENV-VALUE", "SECRET-HEADER-VALUE"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("mcp_tool 资产泄漏了未授权内容 %q", secret)
		}
	}
}

func TestCollectMissingBaselineDoesNotFabricateAssets(t *testing.T) {
	path := filepath.Join(t.TempDir(), BaselineFileName)
	result := Collect(Options{BaselinePath: path, Servers: []ServerRef{{Name: "github", AssetID: "server-github"}}})
	if len(result.Assets) != 0 {
		t.Fatalf("无基线时不应产生资产: %#v", result.Assets)
	}
	if result.Loaded || result.Incomplete {
		t.Fatalf("Loaded/Incomplete = %v/%v，缺失基线不是扫描失败", result.Loaded, result.Incomplete)
	}
	if len(result.Coverage) == 0 || result.Coverage[0].State != CoverageNotObserved {
		t.Fatalf("缺少 not_observed coverage: %#v", result.Coverage)
	}
	scope := result.ScopeResult(path)
	if scope.Complete {
		t.Fatal("被动工具清单永远不能标记为 complete")
	}
	if !strings.Contains(scope.Reason, "不判定移除") {
		t.Fatalf("scope reason 缺少移除语义: %q", scope.Reason)
	}
	if scope.AssetCount != 0 {
		t.Fatalf("AssetCount = %d", scope.AssetCount)
	}
}

func TestCollectCorruptBaselineMarksIncomplete(t *testing.T) {
	dir := t.TempDir()
	path := writeBaseline(t, dir, `{"version": "mcp-tool-v1", "tools": [`)
	result := Collect(Options{BaselinePath: path})
	if len(result.Assets) != 0 {
		t.Fatalf("损坏基线不应产生资产: %#v", result.Assets)
	}
	if !result.Incomplete {
		t.Fatal("损坏基线必须标记 Incomplete")
	}
	if !strings.Contains(result.ScopeResult(path).Reason, "不完整") {
		t.Fatalf("scope reason 未表达不完整: %q", result.ScopeResult(path).Reason)
	}
}

func TestCollectNonRegularBaselineMarksIncomplete(t *testing.T) {
	// 目录/FIFO/设备不能被当成证据文件读取；必须报不完整而不是阻塞或伪造。
	result := Collect(Options{BaselinePath: t.TempDir()})
	if len(result.Assets) != 0 || !result.Incomplete {
		t.Fatalf("非普通文件应无资产且不完整: %#v", result)
	}
}

func TestCollectRejectsUnsupportedVersion(t *testing.T) {
	dir := t.TempDir()
	path := writeBaseline(t, dir, `{"version": "mcp-tool-v0", "tools": []}`)
	result := Collect(Options{BaselinePath: path})
	if len(result.Assets) != 0 || !result.Incomplete {
		t.Fatalf("版本不支持时应无资产且不完整: %#v", result)
	}
}

func TestCollectSkipsRecordsMissingRequiredFields(t *testing.T) {
	dir := t.TempDir()
	path := writeBaseline(t, dir, `{
  "version": "mcp-tool-v1",
  "tools": [
    {"server": "github", "tool": "", "scope": "model_visible", "hash": "aaaa"},
    {"server": "github", "tool": "search", "scope": "model_visible", "hash": "bbbb"}
  ]
}`)
	result := Collect(Options{BaselinePath: path})
	if len(result.Assets) != 1 {
		t.Fatalf("有效记录数 = %d，期望 1", len(result.Assets))
	}
	if !result.Incomplete {
		t.Fatal("存在无效记录时必须标记 Incomplete，避免推断移除")
	}
	found := false
	for _, coverage := range result.Coverage {
		if coverage.Path == "mcp_tool.record" && coverage.State == CoverageNotObserved {
			found = true
		}
	}
	if !found {
		t.Fatalf("缺少无效记录 coverage: %#v", result.Coverage)
	}
}

func TestCollectEmptyBaselineHasNoAssets(t *testing.T) {
	dir := t.TempDir()
	path := writeBaseline(t, dir, `{"version": "mcp-tool-v1", "tools": []}`)
	result := Collect(Options{BaselinePath: path})
	if len(result.Assets) != 0 {
		t.Fatalf("空基线不应产生资产: %#v", result.Assets)
	}
	if !result.Loaded || result.Incomplete {
		t.Fatalf("空基线应成功加载: %#v", result)
	}
	found := false
	for _, coverage := range result.Coverage {
		if coverage.State == CoverageNotObserved && strings.Contains(coverage.Reason, "尚未观测到工具") {
			found = true
		}
	}
	if !found {
		t.Fatalf("空基线缺少 not_observed coverage: %#v", result.Coverage)
	}
}

func TestCollectHashStableAndChangeKeepsIdentity(t *testing.T) {
	dir := t.TempDir()
	first := writeBaseline(t, dir, `{
  "version": "mcp-tool-v1",
  "tools": [{"server": "github", "tool": "search", "scope": "model_visible", "hash": "aaaaaaaa", "first_seen": "2026-11-01T10:00:00Z", "last_seen": "2026-11-01T10:00:00Z", "observations": 1}]
}`)
	a := Collect(Options{BaselinePath: first})
	b := Collect(Options{BaselinePath: first})
	if len(a.Assets) != 1 || len(b.Assets) != 1 {
		t.Fatalf("资产数 = %d/%d", len(a.Assets), len(b.Assets))
	}
	if a.Assets[0].AssetID != b.Assets[0].AssetID || a.Assets[0].SourceKey != b.Assets[0].SourceKey {
		t.Fatal("相同基线两次采集应得到稳定 AssetID/SourceKey")
	}
	second := writeBaseline(t, dir, `{
  "version": "mcp-tool-v1",
  "tools": [{"server": "github", "tool": "search", "scope": "model_visible", "hash": "cccccccc", "first_seen": "2026-11-01T10:00:00Z", "last_seen": "2026-11-01T12:00:00Z", "observations": 2, "changes": 1}]
}`)
	c := Collect(Options{BaselinePath: second})
	if c.Assets[0].AssetID != a.Assets[0].AssetID || c.Assets[0].SourceKey != a.Assets[0].SourceKey {
		t.Fatal("描述哈希变化不应改变资产身份")
	}
	if c.Assets[0].ContentHash == a.Assets[0].ContentHash {
		t.Fatal("描述哈希变化应更新 ContentHash")
	}
}

func TestCollectDeduplicatesDuplicateRecords(t *testing.T) {
	dir := t.TempDir()
	path := writeBaseline(t, dir, `{
  "version": "mcp-tool-v1",
  "tools": [
    {"server": "github", "tool": "search", "scope": "model_visible", "hash": "aaaa"},
    {"server": "github", "tool": "search", "scope": "model_visible", "hash": "bbbb"}
  ]
}`)
	result := Collect(Options{BaselinePath: path})
	if len(result.Assets) != 1 {
		t.Fatalf("重复记录应去重，得到 %d 条", len(result.Assets))
	}
}

func TestBaselineFileNameMatchesRulepack(t *testing.T) {
	if BaselineFileName != MCPToolBaselineFileName {
		t.Fatalf("BaselineFileName = %q", BaselineFileName)
	}
}

func TestScopeResultOutcome(t *testing.T) {
	base := Result{Assets: []inventory.Asset{{}}}
	scope := base.ScopeResult("")
	if scope.Outcome != inventory.ScopeOutcomeUnsupported {
		t.Fatalf("outcome = %q, want unsupported", scope.Outcome)
	}
	if scope.Complete {
		t.Fatal("MCP 工具 scope 的 Complete 必须保持 false")
	}

	base.Incomplete = true
	scope = base.ScopeResult("")
	if scope.Outcome != inventory.ScopeOutcomePartial {
		t.Fatalf("基线不完整时 outcome = %q, want partial", scope.Outcome)
	}
	if scope.Complete {
		t.Fatal("即使基线不完整，Complete 也必须保持 false")
	}
}
