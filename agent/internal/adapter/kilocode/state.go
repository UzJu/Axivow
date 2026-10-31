package kilocode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// pluginMarker identifies Axivow-owned plugin files. Install must refuse to
	// overwrite any file without this marker; uninstall only removes owned files.
	pluginMarker         = "managed-by: axivow"
	installStateFileName = "kilocode-install.json"
	runtimeStateFileName = "kilocode-runtime.json"
)

// ProductStatePath is the Axivow-owned install marker file for Kilo. It lives in
// the Agent state directory, never in Kilo's own configuration.
func ProductStatePath(stateDir string) string {
	if strings.TrimSpace(stateDir) == "" {
		return ""
	}
	return filepath.Join(stateDir, installStateFileName)
}

// RuntimeStatePath is the plugin heartbeat written by the Kilo hook handler.
func RuntimeStatePath(stateDir string) string {
	if strings.TrimSpace(stateDir) == "" {
		return ""
	}
	return filepath.Join(stateDir, runtimeStateFileName)
}

// SettingsPath is always empty: Axivow never modifies Kilo's own configuration.
func SettingsPath() string { return "" }

// Installed reports whether path is an Axivow-owned Kilo plugin. The marker must
// appear on the first line, matching the installer's generated header.
func Installed(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	firstLine := string(data)
	if index := strings.IndexByte(firstLine, '\n'); index >= 0 {
		firstLine = firstLine[:index]
	}
	return strings.Contains(firstLine, pluginMarker)
}

// runtimeHeartbeat is the subset of kilocode-runtime.json capability reporting
// needs. The hook handler (later task) owns the full heartbeat payload.
type runtimeHeartbeat struct {
	LastEventAt time.Time `json:"last_event_at"`
}

func readRuntimeHeartbeat(path string) (runtimeHeartbeat, error) {
	var heartbeat runtimeHeartbeat
	if strings.TrimSpace(path) == "" {
		return heartbeat, os.ErrNotExist
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return heartbeat, err
	}
	if err := json.Unmarshal(data, &heartbeat); err != nil {
		return runtimeHeartbeat{}, err
	}
	return heartbeat, nil
}

// heartbeatFresh reports whether the plugin was observed within the freshness
// window. A missing heartbeat, or one dated more than a minute in the future
// (beyond clock skew), is not treated as fresh.
func heartbeatFresh(heartbeat runtimeHeartbeat, now time.Time) bool {
	if heartbeat.LastEventAt.IsZero() {
		return false
	}
	age := now.Sub(heartbeat.LastEventAt)
	return age <= 5*time.Minute && age >= -time.Minute
}
