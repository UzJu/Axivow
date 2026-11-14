//go:build windows

package egress

import "os"

// replaceHostsFile writes the system hosts file in place. Renaming over the
// hosts file fails on Windows with Access denied because the DNS Client holds
// it open; truncating and rewriting is the reliable path.
func replaceHostsFile(path string, data []byte, mode os.FileMode) error {
	if info, err := os.Stat(path); err == nil {
		if info.Mode()&0o200 == 0 {
			_ = os.Chmod(path, info.Mode()|0o200)
		}
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}
