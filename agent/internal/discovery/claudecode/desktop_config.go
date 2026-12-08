package claudecode

import (
	"encoding/json"
	"os"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// desktop3PConfigDirs 返回 Claude Desktop 3p 配置目录。三个平台的路径各自独立；
// Windows 同时枚举 Roaming 与 Local。home 为空时不猜测。
func desktop3PConfigDirs(home string) []string {
	if strings.TrimSpace(home) == "" {
		return nil
	}
	switch goruntime.GOOS {
	case "darwin":
		return []string{filepath.Join(home, "Library", "Application Support", "Claude-3p", "configLibrary")}
	case "windows":
		return []string{
			filepath.Join(home, "AppData", "Roaming", "Claude-3p", "configLibrary"),
			filepath.Join(home, "AppData", "Local", "Claude-3p", "configLibrary"),
		}
	default:
		return []string{filepath.Join(home, ".config", "Claude-3p", "configLibrary")}
	}
}

// Desktop3PConfigPaths 返回 Claude Desktop 3p 配置库中的 profile 文件路径。
// 只枚举已存在的 *.json，排除 `_meta.json` 元数据文件，结果按路径稳定排序。
// 文件不存在属于“没有 3p 配置”，不计为覆盖缺口。
func Desktop3PConfigPaths(home string) []string {
	var paths []string
	for _, dir := range desktop3PConfigDirs(home) {
		matches, err := filepath.Glob(filepath.Join(dir, "*.json"))
		if err != nil {
			continue
		}
		for _, match := range matches {
			if filepath.Base(match) == "_meta.json" {
				continue
			}
			info, err := os.Stat(match)
			if err != nil || info.IsDir() {
				continue
			}
			paths = append(paths, match)
		}
	}
	sort.Strings(paths)
	return paths
}

// discoverDesktop3PEndpoints 解析 Claude Desktop 3p 配置中的推理网关地址。
// 只读取 inferenceGatewayBaseUrl 与 inferenceProvider；inferenceGatewayApiKey
// 等凭证字段一概不读、不输出。文件不存在不算缺口；读取或 JSON 解析失败标记
// 不完整且不产生占位资产；无效/空地址跳过。
func discoverDesktop3PEndpoints(opts Options) ([]inventory.Asset, bool) {
	paths := Desktop3PConfigPaths(opts.Home)
	if len(paths) == 0 {
		return nil, true
	}
	scope := scopedScope("desktop-3p", opts.Home)
	complete := true
	var assets []inventory.Asset
	for _, path := range paths {
		got, ok := parseDesktop3PConfig(path, scope)
		assets = append(assets, got...)
		if !ok {
			complete = false
		}
	}
	return assets, complete
}

// parseDesktop3PConfig 解析单个 3p profile 文件。只有 inferenceGatewayBaseUrl
// 是有效 http/https 地址时才产出端点资产；profile 名取文件名去掉 .json。
func parseDesktop3PConfig(path, scope string) ([]inventory.Asset, bool) {
	data, err := fsread.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return nil, false
	}
	var doc struct {
		BaseURL         string          `json:"inferenceGatewayBaseUrl"`
		Provider        string          `json:"inferenceProvider"`
		InferenceModels json.RawMessage `json:"inferenceModels"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, false
	}
	endpoint := normalizeEndpoint(doc.BaseURL)
	if endpoint == "" {
		return nil, true
	}

	sourceKey := "endpoint:inferenceGatewayBaseUrl:" + shortFingerprint(path)
	a := newAsset(inventory.AssetModelEndpoint, scope, sourceKey)
	a.AssetID = assetID(inventory.AssetModelEndpoint, scope+":"+sourceKey)
	a.SourcePath = path
	a.SourceHash = hashBytes(data)
	meta := map[string]any{
		"endpoint":    endpoint,
		"source":      "claude-desktop-3p",
		"config_key":  "inferenceGatewayBaseUrl",
		"profile":     strings.TrimSuffix(filepath.Base(path), ".json"),
		"app_surface": "desktop",
	}
	if provider := strings.TrimSpace(doc.Provider); provider != "" {
		meta["gateway_provider"] = provider
	}
	if models := desktop3PModels(doc.InferenceModels); len(models) > 0 {
		meta["models"] = models
	}
	a.Metadata = meta
	return []inventory.Asset{a}, true
}

// desktop3PModels 从 inferenceModels 中提取字符串型的 id/name/model，或直接的
// 字符串条目。非字符串值一律忽略，保持首次出现顺序并去重。
func desktop3PModels(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil
	}
	var models []string
	seen := make(map[string]bool, len(items))
	add := func(value string) {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			return
		}
		seen[value] = true
		models = append(models, value)
	}
	for _, item := range items {
		var text string
		if err := json.Unmarshal(item, &text); err == nil {
			add(text)
			continue
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(item, &obj); err != nil {
			continue
		}
		for _, key := range []string{"id", "name", "model"} {
			value, ok := obj[key]
			if !ok {
				continue
			}
			var text string
			if err := json.Unmarshal(value, &text); err == nil {
				add(text)
			}
		}
	}
	return models
}
