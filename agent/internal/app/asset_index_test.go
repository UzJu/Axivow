package app

import (
	"encoding/json"
	"sync"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/inventory"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

func testSkillAsset(product, name, id string) inventory.Asset {
	asset := inventory.Asset{
		AssetID:      id,
		AssetType:    inventory.AssetSkill,
		AgentProduct: product,
	}
	if name != "" {
		asset.Metadata = map[string]any{"name": name}
	}
	return asset
}

func testAppWithSkills(t *testing.T, product string, assets ...inventory.Asset) *App {
	t.Helper()
	idx := newAssetIndex()
	idx.replaceProductAssets(product, assets)
	return &App{installationID: "inst-test", runByID: map[string]string{}, assetIndex: idx}
}

func TestAssetIndexUniqueSkillMatch(t *testing.T) {
	idx := newAssetIndex()
	idx.replaceProductAssets("claude-code", []inventory.Asset{
		testSkillAsset("claude-code", "pdf-tools", "asset-1"),
	})

	id, ambiguous := idx.lookupSkill("claude-code", "pdf-tools")
	if ambiguous {
		t.Fatal("唯一同名 Skill 不应标记为歧义")
	}
	if id != "asset-1" {
		t.Fatalf("asset id = %q, want asset-1", id)
	}
}

func TestAssetIndexAmbiguousSkillName(t *testing.T) {
	idx := newAssetIndex()
	idx.replaceProductAssets("claude-code", []inventory.Asset{
		testSkillAsset("claude-code", "pdf-tools", "asset-1"),
		testSkillAsset("claude-code", "pdf-tools", "asset-2"),
		// 同一 ID 的重复条目不算歧义。
		testSkillAsset("claude-code", "pdf-tools", "asset-1"),
	})

	id, ambiguous := idx.lookupSkill("claude-code", "pdf-tools")
	if !ambiguous {
		t.Fatal("同名多个不同资产 ID 必须标记为歧义")
	}
	if id != "" {
		t.Fatalf("歧义时不得任选资产，got %q", id)
	}
}

func TestAssetIndexIsolatesProducts(t *testing.T) {
	idx := newAssetIndex()
	idx.replaceProductAssets("claude-code", []inventory.Asset{
		testSkillAsset("claude-code", "shared-name", "cc-asset"),
	})
	idx.replaceProductAssets("codex", []inventory.Asset{
		testSkillAsset("codex", "shared-name", "codex-asset"),
	})

	ccID, ccAmbiguous := idx.lookupSkill("claude-code", "shared-name")
	codexID, codexAmbiguous := idx.lookupSkill("codex", "shared-name")
	if ccID != "cc-asset" || ccAmbiguous {
		t.Fatalf("claude-code = %q/%v", ccID, ccAmbiguous)
	}
	if codexID != "codex-asset" || codexAmbiguous {
		t.Fatalf("codex = %q/%v", codexID, codexAmbiguous)
	}
	if id, ambiguous := idx.lookupSkill("cursor", "shared-name"); id != "" || ambiguous {
		t.Fatalf("未发现产品的 Skill 不应命中: %q/%v", id, ambiguous)
	}
}

func TestAssetIndexIgnoresInvalidEntries(t *testing.T) {
	idx := newAssetIndex()
	plugin := testSkillAsset("claude-code", "pdf-tools", "plugin-asset")
	plugin.AssetType = inventory.AssetPlugin
	nonStringName := testSkillAsset("claude-code", "", "non-string")
	nonStringName.Metadata = map[string]any{"name": 42}
	idx.replaceProductAssets("claude-code", []inventory.Asset{
		plugin,
		testSkillAsset("claude-code", "pdf-tools", ""), // 空 ID
		testSkillAsset("claude-code", "", "no-name"),   // 空名称
		nonStringName,
		testSkillAsset("claude-code", "valid", "valid-asset"),
	})

	if id, ambiguous := idx.lookupSkill("claude-code", "pdf-tools"); id != "" || ambiguous {
		t.Fatalf("非 Skill/空 ID 条目不应进入索引: %q/%v", id, ambiguous)
	}
	if id, ambiguous := idx.lookupSkill("claude-code", ""); id != "" || ambiguous {
		t.Fatalf("空名称不应命中: %q/%v", id, ambiguous)
	}
	if id, _ := idx.lookupSkill("claude-code", "valid"); id != "valid-asset" {
		t.Fatalf("有效条目丢失: %q", id)
	}
}

func TestAssetIndexReplaceDropsOnlyItsProduct(t *testing.T) {
	idx := newAssetIndex()
	idx.replaceProductAssets("claude-code", []inventory.Asset{
		testSkillAsset("claude-code", "old-name", "old-asset"),
	})
	idx.replaceProductAssets("codex", []inventory.Asset{
		testSkillAsset("codex", "old-name", "codex-asset"),
	})

	idx.replaceProductAssets("claude-code", []inventory.Asset{
		testSkillAsset("claude-code", "new-name", "new-asset"),
	})

	if id, ambiguous := idx.lookupSkill("claude-code", "old-name"); id != "" || ambiguous {
		t.Fatalf("替换后旧名称应移除: %q/%v", id, ambiguous)
	}
	if id, _ := idx.lookupSkill("claude-code", "new-name"); id != "new-asset" {
		t.Fatalf("新名称未索引: %q", id)
	}
	if id, _ := idx.lookupSkill("codex", "old-name"); id != "codex-asset" {
		t.Fatalf("其他产品索引不应被清空: %q", id)
	}
}

func TestFailedDiscoveryKeepsAssetIndex(t *testing.T) {
	a := &App{assetIndex: newAssetIndex()}
	a.updateAssetIndex(inventory.Snapshot{
		AgentProduct: "claude-code",
		Complete:     true,
		Assets: []inventory.Asset{
			testSkillAsset("claude-code", "pdf-tools", "asset-1"),
		},
	})

	// 部分失败快照可能只是某来源不可读，不得清空已有索引。
	a.updateAssetIndex(inventory.Snapshot{
		AgentProduct: "claude-code",
		Complete:     false,
		Assets: []inventory.Asset{
			testSkillAsset("claude-code", "other", "asset-2"),
		},
	})

	id, ambiguous := a.assetIndex.lookupSkill("claude-code", "pdf-tools")
	if id != "asset-1" || ambiguous {
		t.Fatalf("失败快照清空了已有索引: %q/%v", id, ambiguous)
	}
	if id, _ := a.assetIndex.lookupSkill("claude-code", "other"); id != "" {
		t.Fatalf("失败快照不应写入新条目: %q", id)
	}
}

// updateAssetIndex 在未初始化的 App 上必须安全（测试/离线装配可能缺少索引）。
func TestUpdateAssetIndexWithoutIndexIsSafe(t *testing.T) {
	a := &App{}
	a.updateAssetIndex(inventory.Snapshot{
		AgentProduct: "claude-code",
		Complete:     true,
		Assets:       []inventory.Asset{testSkillAsset("claude-code", "pdf-tools", "asset-1")},
	})
}

func TestSkillNameFromEventFieldsShapes(t *testing.T) {
	cases := []struct {
		name   string
		fields map[string]any
		want   string
	}{
		{
			name:   "map input",
			fields: map[string]any{"tool_name": "Skill", "tool_input": map[string]any{"skill": "pdf-tools"}},
			want:   "pdf-tools",
		},
		{
			name:   "raw message input",
			fields: map[string]any{"tool_name": "Skill", "tool_input": json.RawMessage(`{"skill":"pdf-tools"}`)},
			want:   "pdf-tools",
		},
		{
			name:   "byte input",
			fields: map[string]any{"tool_name": "Skill", "tool_input": []byte(`{"skill":"pdf-tools"}`)},
			want:   "pdf-tools",
		},
		{
			name:   "nil input",
			fields: map[string]any{"tool_name": "Skill", "tool_input": nil},
			want:   "",
		},
		{
			name:   "non-string skill",
			fields: map[string]any{"tool_name": "Skill", "tool_input": map[string]any{"skill": float64(7)}},
			want:   "",
		},
		{
			name:   "non-object input",
			fields: map[string]any{"tool_name": "Skill", "tool_input": "pdf-tools"},
			want:   "",
		},
		{
			name:   "invalid raw json",
			fields: map[string]any{"tool_name": "Skill", "tool_input": json.RawMessage(`{`)},
			want:   "",
		},
		{
			name:   "other tool",
			fields: map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"skill": "pdf-tools"}},
			want:   "",
		},
		{
			name:   "missing tool name",
			fields: map[string]any{"tool_input": map[string]any{"skill": "pdf-tools"}},
			want:   "",
		},
		{name: "nil fields", fields: nil, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := skillNameFromEventFields(tc.fields); got != tc.want {
				t.Fatalf("skill = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestToProtoEventLinksUniqueSkillAsset(t *testing.T) {
	a := testAppWithSkills(t, "claude-code", testSkillAsset("claude-code", "pdf-tools", "asset-1"))
	fields := map[string]any{"tool_name": "Skill", "tool_input": map[string]any{"skill": "pdf-tools"}}
	ev := a.toProtoEvent(agentruntime.EventRecord{
		EventID:         "evt-1",
		NativeEventName: "PreToolUse",
		AgentProduct:    "claude-code",
		OSUserID:        "test-user",
		Fields:          fields,
	})

	if ev.AssetId != "asset-1" {
		t.Fatalf("asset id = %q, want asset-1", ev.AssetId)
	}
	if ev.AssetLinkSource != assetLinkSourceAgent {
		t.Fatalf("asset link source = %q, want agent", ev.AssetLinkSource)
	}
	if ev.AssetVersionId != "" {
		t.Fatalf("asset version id 必须留空，由 Backend 补全: %q", ev.AssetVersionId)
	}
	if got := ev.NormalizedFields.AsMap()["tool_name"]; got != "Skill" {
		t.Fatalf("normalized fields 被修改: %v", got)
	}
}

func TestToProtoEventMarksAmbiguousSkill(t *testing.T) {
	a := testAppWithSkills(t, "claude-code",
		testSkillAsset("claude-code", "pdf-tools", "asset-1"),
		testSkillAsset("claude-code", "pdf-tools", "asset-2"),
	)
	ev := a.toProtoEvent(agentruntime.EventRecord{
		EventID:      "evt-2",
		AgentProduct: "claude-code",
		OSUserID:     "test-user",
		Fields:       map[string]any{"tool_name": "Skill", "tool_input": map[string]any{"skill": "pdf-tools"}},
	})

	if ev.AssetId != "" {
		t.Fatalf("歧义时不得设置 asset id: %q", ev.AssetId)
	}
	if ev.AssetLinkSource != assetLinkSourceAmbiguous {
		t.Fatalf("asset link source = %q, want ambiguous", ev.AssetLinkSource)
	}
}

func TestToProtoEventLeavesAssetUnsetWithoutMatch(t *testing.T) {
	a := testAppWithSkills(t, "claude-code", testSkillAsset("claude-code", "pdf-tools", "asset-1"))
	cases := []map[string]any{
		{"tool_name": "Skill", "tool_input": map[string]any{"skill": "unknown-skill"}},
		{"tool_name": "Skill", "tool_input": nil},
		{"tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}},
		nil,
	}
	for i, fields := range cases {
		ev := a.toProtoEvent(agentruntime.EventRecord{
			EventID:      "evt-none-" + string(rune('a'+i)),
			AgentProduct: "claude-code",
			OSUserID:     "test-user",
			Fields:       fields,
		})
		if ev.AssetId != "" || ev.AssetLinkSource != "" {
			t.Fatalf("未命中时不应设置资产字段: %q/%q", ev.AssetId, ev.AssetLinkSource)
		}
	}
}

func TestAssetIndexConcurrentAccess(t *testing.T) {
	idx := newAssetIndex()
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				idx.replaceProductAssets("claude-code", []inventory.Asset{
					testSkillAsset("claude-code", "pdf-tools", "asset-1"),
				})
			}
		}()
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				idx.lookupSkill("claude-code", "pdf-tools")
			}
		}()
	}
	wg.Wait()
}
