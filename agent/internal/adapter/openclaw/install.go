package openclaw

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// integrationState is the Axivow-owned marker for an OpenClaw integration.
// It records only what Axivow installed; OpenClaw's own configuration stays
// owned by OpenClaw and is patched through its CLI.
type integrationState struct {
	Product        string    `json:"product"`
	AdapterVersion string    `json:"adapter_version"`
	Home           string    `json:"home,omitempty"`
	Mode           string    `json:"mode"`
	InstalledAt    time.Time `json:"installed_at"`
}

// WriteIntegrationState writes (or refreshes) the Axivow-owned state file.
func WriteIntegrationState(path, home string) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(integrationState{
		Product:        productID,
		AdapterVersion: adapterVersion,
		Home:           filepath.Clean(home),
		Mode:           "discovery_only",
		InstalledAt:    time.Now().UTC(),
	}, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".openclaw-integration-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// RemoveIntegrationState removes only the Axivow-owned state file.
func RemoveIntegrationState(path string) error {
	if path == "" {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
