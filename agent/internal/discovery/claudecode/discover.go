// Package claudecode 实现 Claude Code 资产发现：安装资产、Settings、MCP、Plugin、
// Skill、Prompt 与模型端点。敏感凭证值（env/header/token 值、API key、命令行中
// 明显的凭证参数）绝不采集；模型端点地址做归一化并去除 userinfo/query/fragment。
package claudecode

import (
	"context"
	"time"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const (
	productID      = "claude-code"
	adapterVersion = "0.1.0"
	// versionTimeout 限制执行 `claude --version` 的等待时间。
	versionTimeout = 3 * time.Second
	versionMaxLen  = 64
)

// Options 提供发现所需的根目录。Workspace 用于项目级设置与 Skill 扫描。
// 形如 lookPath/runVersion 的未导出字段仅供测试注入，生产环境保持零值即可。
type Options struct {
	Home       string
	Workspaces []string

	lookPath      func(string) (string, error)
	runVersion    func(context.Context, string) ([]byte, error)
	lookupEnv     func(string) (string, bool)
	surfaceProbes []surfaceProbe
	// jetbrainsRoots 覆盖 JetBrains 用户数据根目录；为零值时按当前 OS 解析。
	// 仅供测试注入合成目录，生产环境保持零值。
	jetbrainsRoots []string
}

// surfaceProbe 描述 Desktop/VS Code 系等运行表面的已知安装证据路径；
// JetBrains 需要枚举插件目录，由 discoverJetBrainsInstalls 单独处理。
type surfaceProbe struct {
	Surface  string
	Patterns []string
}

// Discover 扫描 Claude Code 资产并返回快照。Complete 按来源汇总：文件不存在
// 或未安装 Claude Code 属于“成功扫描且没有该资产”，不算失败；只有存在但读取失败、
// 解析失败、权限错误以及命令行版本读取失败才使扫描不完整，以便 Backend 不据此
// 推断资产移除。发现覆盖中的 not_found/unsupported 只体现在 Complete 与原因上，
// 不产生占位资产。
func Discover(ctx context.Context, opts Options) inventory.Snapshot {
	if ctx == nil {
		ctx = context.Background()
	}
	now := time.Now().UTC()
	// Project-level MCP, skills and instructions live in project directories.
	// Merge the paths Claude Code recorded in ~/.claude.json with configured
	// workspaces so a closed editor does not hide an existing project.
	opts.Workspaces = mergeWorkspaces(opts.Home, opts.Workspaces, claudeProjectWorkspaces(opts.Home))

	scans := []func() ([]inventory.Asset, bool){
		func() ([]inventory.Asset, bool) { return discoverInstall(ctx, opts) },
		func() ([]inventory.Asset, bool) { return discoverSettings(opts) },
		func() ([]inventory.Asset, bool) { return discoverProcessEndpoints(opts) },
		func() ([]inventory.Asset, bool) { return discoverMCP(opts) },
		func() ([]inventory.Asset, bool) { return discoverPlugins(opts) },
		func() ([]inventory.Asset, bool) { return discoverSkills(opts) },
		func() ([]inventory.Asset, bool) { return discoverPrompts(opts) },
	}

	complete := true
	var assets []inventory.Asset
	for _, scan := range scans {
		got, ok := scan()
		assets = append(assets, got...)
		if !ok {
			complete = false
		}
	}

	assets = dedupeAssets(assets)
	sortAssets(assets)
	for i := range assets {
		if assets[i].Metadata["claude_native_sha256"] == nil {
			assets[i].ObservedAt = now
		}
	}
	return inventory.Snapshot{
		ScanID:      "claudecode-" + now.Format("20060102T150405"),
		SourceScope: "claude-code",
		Complete:    complete,
		Assets:      assets,
		ObservedAt:  now,
	}
}
