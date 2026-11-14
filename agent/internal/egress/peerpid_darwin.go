//go:build darwin

package egress

import "syscall"

// Darwin does not export these in the syscall package of every Go release.
const (
	solLocal     = 0x0000
	localPeerPID = 0x0002
)

// peerPIDFromFD uses LOCAL_PEERPID on an accepted loopback socket.
func peerPIDFromFD(fd int) int {
	pid, err := syscall.GetsockoptInt(fd, solLocal, localPeerPID)
	if err != nil {
		return 0
	}
	return pid
}
