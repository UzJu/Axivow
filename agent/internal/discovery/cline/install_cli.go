package cline

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/discovery/execpaths"
	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

// Package roots and shims are separate evidence. A global package version
// cannot be attributed to a PATH entry unless the entry resolves into it.
func discoverCLIInstall(env *environment) ([]inventory.Asset, bool) {
	opts := env.opts
	lookPath := opts.lookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	path, err := lookPath("cline")
	complete := err == nil || errors.Is(err, exec.ErrNotFound)
	candidates := opts.moduleCandidates
	if candidates == nil {
		goos := opts.GOOS
		if goos == "" {
			goos = runtime.GOOS
		}
		candidates = cliModuleCandidates(opts.Home, goos)
	}
	resolvedModule := resolveNodeModule(path)
	candidates = append(append([]string{}, candidates...), resolvedModule)
	var assets []inventory.Asset
	seen := map[string]bool{}
	for _, dir := range candidates {
		if dir == "" {
			continue
		}
		canonical, err := filepath.EvalSymlinks(dir)
		if err != nil {
			if !os.IsNotExist(err) {
				complete = false
			}
			continue
		}
		key := canonicalClineKey(canonical)
		if seen[key] {
			continue
		}
		seen[key] = true
		version, source, readable, exists := readPackageVersionIfExists(filepath.Join(canonical, "package.json"))
		if !exists {
			continue
		}
		if !readable {
			complete = false
			continue
		}
		a := newProductAsset(inventory.AssetAgent, "cline:install:cli:"+shortFingerprint(key))
		a.SourcePath, a.ProductVersion = canonical, version
		a.Metadata = map[string]any{"surface": "cli", "command": "cline", "install_path": canonical, "canonical_install_path": canonical,
			"version_source": source, "identity_source": "npm-manifest", "installation": "npm_global"}
		assets = append(assets, a)
	}
	if path != "" && resolvedModule == "" {
		a := newProductAsset(inventory.AssetAgent, "cline:install:cli:"+shortFingerprint(opts.Home))
		a.SourcePath = path
		a.Metadata = map[string]any{"surface": "cli", "command": "cline", "install_path": path, "identity_source": "adapter-install-location", "version_source": "unknown"}
		assets = append(assets, a)
	}
	return assets, complete
}

func readPackageVersionIfExists(path string) (version, source string, readable, exists bool) {
	data, err := fsread.ReadFileLimit(path, 128<<10)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "", false, false
		}
		return "", "", false, true
	}
	var pkg struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return "", "", false, true
	}
	if pkg.Name != "cline" {
		return "", "", false, false
	}
	version = agentruntime.VersionText(pkg.Version)
	if version == "" {
		return "", "unknown", true, true
	}
	return version, "package_json", true, true
}

// cliModuleCandidates 列出可能的 cline 包目录。全局 node_modules 根目录由
// 共享 execpaths 统一枚举（含 Windows AppData 下的 npm/pnpm/yarn 位置）。
func cliModuleCandidates(home, goos string) []string {
	roots := execpaths.NodeModuleRoots(home, goos)
	dirs := make([]string, 0, len(roots))
	for _, root := range roots {
		dirs = append(dirs, filepath.Join(root, "cline"))
	}
	return dirs
}

// resolveNodeModule 把 npm bin 符号链接解析回 node_modules/cline 目录。
func resolveNodeModule(path string) string {
	if !filepath.IsAbs(path) {
		return ""
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	slash := filepath.ToSlash(resolved)
	const marker = "/node_modules/cline/"
	if i := strings.Index(slash, marker); i >= 0 {
		return filepath.FromSlash(slash[:i+len(marker)-1])
	}
	return ""
}

func canonicalClineKey(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}
