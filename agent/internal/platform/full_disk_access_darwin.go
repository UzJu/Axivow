//go:build darwin

package platform

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// FullDiskAccessState describes whether the Agent can read TCC-protected user
// folders (Desktop/Documents/Downloads/Library caches).
type FullDiskAccessState string

const (
	FullDiskAccessGranted       FullDiskAccessState = "granted"
	FullDiskAccessDenied        FullDiskAccessState = "denied"
	FullDiskAccessUnknown       FullDiskAccessState = "unknown"
	FullDiskAccessNotApplicable FullDiskAccessState = "not_applicable"
)

// FullDiskAccess probes a few protected locations. A launchd daemon without
// Full Disk Access gets EPERM even as root, which is exactly the failure that
// hides project CLAUDE.md/Skill/MCP files under Desktop.
func FullDiskAccess(home string) (FullDiskAccessState, string) {
	candidates := []string{
		filepath.Join(home, "Desktop"),
		filepath.Join(home, "Documents"),
		filepath.Join(home, "Downloads"),
		filepath.Join(home, "Library", "Safari"),
		filepath.Join(home, "Library", "Messages"),
	}
	for _, path := range candidates {
		info, err := os.Stat(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			if errors.Is(err, fs.ErrPermission) {
				return FullDiskAccessDenied, fmt.Sprintf("%s: %v", path, err)
			}
			continue
		}
		if err := probePath(path, info.IsDir()); err != nil {
			if errors.Is(err, fs.ErrPermission) {
				return FullDiskAccessDenied, fmt.Sprintf("%s: %v", path, err)
			}
			continue
		}
		return FullDiskAccessGranted, path
	}
	return FullDiskAccessUnknown, "没有找到可探测的受保护目录"
}

func probePath(path string, dir bool) error {
	if !dir {
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		return file.Close()
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	// Reading the directory name list can succeed while file contents remain
	// protected; open one regular file to force the TCC decision.
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		file, err := os.Open(filepath.Join(path, entry.Name()))
		if err != nil {
			return err
		}
		return file.Close()
	}
	return nil
}
