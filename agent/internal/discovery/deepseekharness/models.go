package deepseekharness

// 模型端点静态发现。只从已确认插件行的非秘密配置里提取 provider/model/
// base_url/endpoint；不读取 .credentials.yaml、不解析凭据值、不按文件名猜
// 供应商。配置里没有可解析端点时保持未发现，不生成资产。

import (
	"github.com/UzJu/Axivow/agent/internal/discovery/execpaths"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const (
	defaultModelPlugin = "@deepseek-ai/dsh-agent-default-model"
	llmPluginPrefix    = "@deepseek-ai/dsh-llm"
)

// discoverModelEndpoints 返回配置中明确出现的模型路由。
func discoverModelEndpoints(rows []configRow, now time.Time) ([]inventory.Asset, map[string]string) {
	assets := []inventory.Asset{}
	coverage := map[string]string{}
	for _, row := range rows {
		lower := strings.ToLower(row.Name)
		isLLM := strings.HasPrefix(lower, llmPluginPrefix) || strings.EqualFold(row.Name, defaultModelPlugin)
		if row.Disabled || !isLLM {
			continue
		}
		if row.Provider == "" && row.Model == "" && row.BaseURL == "" && row.Endpoint == "" {
			if row.Dynamic {
				coverage["model_endpoints"] = "模型配置为动态表达式，未解析"
			}
			continue
		}
		endpoint := row.BaseURL
		if endpoint == "" {
			endpoint = row.Endpoint
		}
		key := "deepseek-harness:model:" + keyOfRow(row)
		asset := newAsset(inventory.AssetModelEndpoint, scopedScope("deepseek-harness-models", row.ProfileDir), key)
		asset.SourcePath = row.SourcePath
		asset.Metadata = map[string]any{
			"kind":     "model_endpoint",
			"plugin":   row.Name,
			"provider": row.Provider,
			"model":    row.Model,
			"endpoint": execpaths.URLOrigin(endpoint),
			"profile":  row.Profile, "plugin_id": row.ID, "config_source": row.SourcePath, "bundle": row.Bundle,
			"dynamic_config": row.Dynamic,
			"configured":     true,
		}
		asset.ObservedAt = now
		assets = append(assets, asset)
	}
	return assets, coverage
}
