//go:build !darwin && !linux

package egress

import "net"

// PeerPID is unavailable on this platform; the proxy reports no process
// attribution rather than a guessed value.
func PeerPID(_ net.Conn) int { return 0 }
