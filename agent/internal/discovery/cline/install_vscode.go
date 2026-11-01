package cline

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const vscodeExtensionID = "saoudrizwan.claude-dev"

// vscodeVariant 描述 VS Code 系产品在用户目录下的扩展目录（相对 home）。
// Cursor / Windsurf / VSCodium / Insiders 使用同一个 Marketplace 扩展 ID。
type vscodeVariant struct {
	key string
	dir string
}

var vscodeVariants = []vscodeVariant{
	{key: "code", dir: ".vscode"},
	{key: "insiders", dir: ".vscode-insiders"},
	{key: "cursor", dir: ".cursor"},
	{key: "windsurf", dir: ".windsurf"},
	{key: "vscodium", dir: ".vscode-oss"},
}

// vscodeExtensionEntry 是 extensions.json 中与发现相关的字段。
// location 在旧版 VS Code 中是字符串，新版是 {"path": "..."} 对象。
type vscodeExtensionEntry struct {
	Identifier struct {
		ID string `json:"id"`
	} `json:"identifier"`
	Version          string          `json:"version"`
	Location         json.RawMessage `json:"location"`
	RelativeLocation string          `json:"relativeLocation"`
}

// discoverVSCodeInstalls 扫描五个 VS Code 系变体：extensions.json 优先，目录名回退。
func discoverVSCodeInstalls(env *environment) ([]inventory.Asset, bool) {
	complete := true
	var assets []inventory.Asset
	for _, variant := range vscodeVariants {
		dir := filepath.Join(env.opts.Home, variant.dir, "extensions")
		asset, found, ok := scanVSCodeExtensions(env, variant, dir)
		if !ok {
			complete = false
		}
		if found {
			assets = append(assets, asset)
		}
	}
	return assets, complete
}

func scanVSCodeExtensions(env *environment, variant vscodeVariant, dir string) (inventory.Asset, bool, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return inventory.Asset{}, false, true
		}
		return inventory.Asset{}, false, false
	}

	complete := true
	if data, err := fsread.ReadFile(filepath.Join(dir, "extensions.json")); err == nil {
		entry, parseErr := findExtensionEntry(data)
		switch {
		case parseErr != nil:
			complete = false
		case entry != nil:
			installPath := extensionInstallPath(dir, entry)
			return vscodeAsset(env, variant, installPath, entry.Version, "extensions_json"), true, complete
		}
	} else if !os.IsNotExist(err) {
		complete = false
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if version, ok := extensionDirVersion(entry.Name()); ok {
			return vscodeAsset(env, variant, filepath.Join(dir, entry.Name()), version, "extensions_dir"), true, complete
		}
	}
	return inventory.Asset{}, false, complete
}

func findExtensionEntry(data []byte) (*vscodeExtensionEntry, error) {
	var entries []vscodeExtensionEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	for i := range entries {
		if entries[i].Identifier.ID == vscodeExtensionID {
			return &entries[i], nil
		}
	}
	return nil, nil
}

func extensionInstallPath(dir string, entry *vscodeExtensionEntry) string {
	if len(entry.Location) > 0 {
		var plain string
		if err := json.Unmarshal(entry.Location, &plain); err == nil && plain != "" {
			return absoluteOrJoin(dir, plain)
		}
		var object struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(entry.Location, &object); err == nil && object.Path != "" {
			return absoluteOrJoin(dir, object.Path)
		}
	}
	if entry.RelativeLocation != "" {
		return absoluteOrJoin(dir, entry.RelativeLocation)
	}
	return filepath.Join(dir, vscodeExtensionID+"-"+entry.Version)
}

func absoluteOrJoin(base, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(base, path)
}

// extensionDirVersion 从 saoudrizwan.claude-dev-<version>[-<platform>] 目录名提取版本。
func extensionDirVersion(name string) (string, bool) {
	prefix := vscodeExtensionID + "-"
	if !strings.HasPrefix(name, prefix) {
		return "", false
	}
	version := strings.TrimPrefix(name, prefix)
	if i := strings.IndexByte(version, '-'); i > 0 {
		version = version[:i]
	}
	if version == "" || !strings.ContainsAny(version, "0123456789") {
		return "", false
	}
	return version, true
}

func vscodeAsset(env *environment, variant vscodeVariant, installPath, version, source string) inventory.Asset {
	key := "cline:install:vscode:" + variant.key + ":" + shortFingerprint(env.opts.Home)
	a := newProductAsset(inventory.AssetAgent, key)
	a.SourcePath = installPath
	a.ProductVersion = version
	metadata := map[string]any{
		"surface":        "vs-code",
		"variant":        variant.key,
		"extension_id":   vscodeExtensionID,
		"install_path":   installPath,
		"extensions_dir": filepath.Join(env.opts.Home, variant.dir, "extensions"),
		"installation":   "marketplace",
	}
	if version == "" {
		metadata["version_source"] = "unknown"
		metadata["version_unparsed"] = true
	} else {
		metadata["version_source"] = source
	}
	a.Metadata = metadata
	return a
}
