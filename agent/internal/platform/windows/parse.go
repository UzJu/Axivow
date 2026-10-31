package windows

import (
	"encoding/binary"
	"fmt"
	"net"
	"strconv"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

// Windows IP Helper 表结构在 64 位与 32 位下都是 DWORD 对齐的固定布局，
// 因此可以直接按字节偏移解析，无需 cgo 或结构体 unsafe 转换。这里只保留纯函数，
// 使其可以在非 Windows 平台（如 macOS CI）上单测。
const (
	// MIB_TCPROW_OWNER_PID：state、localAddr、localPort、remoteAddr、remotePort、pid。
	sizeTCPRowIPv4 = 24
	// MIB_TCP6ROW_OWNER_PID：localAddr[16]、scope、localPort、remoteAddr[16]、
	// scope、remotePort、state、pid。
	sizeTCPRowIPv6 = 56
	// MIB_UDPROW_OWNER_PID：localAddr、localPort、pid。
	sizeUDPRowIPv4 = 12
	// MIB_UDP6ROW_OWNER_PID：localAddr[16]、scope、localPort、pid。
	sizeUDPRowIPv6 = 28

	tableHeaderSize = 4 // DWORD dwNumEntries
)

// parseTCPTable 解析 GetExtendedTcpTable(TCP_TABLE_OWNER_PID_ALL) 返回的
// MIB_TCPTABLE_OWNER_PID / MIB_TCP6TABLE_OWNER_PID 缓冲区。
// 表在两次调用之间可能增长，调用方传入的长度可能不足以容纳声明的行数：此时按
// 实际可解析行数截断，绝不越界或 panic。
func parseTCPTable(data []byte, ipv6 bool) []platform.Socket {
	rowSize := sizeTCPRowIPv4
	if ipv6 {
		rowSize = sizeTCPRowIPv6
	}
	rows := tableRows(data, rowSize)
	if rows == 0 {
		return nil
	}
	sockets := make([]platform.Socket, 0, rows)
	for index := 0; index < rows; index++ {
		row := data[tableHeaderSize+index*rowSize:]
		socket := platform.Socket{Protocol: "tcp"}
		if ipv6 {
			socket.LocalAddr = formatWindowsAddr(net.IP(row[0:16]), binary.LittleEndian.Uint32(row[20:24]))
			socket.RemoteAddr = formatWindowsAddr(net.IP(row[24:40]), binary.LittleEndian.Uint32(row[44:48]))
			socket.State = windowsTCPStateName(binary.LittleEndian.Uint32(row[48:52]))
			socket.PID = int(binary.LittleEndian.Uint32(row[52:56]))
		} else {
			socket.LocalAddr = formatWindowsIPv4Addr(binary.LittleEndian.Uint32(row[4:8]), binary.LittleEndian.Uint32(row[8:12]))
			socket.RemoteAddr = formatWindowsIPv4Addr(binary.LittleEndian.Uint32(row[12:16]), binary.LittleEndian.Uint32(row[16:20]))
			socket.State = windowsTCPStateName(binary.LittleEndian.Uint32(row[0:4]))
			socket.PID = int(binary.LittleEndian.Uint32(row[20:24]))
		}
		sockets = append(sockets, socket)
	}
	return sockets
}

// parseUDPTable 解析 GetExtendedUdpTable(UDP_TABLE_OWNER_PID) 返回的
// MIB_UDPTABLE_OWNER_PID / MIB_UDP6TABLE_OWNER_PID 缓冲区。UDP 表没有连接状态，
// 这里统一标记为 UNCONN。
func parseUDPTable(data []byte, ipv6 bool) []platform.Socket {
	rowSize := sizeUDPRowIPv4
	if ipv6 {
		rowSize = sizeUDPRowIPv6
	}
	rows := tableRows(data, rowSize)
	if rows == 0 {
		return nil
	}
	sockets := make([]platform.Socket, 0, rows)
	for index := 0; index < rows; index++ {
		row := data[tableHeaderSize+index*rowSize:]
		socket := platform.Socket{Protocol: "udp", State: "UNCONN"}
		if ipv6 {
			socket.LocalAddr = formatWindowsAddr(net.IP(row[0:16]), binary.LittleEndian.Uint32(row[20:24]))
			socket.PID = int(binary.LittleEndian.Uint32(row[24:28]))
		} else {
			socket.LocalAddr = formatWindowsIPv4Addr(binary.LittleEndian.Uint32(row[0:4]), binary.LittleEndian.Uint32(row[4:8]))
			socket.PID = int(binary.LittleEndian.Uint32(row[8:12]))
		}
		sockets = append(sockets, socket)
	}
	return sockets
}

// tableRows 返回缓冲区实际能容纳的行数，并受头部声明行数约束。
func tableRows(data []byte, rowSize int) int {
	if len(data) < tableHeaderSize || rowSize <= 0 {
		return 0
	}
	declared := int(binary.LittleEndian.Uint32(data[:tableHeaderSize]))
	available := (len(data) - tableHeaderSize) / rowSize
	if declared > available {
		return available
	}
	if declared < 0 {
		return 0
	}
	return declared
}

// decodeWindowsPort 把 MIB 表中的端口 DWORD 还原为端口号。Windows 把端口按网络
// 字节序存放在低 16 位，因此需要交换两个字节。
func decodeWindowsPort(raw uint32) uint16 {
	port := uint16(raw & 0xFFFF)
	return port>>8 | port<<8
}

// decodeWindowsIPv4 把 MIB 表中的 IPv4 地址 DWORD 还原为 net.IP。
// 例如 127.0.0.1 在 DWORD 中为 0x0100007F。
func decodeWindowsIPv4(raw uint32) net.IP {
	return net.IPv4(byte(raw), byte(raw>>8), byte(raw>>16), byte(raw>>24))
}

func formatWindowsIPv4Addr(address, rawPort uint32) string {
	return net.JoinHostPort(decodeWindowsIPv4(address).String(), strconv.Itoa(int(decodeWindowsPort(rawPort))))
}

func formatWindowsAddr(address net.IP, rawPort uint32) string {
	return net.JoinHostPort(address.String(), strconv.Itoa(int(decodeWindowsPort(rawPort))))
}

// windowsTCPStateName 映射 MIB_TCP_STATE。
func windowsTCPStateName(state uint32) string {
	switch state {
	case 1:
		return "CLOSED"
	case 2:
		return "LISTEN"
	case 3:
		return "SYN_SENT"
	case 4:
		return "SYN_RCVD"
	case 5:
		return "ESTABLISHED"
	case 6:
		return "FIN_WAIT1"
	case 7:
		return "FIN_WAIT2"
	case 8:
		return "CLOSE_WAIT"
	case 9:
		return "CLOSING"
	case 10:
		return "LAST_ACK"
	case 11:
		return "TIME_WAIT"
	case 12:
		return "DELETE_TCB"
	default:
		return fmt.Sprintf("UNKNOWN(%d)", state)
	}
}
