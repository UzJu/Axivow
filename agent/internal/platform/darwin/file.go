//go:build darwin

package darwin

import (
	"context"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

// WatchFiles 使用跨平台轮询实现（StartPollingWatcher），不是 FSEvents。
//
// FSEvents 需要额外的目录访问授权/API 接入，并只报告目录树变化且可能合并或丢
// 事件；即使接入也必须周期对账。当前轮询只报告 path hash/操作/时间，不读取文件
// 内容，也不提供触发 PID；根目录不可读时返回 permission_denied。能力声明
// （CapabilitiesForOS）与这里保持一致。
func (*Probe) WatchFiles(ctx context.Context, opts platform.WatchOptions, onChange func(platform.FileEvent)) (platform.Watcher, error) {
	return platform.StartPollingWatcher(ctx, opts, onChange)
}
