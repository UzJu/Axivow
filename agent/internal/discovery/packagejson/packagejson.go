// Package packagejson 从本地 Node 包元数据读取产品版本。Agent 守护进程的 PATH
// 往往缺少 node，直接执行 Node CLI 的 --version 会失败；安装目录中的
// package.json 是同一安装的本地事实，可在不执行、不联网的前提下提供版本。
package packagejson

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/discovery/execpaths"
	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

type manifest struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// VersionFromBinary 返回与一个已解析 CLI 路径关联的最近 package.json 版本。
// 路径先做符号链接解析（例如 ~/.local/bin/kilo -> @kilocode/cli/bin/kilo），
// 再从该文件目录逐级向上查找最近的 package.json。找到但无法解析时返回原因，
// 不再继续向上，避免误读无关父目录的清单。函数不执行任何进程。
func VersionFromBinary(binaryPath string, names ...string) (version, manifestPath, reason string) {
	path := strings.TrimSpace(binaryPath)
	if path == "" {
		return "", "", "未提供 CLI 路径"
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", "", "无法解析 CLI 路径"
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return "", "", "CLI 路径不是可读文件"
	}
	dir := filepath.Dir(resolved)
	// npm shims are files beside node_modules, not links into the package.
	for _, name := range names {
		candidate := filepath.Join(dir, "node_modules", filepath.FromSlash(name), "package.json")
		if _, err := os.Stat(candidate); err == nil {
			return manifestVersion(candidate, name)
		}
	}
	start := dir
	for {
		candidate := filepath.Join(dir, "package.json")
		if _, err := os.Stat(candidate); err == nil {
			return manifestVersion(candidate, names...)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", "", "未在 " + start + " 及其上级目录找到 package.json"
}

// VersionFromNodeModules 在常见的全局 node_modules 根目录中按包名查找版本。
// 用于 CLI 入口只是 dispatcher（例如 ~/.qoder/entry/qoder）或二进制不是符号链接
// 的情况；找不到时返回原因。
func VersionFromNodeModules(home string, packageNames ...string) (version, manifestPath, reason string) {
	return versionFromNodeModulesAt(home, runtime.GOOS, packageNames...)
}

func versionFromNodeModulesAt(home, goos string, packageNames ...string) (version, manifestPath, reason string) {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	// Windows 的全局 npm 安装不在 POSIX 前缀下；共享 execpaths 已按平台
	// 枚举 AppData/nvm/pnpm/yarn 等根目录。
	roots := execpaths.NodeModuleRoots(home, goos)
	var reasons []string
	for _, root := range roots {
		for _, name := range packageNames {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			candidate := filepath.Join(root, filepath.FromSlash(name), "package.json")
			if _, err := os.Stat(candidate); err != nil {
				if !os.IsNotExist(err) {
					reasons = append(reasons, "无法读取 "+candidate)
				}
				continue
			}
			v, path, why := manifestVersion(candidate, name)
			if v != "" {
				return v, path, ""
			}
			if why != "" {
				reasons = append(reasons, why)
			}
		}
	}
	if len(reasons) > 0 {
		return "", "", strings.Join(reasons, "；")
	}
	return "", "", "未在常见 node_modules 目录发现包 " + strings.Join(packageNames, ", ")
}

// VersionFromManifest reads the installed package version with an optional identity check.
func VersionFromManifest(path string, names ...string) (string, string, string) {
	return manifestVersion(path, names...)
}

// DirFromBinary 返回与一个已解析 CLI 路径关联的包根目录，即最近的包含
// package.json 的目录。用于定位随包分发的资源（例如 OpenClaw 的 bundled
// Skill）；函数不执行任何进程。
func DirFromBinary(binaryPath string) (dir, reason string) {
	path := strings.TrimSpace(binaryPath)
	if path == "" {
		return "", "未提供 CLI 路径"
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil && resolved != "" {
		path = resolved
	}
	start := path
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		start = filepath.Dir(path)
	}
	for dir = start; ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, "package.json")); err == nil {
			return dir, ""
		}
		if parent := filepath.Dir(dir); parent == dir {
			break
		}
	}
	return "", "未在 " + start + " 及其上级目录找到 package.json"
}

// DirFromNodeModules 在常见的全局 node_modules 根目录中按包名查找包目录。
// 用于 CLI 入口是 dispatcher 或平台 shim（Windows .cmd）而非符号链接的情况。
func DirFromNodeModules(home string, packageNames ...string) (dir, reason string) {
	return dirFromNodeModulesAt(home, runtime.GOOS, packageNames...)
}

func dirFromNodeModulesAt(home, goos string, packageNames ...string) (dir, reason string) {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	roots := execpaths.NodeModuleRoots(home, goos)
	var reasons []string
	for _, root := range roots {
		for _, name := range packageNames {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			candidate := filepath.Join(root, filepath.FromSlash(name))
			manifest := filepath.Join(candidate, "package.json")
			if _, err := os.Stat(manifest); err != nil {
				if !os.IsNotExist(err) {
					reasons = append(reasons, "无法读取 "+manifest)
				}
				continue
			}
			return candidate, ""
		}
	}
	if len(reasons) > 0 {
		return "", strings.Join(reasons, "；")
	}
	return "", "未在常见 node_modules 目录发现包 " + strings.Join(packageNames, ", ")
}

// manifestVersion 读取一个 package.json 的 version 字段。
func manifestVersion(path string, names ...string) (version, manifestPath, reason string) {
	data, err := fsread.ReadFileLimit(path, 128<<10)
	if err != nil {
		return "", path, "无法读取 " + path
	}
	var m manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return "", path, "无法解析 " + path
	}
	if len(names) != 0 && !slices.Contains(names, m.Name) {
		return "", path, "包名与产品不匹配"
	}
	if v := agentruntime.VersionText(m.Version); v != "" {
		return v, path, ""
	}
	return "", path, path + " 缺少 version"
}
