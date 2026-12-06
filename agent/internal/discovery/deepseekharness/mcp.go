package deepseekharness

// MCP server 静态配置发现。MCP client 是普通 Cordis 插件行，每个行只连接
// 一个 server；这里只读行里的 transport/command/url 与 env/header 键名，
// 不执行命令、不建立连接、不读取任何 env/header 值，也不读取动态表达式。

import (
	"encoding/json"
	"github.com/UzJu/Axivow/agent/internal/discovery/execpaths"
	"path/filepath"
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
		if row.Disabled || !strings.EqualFold(row.Name, mcpClientPlugin) {
			continue
		}
		key := "deepseek-harness:mcp:" + keyOfRow(row)
		asset := newAsset(inventory.AssetMCPServer, scopedScope("deepseek-harness-mcp", row.ProfileDir), key)
		asset.SourcePath = row.SourcePath
		command := commandName(row.Command)
		endpoint := execpaths.URLOrigin(row.URL)
		target := command
		if endpoint != "" {
			target = endpoint
		}
		asset.Metadata = map[string]any{
			"kind":           "mcp_server",
			"name":           rowDisplayName(row),
			"server":         row.ServerName,
			"profile":        row.Profile,
			"plugin_id":      row.ID,
			"config_source":  row.SourcePath,
			"bundle":         row.Bundle,
			"transport":      row.Transport,
			"command":        command,
			"target":         target,
			"url":            endpoint,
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
		case row.Transport == "stdio" && command == "":
			asset.PermissionState = inventory.PermissionUnsupported
			asset.Metadata["reason"] = "command_missing"
		case row.Transport == "streamable-http" && endpoint == "":
			asset.PermissionState = inventory.PermissionUnsupported
			asset.Metadata["reason"] = "url_missing"
		}
		asset.ObservedAt = now
		assets = append(assets, asset)
	}
	return assets, coverage
}

// The profile and effective row ID identify a server across config edits.
func keyOfRow(row configRow) string {
	identity, _ := json.Marshal([]string{row.ProfileDir, row.ID})
	return sha256Hex(identity)
}

func rowDisplayName(row configRow) string {
	if row.ServerName != "" {
		return strings.ReplaceAll(row.ServerName, "\x00", "")
	}
	return strings.ReplaceAll(row.ID, "\x00", "")
}

func commandName(command string) string {
	if command == "" || strings.ContainsAny(command, "\x00\r\n") {
		return ""
	}
	command = strings.ReplaceAll(command, "\\", "/")
	name := filepath.Base(command)
	if strings.ContainsAny(name, " \t?&#=@") {
		return ""
	}
	return name
}

// filepathSafeKey 把配置路径转换成 source key 片段，避免反斜杠与冒号污染键。
func filepathSafeKey(path string) string {
	replacer := strings.NewReplacer("\\", "/", "\x00", "")
	return replacer.Replace(path)
}
