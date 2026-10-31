package kilocode

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// globalConfigNames 是已确认的全局 Kilo 配置文件名。JSONC 只记录哈希，不解析。
var globalConfigNames = []string{"kilo.json", "kilo.jsonc", "opencode.json", "opencode.jsonc"}

// projectConfigNames 是已确认的项目级配置文件名；旧版使用 .kilocode 目录。
var projectConfigNames = []string{"kilo.json", "opencode.json"}

// discoverConfigs records every confirmed config file under rootDir. Only strict
// kilo.json is parsed (MCP server names); JSONC is hashed but never parsed.
// keyPrefix keeps project .kilo and legacy .kilocode sources apart.
func discoverConfigs(scope, rootDir, keyPrefix string, names []string) ([]inventory.Asset, bool) {
	complete := true
	var assets []inventory.Asset
	for _, name := range names {
		path := filepath.Join(rootDir, name)
		keyName := keyPrefix + name
		format := "json"
		if strings.HasSuffix(name, ".jsonc") {
			format = "jsonc"
		}
		needParse := format == "json" && name == "kilo.json"
		evidence, err := readEvidence(path, needParse)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			assets = append(assets, brokenConfigAsset(scope, keyName, path, format, err))
			complete = false
			continue
		}
		assets = append(assets, configAsset(scope, keyName, path, format, evidence))
		if evidence.truncated {
			asset := assets[len(assets)-1]
			asset.Metadata["truncated"] = true
			if needParse {
				asset.Metadata["parse_failed"] = true
			}
			assets[len(assets)-1] = asset
			complete = false
			continue
		}
		if !needParse {
			continue
		}
		mcpNames, parsed := parseMCPNames(evidence.data)
		if !parsed {
			asset := assets[len(assets)-1]
			asset.Metadata["parse_failed"] = true
			assets[len(assets)-1] = asset
			complete = false
			continue
		}
		assets = append(assets, mcpAssets(scope, keyName, path, evidence.hash, mcpNames)...)
	}
	return assets, complete
}

func configAsset(scope, name, path, format string, evidence fileEvidence) inventory.Asset {
	a := newAsset(inventory.AssetMCPServer, scope, "kilocode:config:"+name)
	a.SourcePath = path
	a.SourceHash = evidence.hash
	a.Metadata = map[string]any{
		"kind":       "config_file",
		"format":     format,
		"size_bytes": evidence.size,
		"sha256":     evidence.hash,
		"symlink":    evidence.symlink,
	}
	return a
}

func brokenConfigAsset(scope, name, path, format string, err error) inventory.Asset {
	a := newAsset(inventory.AssetMCPServer, scope, "kilocode:config:"+name)
	a.SourcePath = path
	a.PermissionState = inventory.PermissionDenied
	a.Confidence = 0.5
	a.Metadata = map[string]any{
		"kind":       "config_file",
		"format":     format,
		"symlink":    filepathIsSymlink(path),
		"read_error": err.Error(),
	}
	return a
}

func filepathIsSymlink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

// parseMCPNames extracts only MCP server names from a strict JSON Kilo config.
// Provider blocks, options and env values are intentionally ignored.
func parseMCPNames(data []byte) ([]string, bool) {
	var root struct {
		MCP map[string]json.RawMessage `json:"mcp"`
	}
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, false
	}
	names := make([]string, 0, len(root.MCP))
	for name := range root.MCP {
		if name = strings.TrimSpace(name); name != "" {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names, true
}

func mcpAssets(scope, configName, path, sourceHash string, names []string) []inventory.Asset {
	assets := make([]inventory.Asset, 0, len(names))
	for _, name := range names {
		a := newAsset(inventory.AssetMCPServer, scope, "kilocode:mcp:"+name)
		a.SourcePath = path
		a.SourceHash = sourceHash
		a.Metadata = map[string]any{
			"name":   name,
			"kind":   "mcp_server",
			"source": configName,
		}
		assets = append(assets, a)
	}
	return assets
}
