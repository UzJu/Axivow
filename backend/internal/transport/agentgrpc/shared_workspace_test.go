package agentgrpc

import (
	"context"
	"reflect"
	"testing"
	"time"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

func TestIsRetiredAntigravitySharedWorkspaceItem(t *testing.T) {
	cases := []struct {
		name       string
		product    string
		scope      string
		sourcePath string
		want       bool
	}{
		{"unix .agents skill", "antigravity", "antigravity-project:workspace:/work", "/work/.agents/skills/x/SKILL.md", true},
		{"unix .agent rule", "antigravity", "antigravity-project:workspace:/work", "/work/.agent/rules/r.md", true},
		{"unix _agents hook", "antigravity", "antigravity-project:workspace:/work", "/work/_agents/hooks.json", true},
		{"unix _agent mcp", "antigravity", "antigravity-project:workspace:/work", "/work/_agent/mcp_config.json", true},
		{"windows separators", "antigravity", `antigravity-project:workspace:C:\Users\u\proj`, `C:\Users\u\proj\.agents\skills\x\SKILL.md`, true},
		{"workspace root prompt", "antigravity", "antigravity-project:workspace:/work", "/work/GEMINI.md", false},
		{"workspace nested named .agents", "antigravity", "antigravity-project:workspace:/home/u/.agents/proj", "/home/u/.agents/proj/GEMINI.md", false},
		{"prefix only segment match", "antigravity", "antigravity-project:workspace:/work", "/work/.agentsx/skills/a/SKILL.md", false},
		{"other product", "codex", "antigravity-project:workspace:/work", "/work/.agents/skills/x/SKILL.md", false},
		{"user scope", "antigravity", "antigravity-config:user:/home/u/.gemini/config", "/home/u/.gemini/config/.agents/x", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isRetiredAntigravitySharedWorkspaceItem(tc.product, tc.scope, tc.sourcePath); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAssetSnapshotSkipsRetiredAntigravitySharedWorkspaceItems(t *testing.T) {
	store := &fakeAssetStore{}
	srv := NewServer(nil, &fakeStatusStore{}, store, nil, nil, nil)
	const scope = "antigravity-project:workspace:/work"
	snap := &agentv1.AssetSnapshot{
		ScanId: "scan-agy", AgentProduct: "antigravity", SourceScope: "antigravity",
		Complete: true, ObservedAtUnixNano: time.Now().UnixNano(),
		Items: []*agentv1.AssetItem{
			{
				AssetId: "install", AssetType: agentv1.AssetType_ASSET_TYPE_AGENT,
				SourceScope: "antigravity-install:cli:", SourceKey: "antigravity:install:cli",
				SourcePath: "/usr/local/bin/agy", AgentProduct: "antigravity",
			},
			{
				AssetId: "prompt", AssetType: agentv1.AssetType_ASSET_TYPE_PROMPT,
				SourceScope: scope, SourceKey: "antigravity:prompt", SourcePath: "/work/GEMINI.md",
				AgentProduct: "antigravity",
			},
			{
				AssetId: "skill", AssetType: agentv1.AssetType_ASSET_TYPE_SKILL,
				SourceScope: scope, SourceKey: "antigravity:skill", SourcePath: "/work/.agents/skills/shared/SKILL.md",
				AgentProduct: "antigravity", AdapterVersion: "0.1.0",
			},
			{
				AssetId: "rule", AssetType: agentv1.AssetType_ASSET_TYPE_PROMPT,
				SourceScope: scope, SourceKey: "antigravity:rule", SourcePath: "/work/.agent/rules/policy.md",
				AgentProduct: "antigravity", AdapterVersion: "0.1.0",
			},
		},
	}
	if err := srv.handleAssetSnapshot(context.Background(), endpointInst(), snap); err != nil {
		t.Fatalf("handleAssetSnapshot: %v", err)
	}
	if len(store.upserts) != 2 {
		t.Fatalf("只应写入安装和根目录 prompt，得到 %+v", store.upserts)
	}
	for _, up := range store.upserts {
		if up.obs.SourcePath == "/work/.agents/skills/shared/SKILL.md" || up.obs.SourcePath == "/work/.agent/rules/policy.md" {
			t.Fatalf("共享目录资产不应入库: %+v", up.obs)
		}
	}
	calls := store.tombstonesByScope()
	call, ok := calls[scope]
	if !ok {
		t.Fatalf("workspace scope 应产生墓碑: %+v", store.tombstones)
	}
	if !reflect.DeepEqual(call.keys, []string{"antigravity:prompt"}) {
		t.Fatalf("墓碑 present keys = %v，应仅含保留的 prompt", call.keys)
	}
}

func TestAssetSnapshotAcceptsUnattributedSharedWorkspaceSnapshot(t *testing.T) {
	store := &fakeAssetStore{}
	srv := NewServer(nil, &fakeStatusStore{}, store, nil, nil, nil)
	const scope = "shared-workspace:workspace:/work"
	snap := &agentv1.AssetSnapshot{
		ScanId: "scan-shared", SourceScope: "shared-workspace",
		Complete: true, ObservedAtUnixNano: time.Now().UnixNano(),
		Scopes: []*agentv1.ScanScope{{
			ScopeKey: scope, Kind: "project", Path: "/work", Complete: true, AssetCount: 1,
			Outcome: agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_COMPLETE,
		}},
		Items: []*agentv1.AssetItem{{
			AssetId: "shared-skill", AssetType: agentv1.AssetType_ASSET_TYPE_SKILL,
			SourceScope: scope, SourceKey: "shared-workspace:shared-skill",
			SourcePath: "/work/.agents/skills/shared/SKILL.md",
		}},
	}
	if err := srv.handleAssetSnapshot(context.Background(), endpointInst(), snap); err != nil {
		t.Fatalf("handleAssetSnapshot: %v", err)
	}
	if len(store.upserts) != 1 {
		t.Fatalf("upserts = %d", len(store.upserts))
	}
	up := store.upserts[0]
	if up.asset.AgentProduct != "" || up.obs.AgentProduct != "" {
		t.Fatalf("共享资产应保持未归属: asset=%q obs=%q", up.asset.AgentProduct, up.obs.AgentProduct)
	}
	if _, present := up.obs.Metadata["agent_product"]; present {
		t.Fatalf("未归属资产不应写入 agent_product metadata: %+v", up.obs.Metadata)
	}
	if got := store.batchCalls[0].Products; !reflect.DeepEqual(got, []string{""}) {
		t.Fatalf("脏桶产品 = %v，期望未归属空产品", got)
	}
	calls := store.tombstonesByScope()
	if call, ok := calls[scope]; !ok || call.product != "" || !reflect.DeepEqual(call.keys, []string{"shared-workspace:shared-skill"}) {
		t.Fatalf("共享 scope 墓碑 = %+v (all=%+v)", call, store.tombstones)
	}
}
