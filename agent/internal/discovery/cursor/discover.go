// Package cursor 实现 Cursor 的只读资产发现：cursor-agent 安装、用户级
// hooks.json 与 mcp.json、extensions 清单、项目 .cursor/rules、项目 mcp.json
// 与 AGENTS.md。敏感凭证值（env/header/token 值）绝不采集；规则、MCP 配置与
// 指令文件只作为来源证据记录哈希和元数据，不上传正文。
package cursor

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const (
	productID      = "cursor"
	adapterVersion = "0.1.0"
	versionTimeout = 3 * time.Second
	versionMaxLen  = 64
)

// Options 提供发现所需的根目录。形如 lookPath/runVersion/systemPaths 的
// 未导出字段仅供测试注入，生产环境保持零值即可。
type Options struct {
	Home       string
	Workspaces []string

	lookPath func(string) (string, error)
	// runVersion overrides running `cursor-agent --version` in tests.
	runVersion func(context.Context, string) ([]byte, error)
	// systemPaths overrides the absolute fallback install paths. nil uses the
	// platform defaults; an empty non-nil slice disables them (tests).
	systemPaths []string
	// binDirs overrides the user-level bin dirs from execpaths. nil uses the
	// platform defaults; an empty non-nil slice disables them (tests).
	binDirs []string
}

// Discover 扫描 Cursor 资产并返回快照。Complete 按来源汇总：文件不存在或未
// 安装 Cursor 属于“成功扫描且没有该资产”；只有存在但读取/解析失败、扩展缺少
// 清单或版本探测失败才使扫描不完整，避免 Backend 据此推断资产移除。
func Discover(ctx context.Context, opts Options) inventory.Snapshot {
	if ctx == nil {
		ctx = context.Background()
	}
	now := time.Now().UTC()

	scans := []func() ([]inventory.Asset, bool){
		func() ([]inventory.Asset, bool) { return discoverInstall(ctx, opts) },
		func() ([]inventory.Asset, bool) { return discoverHooksFile(opts) },
		func() ([]inventory.Asset, bool) { return discoverMCP(opts) },
		func() ([]inventory.Asset, bool) { return discoverExtensions(opts) },
		func() ([]inventory.Asset, bool) { return discoverRules(opts) },
		func() ([]inventory.Asset, bool) { return discoverAgentsMD(opts) },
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
		assets[i].ObservedAt = now
	}
	return inventory.Snapshot{
		ScanID:      "cursor-" + now.Format("20060102T150405"),
		SourceScope: productID,
		Complete:    complete,
		Assets:      assets,
		ObservedAt:  now,
	}
}

func cursorHomeFor(opts Options) string {
	if opts.Home == "" {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, ".cursor")
	}
	return filepath.Join(opts.Home, ".cursor")
}
