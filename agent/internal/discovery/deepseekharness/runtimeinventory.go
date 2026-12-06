package deepseekharness

// 运行时注册表观察合并。bundle 在工具/技能服务就绪后发布有界摘要，handler 落
// 到 per-user cache；这里把最后一代完整观察转换成资产。
//
// 观察只证明“该作用域的注册表可见它”，不证明它进入了某次模型请求，也不证明
// MCP 来源：来源未知的工具保持 unassigned，不创建 mcp_server 关系。

import (
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter/deepseekharness"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// discoverRuntimeInventory 读取当前 profile 的运行时观察，并与静态 Skill 合并：
// 同路径的静态条目补充 runtime_visible，不重复生成资产。
func discoverRuntimeInventory(opts Options, profile string, assets []inventory.Asset, now time.Time) ([]inventory.Asset, bool, string) {
	instanceID := deepseekharness.InstanceIDFor(opts.HarnessHome, profile)
	record, err := deepseekharness.ReadInventoryRecord(opts.StateDir, instanceID, "global")
	if err != nil {
		return assets, false, "运行时观察缓存无法读取"
	}
	if record == nil {
		// 尚未在启用 Axivow bundle 的 Harness 中运行过：不是失败，但也不能
		// 据此认为工具或 Skill 已移除。
		return assets, true, "not_observed"
	}
	if !record.Complete {
		return assets, false, "运行时观察声明不完整，保留上一完整代"
	}
	byPath := make(map[string]int, len(assets))
	for i, asset := range assets {
		if asset.AssetType == inventory.AssetSkill && asset.SourcePath != "" {
			byPath[asset.SourcePath] = i
		}
	}
	scope := "deepseek-harness-runtime:" + instanceID
	servers := map[string]string{}
	for _, asset := range assets {
		if asset.AssetType != inventory.AssetMCPServer || asset.Metadata["profile"] != profile ||
			asset.SourceScope != scopedScope("deepseek-harness-mcp", deepseekharness.ProfileDir(opts.HarnessHome, profile)) {
			continue
		}
		if server, _ := asset.Metadata["server"].(string); server != "" {
			if _, ambiguous := servers[server]; ambiguous {
				servers[server] = ""
			} else {
				servers[server] = asset.SourceKey
			}
		}
	}
	complete := record.Complete
	var coverageReason string
	for _, item := range record.Items {
		switch strings.ToLower(item.Kind) {
		case "skill":
			if item.Path != "" {
				if index, ok := byPath[item.Path]; ok {
					assets[index].Metadata["runtime_visible"] = true
					assets[index].Metadata["runtime_source"] = item.Source
					if item.Provider != "" {
						assets[index].Metadata["runtime_provider"] = item.Provider
					}
					continue
				}
			}
			key := "deepseek-harness:runtime-skill:" + item.Name + ":" + filepathSafeKey(item.Path)
			asset := newAsset(inventory.AssetSkill, scope, key)
			asset.SourcePath = item.Path
			asset.ContentHash = item.ContentHash
			asset.Metadata = map[string]any{
				"kind":              "skill",
				"name":              item.Name,
				"provider":          item.Provider,
				"source":            item.Source,
				"visibility":        item.Visibility,
				"runtime_visible":   true,
				"installed_on_disk": item.Path != "",
			}
			asset.ObservedAt = now
			assets = append(assets, asset)
		case "command", "hook":
			kind := inventory.AssetHook
			if strings.EqualFold(item.Kind, "command") {
				kind = inventory.AssetPlugin
			}
			asset := newAsset(kind, scope, "deepseek-harness:runtime:"+item.Kind+":"+item.Name)
			asset.Metadata = map[string]any{"name": item.Name, "kind": item.Kind, "profile": profile,
				"source": item.Source, "runtime_visible": true, "visibility": item.Visibility}
			assets = append(assets, asset)
		case "tool":
			key := "deepseek-harness:runtime-tool:" + item.Name
			asset := newAsset(inventory.AssetMCPTool, scope, key)
			asset.SourcePath = item.Path
			asset.Metadata = map[string]any{
				"kind":            "runtime_tool",
				"tool":            item.Name,
				"server":          "",
				"mcp_source":      "unassigned",
				"source":          item.Source,
				"visibility":      item.Visibility,
				"definition_hash": item.DefinitionHash,
				"bytes":           item.Bytes,
				"truncated":       item.Truncated,
				// 来源未知：不创建 mcp_server 关系，也不声称完整 MCP 核对。
				"source_confidence": "unknown",
			}
			// Upstream clean names start with mcp__<serverName>__.
			// Match against this profile only. Keep ambiguous/hashed names unassigned.
			for name, sourceKey := range servers {
				prefix := "mcp__" + name + "__"
				if sourceKey == "" || !strings.HasPrefix(item.Name, prefix) {
					continue
				}
				if asset.Metadata["server"] != "" {
					delete(asset.Metadata, "server_source_key")
					asset.Metadata["server"], asset.Metadata["mcp_source"], asset.Metadata["source_confidence"] = "", "unassigned", "unknown"
					break
				}
				asset.Metadata["server"], asset.Metadata["server_source_key"] = name, sourceKey
				asset.Metadata["tool"] = strings.TrimPrefix(item.Name, prefix)
				asset.Metadata["mcp_source"], asset.Metadata["source_confidence"] = "configured_server", "namespace_match"
			}
			asset.ObservedAt = now
			assets = append(assets, asset)
		}
	}
	if len(record.Coverage) > 0 {
		for _, gap := range record.Coverage {
			if gap.State != "observed" {
				complete = false
				coverageReason = "运行时观察存在覆盖缺口：" + gap.Path
				break
			}
		}
	}
	return assets, complete, coverageReason
}
