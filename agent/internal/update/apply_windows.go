//go:build windows

package update

import (
	"os"
	"os/exec"
	"syscall"
	"time"
)

// applyNewBinary cannot replace a running .exe. It stages the new binary,
// writes the pending marker and starts a detached updater copy that stops the
// service, swaps the files and starts the service again. Success is confirmed
// only after the new binary runs and ConsumePending sees the target version.
func (i *Installer) applyNewBinary(newPath string, o Offer, current string) error {
	binary, err := os.ReadFile(newPath)
	if err != nil {
		return &StageError{Stage: StageReplace, Err: err}
	}
	updater := i.ExePath + ".updater.exe"
	if err := os.WriteFile(updater, binary, 0o755); err != nil {
		return &StageError{Stage: StageReplace, Err: err}
	}
	pending := Pending{
		JobID:           o.JobID,
		Version:         o.Version,
		PreviousVersion: current,
		CreatedAt:       time.Now().UTC(),
	}
	if err := writePending(i.pendingPath(), pending); err != nil {
		_ = os.Remove(updater)
		return &StageError{Stage: StagePending, Err: err}
	}
	cmd := exec.Command(updater, "__apply-update",
		"--target", i.ExePath,
		"--new", newPath,
		"--previous", i.previousPath(),
		"--pending", i.pendingPath(),
	)
	// DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP: the updater must outlive the
	// service process it is replacing.
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008 | 0x00000200, HideWindow: true}
	if err := cmd.Start(); err != nil {
		_ = os.Remove(updater)
		_ = os.Remove(i.pendingPath())
		return &StageError{Stage: StageReplace, Err: err}
	}
	return nil
}
