package cline

import (
	"runtime"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// InstallSurfaces 探测一个用户 home 下可确认的 Cline 安装表面。
//
// 只统计真正的安装证据：VS Code 系扩展、npm CLI、JetBrains 插件与 macOS
// Desktop。~/.cline 活动目录与 Hook 脚本不构成安装证据：产品卸载后它们仍可能
// 留在端点，旧版 Axivow 也会为未安装的产品写入 Hook。安装器据此决定是否写入
// Hook，避免为未安装产品创建配置。表面都未发现时返回可操作的原因。
func InstallSurfaces(home string) ([]string, string) {
	goos := runtime.GOOS
	env := &environment{opts: Options{Home: home, GOOS: goos}}
	scans := []func() ([]inventory.Asset, bool){
		func() ([]inventory.Asset, bool) { return discoverVSCodeInstalls(env) },
		func() ([]inventory.Asset, bool) { return discoverCLIInstall(env) },
		func() ([]inventory.Asset, bool) { return discoverJetBrainsInstalls(env) },
		func() ([]inventory.Asset, bool) { return discoverDesktopInstalls(env) },
	}
	seen := make(map[string]bool)
	var surfaces []string
	for _, scan := range scans {
		assets, _ := scan()
		for _, asset := range assets {
			surface, _ := asset.Metadata["surface"].(string)
			if surface == "" || seen[surface] {
				continue
			}
			seen[surface] = true
			surfaces = append(surfaces, surface)
		}
	}
	if len(surfaces) > 0 {
		return surfaces, ""
	}
	return nil, "未发现 VS Code 系扩展、CLI、JetBrains 插件或 Desktop 安装"
}
