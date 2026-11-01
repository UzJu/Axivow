package hermes

import (
	"os"
	"path/filepath"
	"strings"

	hermesadapter "github.com/UzJu/Axivow/agent/internal/adapter/hermes"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// discoverInstall 记录 Hermes CLI 安装表面与本地版本。只有可执行文件或
// ~/.hermes/hermes-agent 安装目录（git checkout）才算安装；仅有 ~/.hermes 配置
// 目录时不产出 AssetAgent，避免把配置存在误报成已安装。
//
// 版本不执行 `hermes --version`：该命令会执行 git ls-remote 等网络操作。改为
// 读取本地安装（adapter 的 LocalVersionAt：git describe、install-stamp.json、
// version_info、pyproject 等）。取不到版本时保留安装资产并写入 version_error，
// 同时让来源标记不完整。
func discoverInstall(opts Options) ([]inventory.Asset, bool) {
	binaryPath, binaryReason := resolveInstallBinary(opts)
	repoDir := filepath.Join(hermesadapter.HermesHome(opts.Home), "hermes-agent")
	repoPresent := dirExists(repoDir)
	if binaryPath == "" && !repoPresent {
		return nil, true
	}
	installPath := binaryPath
	if installPath == "" {
		installPath = repoDir
	}
	scope := scopedScope("hermes-install", opts.Home)
	a := newAsset(inventory.AssetAgent, scope, "hermes:install:cli")
	a.SourcePath = installPath
	meta := map[string]any{
		"surface":      "cli",
		"command":      "hermes",
		"install_path": installPath,
	}
	if repoPresent {
		meta["repo_path"] = repoDir
	}
	version, verr := detectInstallVersion(opts, repoDir)
	if version == "" {
		if verr == "" {
			verr = binaryReason
		}
		if verr == "" {
			verr = "无法从本地安装取得 Hermes 版本"
		}
		meta["version_error"] = verr
		a.Confidence = 0.5
		a.Metadata = meta
		return []inventory.Asset{a}, false
	}
	a.ProductVersion = version
	a.Metadata = meta
	return []inventory.Asset{a}, true
}

// resolveInstallBinary 返回要记录的 Hermes CLI 路径。注入的 lookPath 是权威
// 来源（测试不依赖宿主机安装）；生产路径复用 adapter 的 per-home 解析。
func resolveInstallBinary(opts Options) (string, string) {
	if opts.lookPath != nil {
		path, err := opts.lookPath("hermes")
		if err == nil && strings.TrimSpace(path) != "" {
			return path, ""
		}
		return "", "未在 PATH 中发现 Hermes CLI"
	}
	return hermesadapter.ResolveBinary(opts.Home)
}

// detectInstallVersion 读取本地安装的版本；测试可注入 repoDir 版本源。
func detectInstallVersion(opts Options, repoDir string) (string, string) {
	if opts.detectVersion != nil {
		return opts.detectVersion(repoDir)
	}
	return hermesadapter.LocalVersionAt(repoDir)
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
