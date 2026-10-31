//go:build darwin

package darwin

import (
	"context"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

// WatchFiles 使用跨平台轮询实现。FSEvents 需要额外授权且无法在纯 Go 骨架中
// 直接接入；轮询只报告 path hash/操作/时间，不读取文件内容，也不提供触发 PID。
// 根目录不可读时返回 permission_denied。
func (*Probe) WatchFiles(ctx context.Context, opts platform.WatchOptions, onChange func(platform.FileEvent)) (platform.Watcher, error) {
	return platform.StartPollingWatcher(ctx, opts, onChange)
}
