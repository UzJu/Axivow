package deepseekharness

// MCP server 静态配置发现。MCP client 是普通 Cordis 插件行，每个行只连接
// 一个 server；这里只读行里的 transport/command/url 与 env/header 键名，
// 不执行命令、不建立连接、不读取任何 env/header 值，也不读取动态表达式。

import (
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const mcpClientPlugin = "@deepseek-ai/dsh-mcp-client"

// discoverMCPServers 把 mcp-client 配置行转换为 mcp_server 资产。
func discoverMCPServers(rows []configRow, now time.Time) ([]inventory.Asset, map[string]string) {
	assets := []inventory.Asset{}
	coverage := map[string]string{}
	for _, row := range rows {
		if !strings.EqualFold(row.Name, mcpClientPlugin) {
			continue
		}
		key := "deepseek-harness:mcp:" + filepathSafeKey(row.SourcePath) + ":" + keyOfRow(row)
		asset := newAsset(inventory.AssetMCPServer, "deepseek-harness-mcp", key)
		asset.SourcePath = row.SourcePath
		asset.Metadata = map[string]any{
			"kind":           "mcp_server",
			"transport":      row.Transport,
			"command":        row.Command,
			"url":            row.URL,
			"env_keys":       row.EnvKeys,
			"header_keys":    row.HeaderKeys,
			"dynamic_config": row.Dynamic,
			"configured":     true,
			// 静态配置存在不证明 server 已启动或工具已注册。
			"runtime_loaded": false,
		}
		switch {
		case row.Dynamic && row.Transport == "":
			asset.PermissionState = inventory.PermissionUnsupported
			asset.Metadata["reason"] = "dynamic_config"
		case row.Transport == "":
			asset.PermissionState = inventory.PermissionUnsupported
			asset.Metadata["reason"] = "transport_missing"
		case row.Transport == "stdio" && row.Command == "":
			asset.PermissionState = inventory.PermissionUnsupported
			asset.Metadata["reason"] = "command_missing"
		case row.Transport == "streamable-http" && row.URL == "":
			asset.PermissionState = inventory.PermissionUnsupported
			asset.Metadata["reason"] = "url_missing"
		}
		asset.ObservedAt = now
		assets = append(assets, asset)
	}
	return assets, coverage
}

// keyOfRow 生成同一配置文件内稳定的行身份；重复行的序号由 discover 侧去重
// 兜底，这里用配置字段组合避免同一文件内名字相同时合并错误。
func keyOfRow(row configRow) string {
	parts := []string{row.Name, row.Transport, row.Command, row.URL}
	return strings.Join(parts, "\x00")
}

// filepathSafeKey 把配置路径转换成 source key 片段，避免反斜杠与冒号污染键。
func filepathSafeKey(path string) string {
	replacer := strings.NewReplacer("\\", "/", "\x00", "")
	return replacer.Replace(path)
}
