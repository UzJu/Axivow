//go:build windows

package windows

import (
	"context"
	"fmt"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

// ListSockets 待实机实现：GetExtendedTcpTable / GetExtendedUdpTable
// （以及可选的 iphlpapi 进程所有权查询）。当前返回 ErrUnsupported。
func (*Probe) ListSockets(context.Context) ([]platform.Socket, error) {
	return nil, fmt.Errorf("%w: socket 枚举需实机实现 GetExtendedTcpTable/GetExtendedUdpTable", platform.ErrUnsupported)
}
