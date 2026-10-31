package windows

import (
	"encoding/binary"
	"net"
	"testing"
)

// ipv4Raw 按 Windows MIB 表的小端 DWORD 表示构造 IPv4 地址。
func ipv4Raw(a, b, c, d byte) uint32 {
	return uint32(a) | uint32(b)<<8 | uint32(c)<<16 | uint32(d)<<24
}

// portRaw 按 Windows MIB 表要求交换端口高低字节。
func portRaw(port uint16) uint32 {
	return uint32(port>>8 | port<<8)
}

func putTCPRowV4(row []byte, state, localAddr, localPort, remoteAddr, remotePort, pid uint32) {
	binary.LittleEndian.PutUint32(row[0:], state)
	binary.LittleEndian.PutUint32(row[4:], localAddr)
	binary.LittleEndian.PutUint32(row[8:], localPort)
	binary.LittleEndian.PutUint32(row[12:], remoteAddr)
	binary.LittleEndian.PutUint32(row[16:], remotePort)
	binary.LittleEndian.PutUint32(row[20:], pid)
}

func putTCPRowV6(row []byte, state uint32, local net.IP, localPort uint32, remote net.IP, remotePort, pid uint32) {
	copy(row[0:16], local.To16())
	binary.LittleEndian.PutUint32(row[20:], localPort)
	copy(row[24:40], remote.To16())
	binary.LittleEndian.PutUint32(row[44:], remotePort)
	binary.LittleEndian.PutUint32(row[48:], state)
	binary.LittleEndian.PutUint32(row[52:], pid)
}

func putUDPRowV4(row []byte, localAddr, localPort, pid uint32) {
	binary.LittleEndian.PutUint32(row[0:], localAddr)
	binary.LittleEndian.PutUint32(row[4:], localPort)
	binary.LittleEndian.PutUint32(row[8:], pid)
}

func putUDPRowV6(row []byte, local net.IP, localPort, pid uint32) {
	copy(row[0:16], local.To16())
	binary.LittleEndian.PutUint32(row[20:], localPort)
	binary.LittleEndian.PutUint32(row[24:], pid)
}

func tableBuffer(rows int, rowSize int) []byte {
	buffer := make([]byte, tableHeaderSize+rows*rowSize)
	binary.LittleEndian.PutUint32(buffer[:tableHeaderSize], uint32(rows))
	return buffer
}

func TestParseTCPTableIPv4(t *testing.T) {
	data := tableBuffer(2, sizeTCPRowIPv4)
	putTCPRowV4(data[tableHeaderSize:], 2, ipv4Raw(0, 0, 0, 0), portRaw(8080), 0, 0, 100)
	putTCPRowV4(data[tableHeaderSize+sizeTCPRowIPv4:], 5, ipv4Raw(127, 0, 0, 1), portRaw(5000), ipv4Raw(93, 184, 216, 34), portRaw(443), 200)

	sockets := parseTCPTable(data, false)
	if len(sockets) != 2 {
		t.Fatalf("解析出 %d 个 socket，期望 2 个: %+v", len(sockets), sockets)
	}
	listen := sockets[0]
	if listen.Protocol != "tcp" || listen.LocalAddr != "0.0.0.0:8080" || listen.State != "LISTEN" || listen.PID != 100 {
		t.Errorf("监听 socket 解析错误: %+v", listen)
	}
	if listen.RemoteAddr != "0.0.0.0:0" {
		t.Errorf("监听 socket 远端地址应为 0.0.0.0:0，实际 %q", listen.RemoteAddr)
	}
	established := sockets[1]
	if established.LocalAddr != "127.0.0.1:5000" || established.RemoteAddr != "93.184.216.34:443" ||
		established.State != "ESTABLISHED" || established.PID != 200 {
		t.Errorf("已建立连接解析错误: %+v", established)
	}
}

func TestParseTCPTableIPv6(t *testing.T) {
	data := tableBuffer(1, sizeTCPRowIPv6)
	putTCPRowV6(data[tableHeaderSize:], 5, net.ParseIP("::1"), portRaw(8080), net.ParseIP("::2"), portRaw(443), 321)

	sockets := parseTCPTable(data, true)
	if len(sockets) != 1 {
		t.Fatalf("解析出 %d 个 socket，期望 1 个: %+v", len(sockets), sockets)
	}
	socket := sockets[0]
	if socket.LocalAddr != "[::1]:8080" || socket.RemoteAddr != "[::2]:443" ||
		socket.State != "ESTABLISHED" || socket.PID != 321 || socket.Protocol != "tcp" {
		t.Errorf("IPv6 TCP 解析错误: %+v", socket)
	}
}

func TestParseUDPTableIPv4(t *testing.T) {
	data := tableBuffer(1, sizeUDPRowIPv4)
	putUDPRowV4(data[tableHeaderSize:], ipv4Raw(0, 0, 0, 0), portRaw(5353), 777)

	sockets := parseUDPTable(data, false)
	if len(sockets) != 1 {
		t.Fatalf("解析出 %d 个 socket，期望 1 个: %+v", len(sockets), sockets)
	}
	socket := sockets[0]
	if socket.Protocol != "udp" || socket.LocalAddr != "0.0.0.0:5353" || socket.State != "UNCONN" || socket.PID != 777 {
		t.Errorf("IPv4 UDP 解析错误: %+v", socket)
	}
}

func TestParseUDPTableIPv6(t *testing.T) {
	data := tableBuffer(1, sizeUDPRowIPv6)
	putUDPRowV6(data[tableHeaderSize:], net.ParseIP("::1"), portRaw(5353), 888)

	sockets := parseUDPTable(data, true)
	if len(sockets) != 1 || sockets[0].LocalAddr != "[::1]:5353" || sockets[0].PID != 888 {
		t.Fatalf("IPv6 UDP 解析错误: %+v", sockets)
	}
}

func TestParseTablesMalformed(t *testing.T) {
	if sockets := parseTCPTable(nil, false); sockets != nil {
		t.Errorf("空缓冲区不应解析出 socket: %+v", sockets)
	}
	// 头部声明 1000 行，但缓冲区不足以容纳：按实际容量截断，不 panic。
	header := make([]byte, tableHeaderSize+sizeTCPRowIPv4)
	binary.LittleEndian.PutUint32(header[:], 1000)
	if sockets := parseTCPTable(header, false); len(sockets) != 1 {
		t.Errorf("截断缓冲区应只解析 1 行，实际 %d", len(sockets))
	}
	// 只有头部时没有行。
	if sockets := parseTCPTable(header[:tableHeaderSize], false); len(sockets) != 0 {
		t.Errorf("只有头部时不应解析出 socket: %+v", sockets)
	}
	if sockets := parseUDPTable([]byte{1, 2}, true); len(sockets) != 0 {
		t.Errorf("过短缓冲区不应解析出 socket: %+v", sockets)
	}
}

func TestDecodeWindowsPort(t *testing.T) {
	if got := decodeWindowsPort(portRaw(8080)); got != 8080 {
		t.Errorf("端口解码 = %d，期望 8080", got)
	}
	if got := decodeWindowsPort(portRaw(0)); got != 0 {
		t.Errorf("端口 0 解码 = %d", got)
	}
}

func TestDecodeWindowsIPv4(t *testing.T) {
	if got := decodeWindowsIPv4(ipv4Raw(127, 0, 0, 1)).String(); got != "127.0.0.1" {
		t.Errorf("IPv4 解码 = %q，期望 127.0.0.1", got)
	}
	if got := decodeWindowsIPv4(ipv4Raw(192, 168, 1, 10)).String(); got != "192.168.1.10" {
		t.Errorf("IPv4 解码 = %q，期望 192.168.1.10", got)
	}
}

func TestWindowsTCPStateName(t *testing.T) {
	cases := map[uint32]string{
		1:  "CLOSED",
		2:  "LISTEN",
		5:  "ESTABLISHED",
		11: "TIME_WAIT",
		99: "UNKNOWN(99)",
	}
	for state, want := range cases {
		if got := windowsTCPStateName(state); got != want {
			t.Errorf("state %d => %q，期望 %q", state, got, want)
		}
	}
}
