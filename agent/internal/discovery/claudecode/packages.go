package claudecode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const (
	// maxNPMDependencies 限制每个 package.json 清单的依赖条目数。
	maxNPMDependencies = 500
	// maxNPXCacheEntries 限制 npx 缓存目录枚举数量。
	maxNPXCacheEntries = 200
)

// discoverProjectPackages 读取项目 package.json 与 package-lock/npm-shrinkwrap
// 中的直接依赖版本，以及 npx 缓存里的已安装包。只读取本地清单，不执行 npm/npx，
// 不联网，不采集脚本或环境变量值。依赖以现有 Plugin 资产承载，metadata.kind
// 标记为 npm_package，避免新增 AssetType 破坏现有 Backend schema。
func discoverProjectPackages(opts Options) ([]inventory.Asset, bool) {
	complete := true
	var assets []inventory.Asset

	for _, ws := range opts.Workspaces {
		got, ok := scanPackageRoot(ws, scopedScope("project-packages", ws), "project")
		assets = append(assets, got...)
		if !ok {
			complete = false
		}
	}

	got, ok := scanNPXCache(opts.Home)
	assets = append(assets, got...)
	if !ok {
		complete = false
	}
	return assets, complete
}

// scanPackageRoot 解析一个项目根目录下的 package.json 与锁文件。
func scanPackageRoot(root, scope, source string) ([]inventory.Asset, bool) {
	manifestPath := filepath.Join(root, "package.json")
	data, err := fsread.ReadFileLimit(manifestPath, fsread.DefaultMaxBytes)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return nil, false
	}
	var manifest struct {
		Name                 string            `json:"name"`
		Version              string            `json:"version"`
		Dependencies         map[string]string `json:"dependencies"`
		DevDependencies      map[string]string `json:"devDependencies"`
		OptionalDependencies map[string]string `json:"optionalDependencies"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		a := newAsset(inventory.AssetPlugin, scope, "npm:package")
		a.AssetID = assetID(inventory.AssetPlugin, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = manifestPath
		a.PermissionState = inventory.PermissionUnsupported
		a.Confidence = 0.5
		a.Metadata = map[string]any{
			"kind":   "npm_package_manifest",
			"source": source,
			"reason": "package.json 解析失败，可能不是合法 JSON",
		}
		return []inventory.Asset{a}, false
	}

	type declared struct {
		spec string
		dev  bool
	}
	declaredDeps := map[string]declared{}
	for name, spec := range manifest.Dependencies {
		declaredDeps[name] = declared{spec: spec}
	}
	for name, spec := range manifest.DevDependencies {
		if _, ok := declaredDeps[name]; !ok {
			declaredDeps[name] = declared{spec: spec, dev: true}
		}
	}
	for name, spec := range manifest.OptionalDependencies {
		if _, ok := declaredDeps[name]; !ok {
			declaredDeps[name] = declared{spec: spec}
		}
	}

	lockName, locked, lockErr := readPackageLock(root)
	lockState := "missing"
	if lockName != "" {
		lockState = "parsed"
	}
	if lockErr != nil {
		lockState = "unreadable"
	}

	names := make([]string, 0, len(declaredDeps))
	for name := range declaredDeps {
		names = append(names, name)
	}
	sort.Strings(names)
	truncated := false
	if len(names) > maxNPMDependencies {
		names = names[:maxNPMDependencies]
		truncated = true
	}

	manifestHash := hashBytes(data)
	var assets []inventory.Asset
	for _, name := range names {
		dep := declaredDeps[name]
		resolved := locked[name]
		version := resolved
		if version == "" {
			version = dep.spec
		}
		a := newAsset(inventory.AssetPlugin, scope, "npm:"+name)
		a.AssetID = assetID(inventory.AssetPlugin, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = manifestPath
		a.SourceHash = manifestHash
		a.Version = version
		meta := map[string]any{
			"kind":             "npm_package",
			"package":          name,
			"declared_spec":    dep.spec,
			"source":           source,
			"lockfile":         lockName,
			"lockfile_state":   lockState,
			"content_uploaded": false,
		}
		if resolved != "" {
			meta["resolved_version"] = resolved
		}
		if dep.dev {
			meta["dev"] = true
		}
		if manifest.Name != "" {
			meta["package_root"] = manifest.Name
		}
		if manifest.Version != "" {
			meta["package_root_version"] = manifest.Version
		}
		a.Metadata = meta
		assets = append(assets, a)
	}
	if truncated {
		// 超出上限不是读取失败，但必须让调用方知道清单被截断。
		return assets, false
	}
	return assets, lockErr == nil
}

// readPackageLock 读取 package-lock.json 或 npm-shrinkwrap.json，返回直接
// 依赖的已解析版本。lockfile v2/v3 使用 packages 映射，v1 使用 dependencies。
func readPackageLock(root string) (name string, versions map[string]string, err error) {
	versions = map[string]string{}
	for _, candidate := range []string{"package-lock.json", "npm-shrinkwrap.json"} {
		path := filepath.Join(root, candidate)
		data, readErr := fsread.ReadFileLimit(path, fsread.DefaultMaxBytes)
		if readErr != nil {
			if os.IsNotExist(readErr) {
				continue
			}
			return candidate, versions, readErr
		}
		var lock struct {
			Packages map[string]struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"packages"`
			Dependencies map[string]struct {
				Version string `json:"version"`
			} `json:"dependencies"`
		}
		if json.Unmarshal(data, &lock) != nil {
			return candidate, versions, errInvalidPackageLock
		}
		for key, entry := range lock.Packages {
			if !strings.HasPrefix(key, "node_modules/") {
				continue
			}
			idx := strings.LastIndex(key, "node_modules/")
			depName := key[idx+len("node_modules/"):]
			if depName == "" || (strings.Contains(depName, "/") && !strings.HasPrefix(depName, "@")) {
				continue
			}
			if entry.Version != "" {
				versions[depName] = entry.Version
			}
		}
		for depName, entry := range lock.Dependencies {
			if entry.Version != "" {
				if _, ok := versions[depName]; !ok {
					versions[depName] = entry.Version
				}
			}
		}
		return candidate, versions, nil
	}
	return "", versions, nil
}

var errInvalidPackageLock = &packageLockError{}

type packageLockError struct{}

func (*packageLockError) Error() string { return "锁文件解析失败，可能不是合法 JSON" }

// scanNPXCache 读取 ~/.npm/_npx/<hash>/package.json 中已安装的 npx 包版本；
// 只读取清单，绝不执行 npx。
func scanNPXCache(home string) ([]inventory.Asset, bool) {
	root := filepath.Join(home, ".npm", "_npx")
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true
		}
		return nil, false
	}
	scope := scopedScope("npx-cache", home)
	complete := true
	type npxPackage struct {
		spec string
		path string
	}
	seen := map[string]npxPackage{}
	count := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if count >= maxNPXCacheEntries {
			complete = false
			break
		}
		count++
		manifestPath := filepath.Join(root, entry.Name(), "package.json")
		data, readErr := fsread.ReadFileLimit(manifestPath, fsread.DefaultMaxBytes)
		if readErr != nil {
			if !os.IsNotExist(readErr) {
				complete = false
			}
			continue
		}
		var manifest struct {
			Dependencies map[string]string `json:"dependencies"`
		}
		if json.Unmarshal(data, &manifest) != nil {
			complete = false
			continue
		}
		names := make([]string, 0, len(manifest.Dependencies))
		for name := range manifest.Dependencies {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if _, ok := seen[name]; ok {
				continue
			}
			seen[name] = npxPackage{spec: manifest.Dependencies[name], path: manifestPath}
			if len(seen) > maxNPMDependencies {
				complete = false
				break
			}
		}
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	var assets []inventory.Asset
	for _, name := range names {
		pkg := seen[name]
		a := newAsset(inventory.AssetPlugin, scope, "npm:"+name)
		a.AssetID = assetID(inventory.AssetPlugin, a.SourceScope+":"+a.SourceKey)
		a.SourcePath = pkg.path
		a.Version = pkg.spec
		a.Metadata = map[string]any{
			"kind":             "npm_package",
			"package":          name,
			"declared_spec":    pkg.spec,
			"source":           "npx_cache",
			"content_uploaded": false,
		}
		assets = append(assets, a)
	}
	return assets, complete
}
