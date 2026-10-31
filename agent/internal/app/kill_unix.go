//go:build !windows

package app

import (
	"os"
	"syscall"
	"time"
)

// terminateProcess sends SIGTERM, waits briefly for the process to exit and
// escalates to SIGKILL. It returns nil once the process is gone.
func terminateProcess(p *os.Process) error {
	if err := p.Signal(syscall.SIGTERM); err != nil {
		return err
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := p.Signal(syscall.Signal(0)); err != nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return p.Kill()
}
