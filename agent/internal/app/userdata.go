package app

import (
	"errors"
	"os"
	"path/filepath"
)

// userRuntimePaths lists the Axivow-owned per-user runtime files written by the
// Hook/Helper under <home>/.axivow. Files a user may keep there (agent.yaml,
// other tools' state) are deliberately absent: uninstall only removes what
// Axivow itself created.
func userRuntimePaths(home string) []string {
	base := filepath.Join(home, ".axivow")
	return []string{
		filepath.Join(base, "events.jsonl"),
		filepath.Join(base, "sessions"),
		filepath.Join(base, "identity"),
		filepath.Join(base, "judge-bridge.json"),
	}
}

// RemoveUserRuntimeFiles removes the Axivow-owned runtime files under
// <home>/.axivow: the per-user event spool, native-session PID records and
// identity material. It never deletes the .axivow directory itself or unknown
// files inside it, and missing paths are not an error.
func RemoveUserRuntimeFiles(home string) error {
	if home == "" {
		return nil
	}
	var errs []error
	for _, path := range userRuntimePaths(home) {
		if err := os.RemoveAll(path); err != nil && !os.IsNotExist(err) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
