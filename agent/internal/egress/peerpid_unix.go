//go:build darwin || linux

package egress

import (
	"net"
)

// PeerPID returns the process ID that opened a loopback connection. It is the
// proxy's only reliable process attribution; a zero means unavailable.
func PeerPID(conn net.Conn) int {
	tcp, ok := conn.(*net.TCPConn)
	if !ok {
		return 0
	}
	raw, err := tcp.SyscallConn()
	if err != nil {
		return 0
	}
	var pid int
	_ = raw.Control(func(fd uintptr) {
		pid = peerPIDFromFD(int(fd))
	})
	return pid
}
