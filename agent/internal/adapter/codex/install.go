package codex

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// IntegrationState is the Axivow-owned record of a Codex integration. It never
// stores Codex's own trust material: trusted_hash is written only by Codex when
// the user reviews hooks, so trust_required stays true until that happens.
type IntegrationState struct {
	Product        string    `json:"product"`
	AdapterVersion string    `json:"adapter_version"`
	Home           string    `json:"home,omitempty"`
	Mode           string    `json:"mode"`
	TrustRequired  bool      `json:"trust_required"`
	HooksHash      string    `json:"hooks_hash,omitempty"`
	Integrity      string    `json:"integrity,omitempty"`
	InstalledAt    time.Time `json:"installed_at"`
}

// NewIntegrationState builds the state written after a successful hooks.json
// install. hooksHash is the expected managed-command fingerprint produced by
// ExpectedHooksHash.
func NewIntegrationState(home, hooksHash string) IntegrationState {
	return IntegrationState{
		Product:        productID,
		AdapterVersion: adapterVersion,
		Home:           filepath.Clean(home),
		Mode:           "hooks",
		TrustRequired:  true,
		HooksHash:      hooksHash,
		Integrity:      "ok",
		InstalledAt:    time.Now().UTC(),
	}
}

// WriteIntegrationState writes (or refreshes) the Axivow-owned state file with
// 0600 permissions via a same-directory temp file and rename.
func WriteIntegrationState(path string, state IntegrationState) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".codex-integration-*")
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
