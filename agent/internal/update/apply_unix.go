//go:build !windows

package update

import (
	"fmt"
	"os"
	"time"
)

// applyNewBinary replaces the running executable atomically on Unix. A running
// binary can be unlinked, so backup + rename is safe; the pending marker is
// confirmed after the service restarts.
func (i *Installer) applyNewBinary(newPath string, o Offer, current string) error {
	if err := i.backupCurrent(); err != nil {
		return &StageError{Stage: StageBackup, Err: err}
	}
	if err := os.Rename(newPath, i.ExePath); err != nil {
		return &StageError{Stage: StageReplace, Err: err}
	}
	pending := Pending{
		JobID:           o.JobID,
		Version:         o.Version,
		PreviousVersion: current,
		CreatedAt:       time.Now().UTC(),
	}
	if err := writePending(i.pendingPath(), pending); err != nil {
		if restoreErr := i.restorePrevious(); restoreErr != nil {
			return &StageError{Stage: StagePending, Err: fmt.Errorf("%w；且恢复旧版本失败: %v", err, restoreErr)}
		}
		return &StageError{Stage: StagePending, Err: err}
	}
	return nil
}
