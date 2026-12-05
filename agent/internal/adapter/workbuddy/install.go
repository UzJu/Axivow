package workbuddy

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/installfile"
)

// Hook timeout 范围与 integrations.workbuddy.hook_timeout_seconds 的校验一致。
const (
	minHookTimeoutSeconds = 1
	maxHookTimeoutSeconds = 120
)

// IntegrationState is the Axivow-owned record of a WorkBuddy hooks install.
// It never stores WorkBuddy's own configuration; it only records which Axivow
// hooks were installed and where.
type IntegrationState struct {
	Product        string    `json:"product"`
	AdapterVersion string    `json:"adapter_version"`
	Home           string    `json:"home,omitempty"`
	Mode           string    `json:"mode"`
	SettingsPaths  []string  `json:"settings_paths"`
	InstalledAt    time.Time `json:"installed_at"`
}

// NewIntegrationState builds the state written after a successful hooks install.
func NewIntegrationState(home string, paths []string) IntegrationState {
	return IntegrationState{
		Product:        string(ProductID),
		AdapterVersion: AdapterVersion,
		Home:           filepath.Clean(home),
		Mode:           "hooks",
		SettingsPaths:  append([]string(nil), paths...),
		InstalledAt:    time.Now().UTC(),
	}
}

// ErrProductNotInstalled 表示两个数据根都不存在；不得创建目录，也不得报告已安装。
var ErrProductNotInstalled = fmt.Errorf("%w: 未发现 WorkBuddy 数据目录，产品未安装", adapter.ErrProductNotInstalled)

// ErrInvalidHookTimeout 表示配置的 Hook 超时超出可写入 settings.json 的范围。
var ErrInvalidHookTimeout = errors.New("WorkBuddy Hook 超时必须在 1–120 秒之间")

// Install 遍历已存在的数据根，确保 Hook 未被禁用后增量安装 Axivow Hook，
// 最后写入 Axivow 自有状态文件。两个数据根都存在时都会安装。
func Install(home, exePath, configPath, statePath string, timeoutSeconds int) error {
	if timeoutSeconds < minHookTimeoutSeconds || timeoutSeconds > maxHookTimeoutSeconds {
		return fmt.Errorf("%w：收到 %d", ErrInvalidHookTimeout, timeoutSeconds)
	}
	paths := ExistingSettingsPaths(home)
	if len(paths) == 0 {
		return ErrProductNotInstalled
	}
	for _, path := range paths {
		if err := EnsureHooksAllowed(path); err != nil {
			return err
		}
		if err := InstallSettings(path, exePath, configPath, timeoutSeconds); err != nil {
			return err
		}
	}
	return WriteIntegrationState(statePath, NewIntegrationState(home, paths))
}

// Uninstall 移除已存在数据根中 Axivow 自有的 Hook 和备份，再删除 Axivow 自有
// 状态文件。产品目录不存在时视为无需卸载，返回 nil。
func Uninstall(home, exePath, configPath, statePath string) error {
	for _, path := range ExistingSettingsPaths(home) {
		if err := UninstallSettings(path, exePath, configPath); err != nil {
			return err
		}
		installfile.RemoveOwnedBackups(path)
	}
	return RemoveIntegrationState(statePath)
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
	tmp, err := os.CreateTemp(filepath.Dir(path), ".workbuddy-integration-*")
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
