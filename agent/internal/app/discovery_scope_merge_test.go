package app

import (
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

func TestMergeScopeResultsKeepsProductScopes(t *testing.T) {
	base := []inventory.ScopeResult{
		{ScopeKey: "home:/Users/a", Kind: "home", Path: "/Users/a", Complete: true, AssetCount: 2},
	}
	extra := []inventory.ScopeResult{
		{ScopeKey: "cline-documents", Kind: "activity", Path: "/Users/a/Documents", Complete: false, Reason: "无法确定用户 Documents 目录"},
		{ScopeKey: "home:/Users/a", Kind: "home", Path: "/Users/a", Complete: false, Reason: "部分来源读取失败"},
	}

	got := mergeScopeResults(base, extra...)
	if len(got) != 2 {
		t.Fatalf("scope 数 = %d，期望 2", len(got))
	}
	byKey := map[string]inventory.ScopeResult{}
	for _, scope := range got {
		byKey[scope.ScopeKey] = scope
	}
	if _, ok := byKey["cline-documents"]; !ok {
		t.Fatal("产品级 scope 被丢弃")
	}
	if byKey["home:/Users/a"].Complete {
		t.Fatal("同名 scope 应以产品上报结果为准")
	}
}

func TestScopeReasonNamesUnreadableSources(t *testing.T) {
	assets := []inventory.Asset{
		{AssetType: inventory.AssetPrompt, SourcePath: "/Users/a/Desktop/agent/AGENTS.md", SourceScope: "claude-code", PermissionState: inventory.PermissionDenied},
		{AssetType: inventory.AssetMCPServer, SourcePath: "/Users/a/.claude/settings.json", SourceScope: "claude-code", PermissionState: inventory.PermissionUnsupported},
		{AssetType: inventory.AssetSkill, SourcePath: "/Users/a/.claude/skills/x", SourceScope: "claude-code", PermissionState: inventory.PermissionObserved},
	}
	scope := inventory.ScopeResult{Kind: "home", Path: "/Users/a", Complete: false}

	reason := scopeReason(assets, scope)
	if !strings.Contains(reason, "permission_denied") || !strings.Contains(reason, "AGENTS.md") {
		t.Fatalf("原因未定位到来源：%q", reason)
	}
	if strings.Contains(reason, "skills/x") {
		t.Fatalf("可读资产不应出现在原因里：%q", reason)
	}
}

func TestScopeReasonCompleteScopeIsEmpty(t *testing.T) {
	if got := scopeReason(nil, inventory.ScopeResult{Path: "/Users/a", Complete: true}); got != "" {
		t.Fatalf("完整 scope 不应带原因，得到 %q", got)
	}
}
