//go:build linux

package egress

import "syscall"

// peerPIDFromFD uses SO_PEERCRED on an accepted loopback socket.
func peerPIDFromFD(fd int) int {
	cred, err := syscall.GetsockoptUcred(fd, syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	if err != nil {
		return 0
	}
	return int(cred.Pid)
}
