package kilocode

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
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

// runtimeHeartbeat 是 kilocode-runtime.json 的完整内容，能力探测和 Hook 处理器
// 共同读写。product 必须恒为 kilocode：其他产品的心跳文件不能冒充 Kilo 心跳。
type runtimeHeartbeat struct {
	Product          string    `json:"product"`
	LastEventAt      time.Time `json:"last_event_at"`
	PluginVersion    string    `json:"plugin_version,omitempty"`
	Surface          string    `json:"surface,omitempty"`
	PluginHash       string    `json:"plugin_hash,omitempty"`
	DroppedEvents    int       `json:"dropped_events"`
	FallbackFailures int       `json:"fallback_failures"`
}

var errHeartbeatProductMismatch = errors.New("kilocode 心跳 product 不匹配，视为 stale")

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
	if strings.TrimSpace(heartbeat.Product) != productID {
		return runtimeHeartbeat{}, errHeartbeatProductMismatch
	}
	return heartbeat, nil
}

// persistRuntimeHeartbeat atomically writes the heartbeat with 0600 permissions.
// product is always stamped kilocode so a foreign state file can never be read
// back as a Kilo heartbeat.
func persistRuntimeHeartbeat(stateDir string, heartbeat runtimeHeartbeat) error {
	path := RuntimeStatePath(stateDir)
	if path == "" {
		return nil
	}
	heartbeat.Product = productID
	data, err := json.Marshal(heartbeat)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(stateDir, ".kilocode-runtime-*")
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

// updateRuntimeHeartbeat refreshes the Kilo heartbeat after one successfully
// parsed event. A write failure never changes the hook decision.
func updateRuntimeHeartbeat(spoolPath string, e HookEvent, dropped int) {
	if strings.TrimSpace(spoolPath) == "" {
		return
	}
	stateDir := filepath.Dir(spoolPath)
	path := RuntimeStatePath(stateDir)
	if path == "" {
		return
	}
	previous, _ := readRuntimeHeartbeat(path)
	heartbeat := runtimeHeartbeat{
		LastEventAt:      time.Now().UTC(),
		PluginVersion:    e.PluginVersion,
		Surface:          surfaceOf(e.Surface),
		PluginHash:       pluginHashFor(spoolPath),
		DroppedEvents:    previous.DroppedEvents + dropped,
		FallbackFailures: previous.FallbackFailures,
	}
	if heartbeat.PluginVersion == "" {
		heartbeat.PluginVersion = previous.PluginVersion
	}
	// 插件诊断是累计计数；取较大值，避免一次 0 值把已知丢弃数清零。
	if pluginDropped := e.Diagnostics.ObserveDropped + e.Diagnostics.DroppedEvents; pluginDropped > heartbeat.DroppedEvents {
		heartbeat.DroppedEvents = pluginDropped
	}
	if e.Diagnostics.FallbackFailures > heartbeat.FallbackFailures {
		heartbeat.FallbackFailures = e.Diagnostics.FallbackFailures
	}
	_ = persistRuntimeHeartbeat(stateDir, heartbeat)
}

// pluginHashFor 返回心跳应携带的插件 SHA-256。安装器把真实插件路径与安装时
// 哈希写入 kilocode-install.json（pluginPath/pluginHash）。这里始终优先对安装
// 记录的当前文件重新计算，避免插件被替换或篡改后仍上报安装时的旧哈希；只有
// 当前文件不可读时才回退安装时哈希，再回退默认插件路径。
func pluginHashFor(spoolPath string) string {
	if stateDir := stateDirForSpool(spoolPath); stateDir != "" {
		if state, err := readKiloInstallState(stateDir); err == nil {
			if state.PluginPath != "" {
				if hash := fileSHA256(state.PluginPath); hash != "" {
					return hash
				}
			}
			if state.PluginHash != "" {
				return state.PluginHash
			}
		}
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return fileSHA256(PluginPath(home, ""))
}

// kiloInstallState 是 kilocode-install.json 中 Hook 心跳需要的字段子集。
type kiloInstallState struct {
	PluginPath string `json:"pluginPath"`
	PluginHash string `json:"pluginHash"`
}

func readKiloInstallState(stateDir string) (kiloInstallState, error) {
	path := ProductStatePath(stateDir)
	if path == "" {
		return kiloInstallState{}, os.ErrNotExist
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return kiloInstallState{}, err
	}
	var state kiloInstallState
	if err := json.Unmarshal(data, &state); err != nil {
		return kiloInstallState{}, err
	}
	return state, nil
}

func stateDirForSpool(spoolPath string) string {
	if strings.TrimSpace(spoolPath) == "" {
		return ""
	}
	return filepath.Dir(spoolPath)
}

func fileSHA256(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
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
