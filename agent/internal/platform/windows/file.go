//go:build windows

package windows

import (
	"context"
	"fmt"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

// WatchFiles 待实机实现：ReadDirectoryChangesW（overlapped + 完成端口或事件）。
// 当前返回 ErrUnsupported，避免把未验证的文件观察计为可用。
func (*Probe) WatchFiles(context.Context, platform.WatchOptions, func(platform.FileEvent)) (platform.Watcher, error) {
	return nil, fmt.Errorf("%w: 文件观察需实机实现 ReadDirectoryChangesW", platform.ErrUnsupported)
}
