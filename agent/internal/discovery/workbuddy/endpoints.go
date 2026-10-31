package workbuddy

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// scanEndpoints 读取一套数据根下的 models.json 与 config.yaml。models.json
// 只提取 base_url/baseURL 主机与模型名，绝不提取 api_key；config.yaml 只记录
// 顶层键名，不记录值。
func scanEndpoints(root string) ([]inventory.Asset, bool) {
	complete := true
	var assets []inventory.Asset

	got, ok := scanModelsJSON(filepath.Join(root, "models.json"), scopedScope("workbuddy-models", root))
	assets = append(assets, got...)
	if !ok {
		complete = false
	}

	got, ok = scanConfigYAML(filepath.Join(root, "config.yaml"), scopedScope("workbuddy-config", root))
	assets = append(assets, got...)
	if !ok {
		complete = false
	}
	return assets, complete
}

func scanModelsJSON(path, scope string) ([]inventory.Asset, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return []inventory.Asset{
			brokenEndpointAsset(path, scope, "workbuddy:models", inventory.PermissionDenied, readFailureReason("读取 models.json", err)),
		}, false
	}
	entries, err := modelsFromJSON(data)
	if err != nil {
		return []inventory.Asset{
			brokenEndpointAsset(path, scope, "workbuddy:models", inventory.PermissionUnsupported, "models.json 解析失败，可能不是合法 JSON"),
		}, false
	}
	sourceHash := hashBytes(data)
	complete := true
	var assets []inventory.Asset
	for _, entry := range entries {
		switch {
		case entry.baseURL != "":
			endpoint := normalizeEndpoint(entry.baseURL)
			key := "workbuddy:endpoint:" + shortFingerprint(entry.baseURL+"\x00"+entry.name)
			a := newAsset(inventory.AssetModelEndpoint, scope, key)
			a.AssetID = assetID(inventory.AssetModelEndpoint, a.SourceScope+":"+a.SourceKey)
			a.SourcePath = path
			a.SourceHash = sourceHash
			meta := map[string]any{"source": "models.json"}
			if entry.name != "" {
				meta["model"] = entry.name
			}
			if endpoint != "" {
				meta["endpoint"] = endpoint
				if parsed, parseErr := url.Parse(endpoint); parseErr == nil && parsed.Hostname() != "" {
					meta["host"] = parsed.Hostname()
				}
			} else {
				// 无法归一化为 URL 时不保留原文，避免地址中的凭证泄漏。
				meta["endpoint_invalid"] = true
			}
			a.Metadata = meta
			assets = append(assets, a)
		case entry.name != "":
			key := "workbuddy:model:" + shortFingerprint(entry.name)
			a := newAsset(inventory.AssetModelEndpoint, scope, key)
			a.AssetID = assetID(inventory.AssetModelEndpoint, a.SourceScope+":"+a.SourceKey)
			a.SourcePath = path
			a.SourceHash = sourceHash
			a.Metadata = map[string]any{
				"model":  entry.name,
				"kind":   "model_declaration",
				"source": "models.json",
			}
			assets = append(assets, a)
		}
	}
	return assets, complete
}

type modelEntry struct {
	name    string
	baseURL string
}

// modelsFromJSON 容错解析 models.json：顶层数组、包含 models/providers/endpoints
// 数组的对象，以及单个 provider 对象。未知字段（包括 api_key）不解析。
func modelsFromJSON(data []byte) ([]modelEntry, error) {
	var list []json.RawMessage
	if json.Unmarshal(data, &list) == nil {
		return modelEntriesFromList(list), nil
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, err
	}
	var entries []modelEntry
	for _, key := range []string{"models", "providers", "endpoints", "available_models"} {
		raw, ok := top[key]
		if !ok {
			continue
		}
		entries = append(entries, modelEntriesFromRaw(raw, 0)...)
	}
	if len(entries) == 0 {
		if entry, ok := modelEntryFromObject(top); ok {
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

func modelEntriesFromList(items []json.RawMessage) []modelEntry {
	var out []modelEntry
	for _, item := range items {
		out = append(out, modelEntriesFromRaw(item, 0)...)
	}
	return out
}

func modelEntriesFromRaw(raw json.RawMessage, depth int) []modelEntry {
	if depth > 3 {
		return nil
	}
	var names []string
	if json.Unmarshal(raw, &names) == nil {
		out := make([]modelEntry, 0, len(names))
		for _, name := range names {
			if name = strings.TrimSpace(name); name != "" {
				out = append(out, modelEntry{name: name})
			}
		}
		return out
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) == nil {
		return modelEntriesFromList(list)
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil {
		return nil
	}
	base := firstJSONString(object, "base_url", "baseURL", "url", "endpoint")
	if base != "" {
		if names := jsonStringList(object["models"]); len(names) > 0 {
			out := make([]modelEntry, 0, len(names))
			for _, name := range names {
				out = append(out, modelEntry{name: name, baseURL: base})
			}
			return out
		}
	}
	if entry, ok := modelEntryFromObject(object); ok {
		return []modelEntry{entry}
	}
	var out []modelEntry
	for _, key := range sortedMapKeys(object) {
		for _, entry := range modelEntriesFromRaw(object[key], depth+1) {
			if entry.name == "" {
				entry.name = key
			}
			out = append(out, entry)
		}
	}
	return out
}

func modelEntryFromObject(object map[string]json.RawMessage) (modelEntry, bool) {
	name := firstJSONString(object, "name", "id", "model", "model_name")
	base := firstJSONString(object, "base_url", "baseURL", "url", "endpoint")
	if name == "" && base == "" {
		return modelEntry{}, false
	}
	return modelEntry{name: name, baseURL: base}, true
}

func jsonStringList(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var list []string
	if json.Unmarshal(raw, &list) != nil {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, value := range list {
		if value = strings.TrimSpace(value); value != "" {
			out = append(out, value)
		}
	}
	return out
}

func scanConfigYAML(path, scope string) ([]inventory.Asset, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return []inventory.Asset{
			brokenEndpointAsset(path, scope, "workbuddy:config:yaml", inventory.PermissionDenied, readFailureReason("读取 config.yaml", err)),
		}, false
	}
	keys := yamlKeyNames(data)
	a := newAsset(inventory.AssetModelEndpoint, scope, "workbuddy:config:yaml")
	a.AssetID = assetID(inventory.AssetModelEndpoint, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = path
	a.SourceHash = hashBytes(data)
	a.Metadata = map[string]any{
		"kind":             "config_yaml",
		"key_count":        len(keys),
		"keys":             keys,
		"content_uploaded": false,
	}
	return []inventory.Asset{a}, true
}

// yamlKeyNames 只提取顶层键名；嵌套键、列表项与注释被忽略，值绝不保留。
func yamlKeyNames(data []byte) []string {
	seen := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if line[0] == ' ' || line[0] == '\t' || line[0] == '-' {
			continue
		}
		colon := strings.Index(line, ":")
		if colon <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:colon])
		if key == "" || strings.ContainsAny(key, " \t") {
			continue
		}
		seen[key] = true
	}
	return sortedMapKeys(seen)
}

func brokenEndpointAsset(path, scope, key string, state inventory.PermissionState, reason string) inventory.Asset {
	a := newAsset(inventory.AssetModelEndpoint, scope, key)
	a.AssetID = assetID(inventory.AssetModelEndpoint, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = path
	a.PermissionState = state
	a.Confidence = 0.5
	a.Metadata = map[string]any{"reason": reason}
	return a
}
