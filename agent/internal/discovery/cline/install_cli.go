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
)

// discoverCLIInstall 发现 npm 全局安装的 cline CLI：PATH 可执行文件与已知
// npm/alternate 全局目录并存时合并为一个安装资产，版本优先从 package.json 读取。
func discoverCLIInstall(env *environment) ([]inventory.Asset, bool) {
	complete := true

	lookPath := env.opts.lookPath
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	installPath := ""
	if path, err := lookPath("cline"); err == nil && path != "" {
		installPath = path
	} else if err != nil && !errors.Is(err, exec.ErrNotFound) {
		complete = false
	}

	modulePath, version, versionSource, ok := cliModuleVersion(env.opts)
	if !ok {
		complete = false
	}
	if installPath == "" {
		if modulePath == "" {
			return nil, complete
		}
		installPath = modulePath
	}
	if version == "" && modulePath == "" && installPath != "" {
		if resolved := resolveNodeModule(installPath); resolved != "" {
			modulePath = resolved
			version, versionSource, ok = readPackageVersion(filepath.Join(resolved, "package.json"))
			if !ok {
				complete = false
			}
		}
	}

	key := "cline:install:cli:" + shortFingerprint(env.opts.Home)
	a := newProductAsset(inventory.AssetAgent, key)
	a.SourcePath = installPath
	a.ProductVersion = version
	if versionSource == "" {
		versionSource = "unknown"
	}
	a.Metadata = map[string]any{
		"surface":        "cli",
		"command":        "cline",
		"install_path":   installPath,
		"module_path":    modulePath,
		"version_source": versionSource,
		"installation":   "npm_global",
	}
	return []inventory.Asset{a}, complete
}

// cliModuleVersion 依次检查 execpaths.NodeModuleRoots 给出的全局 node_modules
// 根目录（含 npm、nvm、fnm、pnpm），不维护本地目录列表。
// 返回的 ok=false 表示存在候选目录但 package.json 无法读取/解析。
func cliModuleVersion(opts Options) (modulePath, version, source string, ok bool) {
	candidates := opts.moduleCandidates
	if candidates == nil {
		goos := opts.GOOS
		if goos == "" {
			goos = runtime.GOOS
		}
		candidates = cliModuleCandidates(opts.Home, goos)
	}
	ok = true
	for _, dir := range candidates {
		v, s, readable, exists := readPackageVersionIfExists(filepath.Join(dir, "package.json"))
		if !exists {
			continue
		}
		if !readable {
			ok = false
			continue
		}
		return dir, v, s, ok
	}
	return "", "", "", ok
}

func readPackageVersion(path string) (version, source string, ok bool) {
	version, source, readable, exists := readPackageVersionIfExists(path)
	if !exists {
		return "", "unknown", false
	}
	return version, source, readable
}

func readPackageVersionIfExists(path string) (version, source string, readable, exists bool) {
	data, err := fsread.ReadFile(path)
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
	if pkg.Name != "" && pkg.Name != "cline" {
		return "", "", false, false
	}
	if pkg.Version == "" {
		return "", "unknown", true, true
	}
	return pkg.Version, "package_json", true, true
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
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return ""
	}
	slash := filepath.ToSlash(resolved)
	const marker = "node_modules/cline"
	if i := strings.Index(slash, marker); i >= 0 {
		return filepath.FromSlash(slash[:i+len(marker)])
	}
	return ""
}
