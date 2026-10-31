//go:build windows

package windows

import (
	"context"
	"errors"
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

const (
	// TCP_TABLE_OWNER_PID_ALL 包含监听与已建立连接，并带 owning PID。
	tcpTableOwnerPIDAll = 5
	// UDP_TABLE_OWNER_PID 返回 UDP 端点及 owning PID。
	udpTableOwnerPID = 1

	afInet  = 2
	afInet6 = 23

	// tableMaxAttempts 限制表增长导致的重试次数，避免无限循环。
	tableMaxAttempts = 4
)

// iphlpapi.dll 懒加载：x/sys/windows 未封装 GetExtendedTcpTable/UdpTable，
// 这里按需解析符号，避免在进程启动时强依赖网络表 API。
var (
	iphlpapiDLL             = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetExtendedTCPTable = iphlpapiDLL.NewProc("GetExtendedTcpTable")
	procGetExtendedUDPTable = iphlpapiDLL.NewProc("GetExtendedUdpTable")
)

// ListSockets 采样 TCP/UDP（IPv4/IPv6）连接表。这是 GetExtendedTcpTable /
// GetExtendedUdpTable 的快照，不是逐连接事件审计；无权限读取的进程不会出现在
// 表中，属于已知覆盖缺口。IPv6 未启用时跳过对应表，不使整轮枚举失败。
func (*Probe) ListSockets(ctx context.Context) ([]platform.Socket, error) {
	sources := []struct {
		name  string
		proc  *windows.LazyProc
		af    uint32
		class uint32
		ipv6  bool
		udp   bool
	}{
		{"tcp", procGetExtendedTCPTable, afInet, tcpTableOwnerPIDAll, false, false},
		{"tcp6", procGetExtendedTCPTable, afInet6, tcpTableOwnerPIDAll, true, false},
		{"udp", procGetExtendedUDPTable, afInet, udpTableOwnerPID, false, true},
		{"udp6", procGetExtendedUDPTable, afInet6, udpTableOwnerPID, true, true},
	}

	sockets := make([]platform.Socket, 0, 128)
	var permErr, unsupportedErr error
	for _, source := range sources {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		data, err := queryTable(source.proc, source.af, source.class)
		if err != nil {
			switch {
			case platform.IsPermissionDenied(err):
				permErr = err
				continue
			case errors.Is(err, platform.ErrUnsupported), source.ipv6:
				// IPv6 未启用或系统不支持该表：记录缺口并继续。
				unsupportedErr = err
				continue
			default:
				return nil, fmt.Errorf("%s 表枚举失败: %w", source.name, err)
			}
		}
		if source.udp {
			sockets = append(sockets, parseUDPTable(data, source.ipv6)...)
		} else {
			sockets = append(sockets, parseTCPTable(data, source.ipv6)...)
		}
	}
	if len(sockets) == 0 {
		if permErr != nil {
			return nil, permErr
		}
		if unsupportedErr != nil {
			return nil, unsupportedErr
		}
	}
	return sockets, nil
}

// queryTable 调用 IP Helper 表函数：先用空缓冲区取所需大小，再按大小分配重试。
// 表可能在两次调用之间增长，返回 ERROR_INSUFFICIENT_BUFFER 时按新大小重试。
func queryTable(proc *windows.LazyProc, af, class uint32) ([]byte, error) {
	if err := proc.Find(); err != nil {
		return nil, fmt.Errorf("%w: 加载 iphlpapi 符号 %s 失败: %v", platform.ErrUnsupported, proc.Name, err)
	}

	var size uint32
	result, _, _ := proc.Call(0, uintptr(unsafe.Pointer(&size)), 0, uintptr(af), uintptr(class), 0)
	if result != 0 && result != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
		return nil, tableError(proc.Name, syscall.Errno(result))
	}
	for attempt := 0; attempt < tableMaxAttempts; attempt++ {
		if size == 0 {
			return nil, nil
		}
		buffer := make([]byte, size)
		result, _, _ = proc.Call(
			uintptr(unsafe.Pointer(&buffer[0])),
			uintptr(unsafe.Pointer(&size)),
			0,
			uintptr(af),
			uintptr(class),
			0,
		)
		switch result {
		case 0:
			if int(size) > len(buffer) {
				return nil, errors.New("网络表大小超出分配的缓冲区")
			}
			return buffer[:size], nil
		case uintptr(windows.ERROR_INSUFFICIENT_BUFFER):
			continue // 表在两次调用间增长，size 已被更新
		default:
			return nil, tableError(proc.Name, syscall.Errno(result))
		}
	}
	return nil, errors.New("网络表在多次重试期间持续变化")
}

func tableError(name string, err error) error {
	switch {
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		return fmt.Errorf("%w: %s: %v", platform.ErrPermissionDenied, name, err)
	case errors.Is(err, windows.ERROR_NOT_SUPPORTED), errors.Is(err, windows.ERROR_INVALID_PARAMETER):
		return fmt.Errorf("%w: %s: %v", platform.ErrUnsupported, name, err)
	default:
		return fmt.Errorf("%s 调用失败: %w", name, err)
	}
}
