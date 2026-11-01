//go:build linux

package linux

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

// tcpStates 将 /proc/net 的十六进制状态码映射为常见名称。
var tcpStates = map[string]string{
	"01": "ESTABLISHED",
	"02": "SYN_SENT",
	"03": "SYN_RECV",
	"04": "FIN_WAIT1",
	"05": "FIN_WAIT2",
	"06": "TIME_WAIT",
	"07": "CLOSE",
	"08": "CLOSE_WAIT",
	"09": "LAST_ACK",
	"0A": "LISTEN",
	"0B": "CLOSING",
	"0C": "NEW_SYN_RECV",
}

type procNetSocket struct {
	socket platform.Socket
	inode  uint64
}

// ListSockets 解析 /proc/net/{tcp,tcp6,udp,udp6}，再按 socket inode 关联 PID。
// PID 关联需要读取 /proc/<pid>/fd，权限不足时只降低精度，不使枚举失败；
// /proc/net 全部不可读时返回 permission_denied 或 unsupported 语义，绝不把
// “没有权限/没有表”静默当作“没有连接”。
func (*Probe) ListSockets(ctx context.Context) ([]platform.Socket, error) {
	pidByInode, _ := scanSocketInodes(ctx)

	sockets := make([]platform.Socket, 0, 64)
	readable := 0
	var permErr error
	for _, source := range []struct{ path, protocol string }{
		{"/proc/net/tcp", "tcp"},
		{"/proc/net/tcp6", "tcp"},
		{"/proc/net/udp", "udp"},
		{"/proc/net/udp6", "udp"},
	} {
		found, err := readProcNet(source.path, source.protocol)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue // IPv6 或对应表可能未启用
			}
			if platform.IsPermissionDenied(err) {
				permErr = err
				continue
			}
			return nil, fmt.Errorf("读取 %s 失败: %w", source.path, err)
		}
		readable++
		for _, entry := range found {
			if pid, ok := pidByInode[entry.inode]; ok {
				entry.socket.PID = pid
			} else {
				// 内核 socket 或跨用户权限不足时无法关联 owning PID；不得按
				// “无进程”处理，显式标 coverage。
				entry.socket.Coverage = append(entry.socket.Coverage, platform.FieldCoverage{
					Path: "pid", State: platform.CoverageNotObserved, Reason: "无法读取 owning 进程 fd（内核 socket、进程已退出或权限不足）",
				})
			}
			if entry.socket.OSUserID == "" {
				entry.socket.Coverage = append(entry.socket.Coverage, platform.FieldCoverage{
					Path: "os_user_id", State: platform.CoverageNotObserved, Reason: "/proc/net 行缺少可解析的 UID 字段",
				})
			}
			sockets = append(sockets, entry.socket)
		}
	}
	if readable == 0 {
		if permErr != nil {
			return nil, fmt.Errorf("%w: /proc/net 不可读", platform.ErrPermissionDenied)
		}
		return nil, fmt.Errorf("%w: /proc/net/{tcp,tcp6,udp,udp6} 均不可读", platform.ErrUnsupported)
	}
	return sockets, nil
}

func readProcNet(path, protocol string) ([]procNetSocket, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	result := make([]procNetSocket, 0, 16)
	scanner := bufio.NewScanner(file)
	firstLine := true
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if firstLine {
			firstLine = false // 跳过表头
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 10 {
			continue
		}
		local, err := decodeProcNetAddr(fields[1])
		if err != nil {
			continue
		}
		remote, err := decodeProcNetAddr(fields[2])
		if err != nil {
			continue
		}
		inode, err := strconv.ParseUint(fields[9], 10, 64)
		if err != nil {
			continue
		}
		socket := platform.Socket{
			Protocol:   protocol,
			LocalAddr:  local,
			RemoteAddr: remote,
			State:      stateName(fields[3], protocol),
		}
		// 第 8 个字段（偏移 7）是 socket 的 UID；它描述内核中 socket 的所有者，
		// 是无需特权的稳定 OS 身份。
		if len(fields) > 7 {
			if _, err := strconv.ParseUint(fields[7], 10, 32); err == nil {
				socket.OSUserID = fields[7]
			}
		}
		result = append(result, procNetSocket{
			socket: socket,
			inode:  inode,
		})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

// decodeProcNetAddr 解析 /proc/net 的 `HEXADDR:HEXPORT`。IPv4 与 IPv6 都按
// 32 位小端字存储，需要逐字反转。
func decodeProcNetAddr(value string) (string, error) {
	hostHex, portHex, ok := strings.Cut(value, ":")
	if !ok {
		return "", errors.New("地址格式无效")
	}
	port, err := strconv.ParseUint(portHex, 16, 16)
	if err != nil {
		return "", err
	}
	raw, err := hex.DecodeString(hostHex)
	if err != nil {
		return "", err
	}
	switch len(raw) {
	case net.IPv4len:
		address := net.IPv4(raw[3], raw[2], raw[1], raw[0])
		return net.JoinHostPort(address.String(), strconv.FormatUint(port, 10)), nil
	case net.IPv6len:
		var address [net.IPv6len]byte
		for word := 0; word < 4; word++ {
			base := word * 4
			address[base+0] = raw[base+3]
			address[base+1] = raw[base+2]
			address[base+2] = raw[base+1]
			address[base+3] = raw[base+0]
		}
		return net.JoinHostPort(net.IP(address[:]).String(), strconv.FormatUint(port, 10)), nil
	default:
		return "", errors.New("地址长度未知")
	}
}

func stateName(code, protocol string) string {
	code = strings.ToUpper(code)
	if protocol == "udp" {
		switch code {
		case "01":
			return "ESTABLISHED"
		case "07":
			return "UNCONN"
		case "0A":
			return "LISTEN"
		}
	}
	if name, ok := tcpStates[code]; ok {
		return name
	}
	return "UNKNOWN(" + code + ")"
}

// scanSocketInodes 建立 socket inode → PID 映射。逐个进程读取 fd 链接，
// 无权限的进程直接跳过（PID 精度降级）。
func scanSocketInodes(ctx context.Context) (map[uint64]int, error) {
	inodes := make(map[uint64]int, 64)
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return inodes, err
	}
	const socketPrefix = "socket:["
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return inodes, err
		}
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		fdDir := filepath.Join("/proc", entry.Name(), "fd")
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			continue // 无权限：跳过该进程
		}
		for _, fd := range fds {
			link, err := os.Readlink(filepath.Join(fdDir, fd.Name()))
			if err != nil {
				continue
			}
			if !strings.HasPrefix(link, socketPrefix) || !strings.HasSuffix(link, "]") {
				continue
			}
			inode, err := strconv.ParseUint(link[len(socketPrefix):len(link)-1], 10, 64)
			if err != nil {
				continue
			}
			if _, exists := inodes[inode]; !exists {
				inodes[inode] = pid
			}
		}
	}
	return inodes, nil
}
