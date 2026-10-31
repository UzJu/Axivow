package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// SavePolicy persists the verified platform policy so the short-lived hook
// subcommand can read it. The file is written atomically with 0600 mode.
func SavePolicy(path string, p Policy) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".policy-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// LoadPolicy reads the cached policy. A missing or invalid cache yields the
// default observe policy, which never changes behavior.
func LoadPolicy(path string) Policy {
	data, err := os.ReadFile(path)
	if err != nil {
		return DefaultObservePolicy()
	}
	var p Policy
	if err := json.Unmarshal(data, &p); err != nil {
		return DefaultObservePolicy()
	}
	if p.Mode != ModeObserve && p.Mode != ModeBlock {
		return DefaultObservePolicy()
	}
	return p
}
