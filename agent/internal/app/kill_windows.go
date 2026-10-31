//go:build windows

package app

import "os"

// terminateProcess terminates the process. Windows has no SIGTERM equivalent
// for arbitrary processes, so the Kill Switch reports this as a hard stop.
func terminateProcess(p *os.Process) error { return p.Kill() }
