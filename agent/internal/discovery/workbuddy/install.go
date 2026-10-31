package workbuddy

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// scanInstall 发现 WorkBuddy 桌面端安装证据与数据根。
// /Applications/WorkBuddy*.app（Windows 为 %LOCALAPPDATA%\Programs\WorkBuddy*）
// 只作为可检测到的安装路径；未安装属于成功的空发现。
func scanInstall(_ context.Context, opts Options) ([]inventory.Asset, bool) {
	complete := true
	var assets []inventory.Asset
	scope := scopedScope("workbuddy-install", opts.Home)

	for _, pattern := range installGlobs(opts) {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			complete = false
			continue
		}
		sort.Strings(matches)
		for _, app := range matches {
			a := newAsset(inventory.AssetAgent, scope, "workbuddy:install:app:"+shortFingerprint(app))
			a.AssetID = assetID(inventory.AssetAgent, a.SourceScope+":"+a.SourceKey)
			a.SourcePath = app
			meta := map[string]any{
				"surface":      "desktop",
				"kind":         "app",
				"install_path": app,
			}
			version, found, verr := readProductVersion(app)
			switch {
			case verr != nil:
				meta["version_error"] = verr.Error()
				complete = false
			case !found:
				// product.json 不存在不构成失败，只标记版本来源缺失。
				meta["version_source_missing"] = true
			case version == "":
				meta["version_unparsed"] = true
				complete = false
			default:
				a.ProductVersion = version
			}
			a.Metadata = meta
			assets = append(assets, a)
		}
	}

	for _, root := range dataRoots(opts.Home) {
		info, err := os.Stat(root)
		switch {
		case err == nil && info.IsDir():
			a := newDataRootAsset(root, scope)
			assets = append(assets, a)
		case err != nil && os.IsNotExist(err):
			// 数据根不存在：产品未安装或未使用，属于成功的空发现。
		case err != nil:
			complete = false
		default:
			// 数据根路径存在但不是目录，属于异常证据。
			assets = append(assets, brokenDataRootAsset(root, scope, inventory.PermissionUnsupported, "WorkBuddy 数据根不是目录"))
			complete = false
		}
	}
	return assets, complete
}

func newDataRootAsset(root, scope string) inventory.Asset {
	key := "workbuddy:install:data:" + filepath.Base(root)
	a := newAsset(inventory.AssetAgent, scope, key)
	a.AssetID = assetID(inventory.AssetAgent, a.SourceScope+":"+a.SourceKey)
	a.SourcePath = root
	a.Metadata = map[string]any{
		"surface":      "desktop",
		"kind":         "data_root",
		"install_path": root,
	}
	return a
}

func brokenDataRootAsset(root, scope string, state inventory.PermissionState, reason string) inventory.Asset {
	a := newDataRootAsset(root, scope)
	a.PermissionState = state
	a.Confidence = 0.5
	a.Metadata["reason"] = reason
	return a
}

// installGlobs 返回宿主安装证据的 glob。opts.installGlobs 非 nil 时由测试完全
// 控制，避免测试机真实安装影响结果。
func installGlobs(opts Options) []string {
	if opts.installGlobs != nil {
		return opts.installGlobs
	}
	goos := opts.goos
	if goos == "" {
		goos = runtime.GOOS
	}
	switch goos {
	case "darwin":
		return []string{"/Applications/WorkBuddy*.app"}
	case "windows":
		local := opts.localAppData
		if local == "" {
			// LOCALAPPDATA 是操作系统安装路径，不属于 Axivow 运行时配置。
			local = os.Getenv("LOCALAPPDATA")
		}
		if local == "" {
			return nil
		}
		return []string{filepath.Join(local, "Programs", "WorkBuddy*")}
	default:
		return nil
	}
}

// readProductVersion 从应用包内 cli/product.json 读取 genieVersion。
// found=false 表示这些候选文件都不存在（成功但无版本证据）。
func readProductVersion(app string) (version string, found bool, err error) {
	candidates := []string{
		filepath.Join(app, "Contents", "Resources", "app.asar.unpacked", "cli", "product.json"),
		filepath.Join(app, "resources", "app.asar.unpacked", "cli", "product.json"),
		filepath.Join(app, "cli", "product.json"),
	}
	for _, path := range candidates {
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			if os.IsNotExist(readErr) {
				continue
			}
			return "", false, readErr
		}
		var meta struct {
			GenieVersion string `json:"genieVersion"`
		}
		if jsonErr := json.Unmarshal(data, &meta); jsonErr != nil {
			return "", true, jsonErr
		}
		return strings.TrimSpace(meta.GenieVersion), true, nil
	}
	return "", false, nil
}
