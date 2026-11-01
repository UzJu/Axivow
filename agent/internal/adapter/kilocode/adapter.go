// Package kilocode 是 Kilo Code 的产品 adapter。Kilo 的扩展点是进程内 JS/TS
// 插件：Axivow 只安装全局薄插件 ~/.config/kilo/plugin/axivow.js，不修改 Kilo
// 配置、不读取 provider/config/凭据。本文件只声明 adapter 元数据、实例标识和
// 插件路径；信封解析、安装和能力探测分别在后续文件中实现。
package kilocode

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

const (
	productID      = "kilocode"
	adapterVersion = "0.1.0"
	pluginFileName = "axivow.js"
)

// Adapter 是 Kilo Code 的产品描述入口。
type Adapter struct{}

func New() *Adapter { return &Adapter{} }

func (*Adapter) Descriptor() adapter.Descriptor {
	return adapter.Descriptor{
		ID:          productID,
		DisplayName: "Kilo Code",
		Lifecycle:   adapter.LifecyclePreview,
		Version:     adapterVersion,
	}
}

// InstanceID is a stable identifier for the Kilo installation in the given user
// home. It never merges with Claude Code, Codex or the Axivow installation ID.
func InstanceID(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	sum := sha256.Sum256([]byte(filepath.Clean(home) + "|kilocode"))
	return "kilocode-" + hex.EncodeToString(sum[:8])
}

// PluginPath resolves the Axivow Kilo plugin file. An explicit plugin_dir (from
// integrations.kilocode.plugin_dir) always wins; otherwise it lives in the
// global config directory used by asset discovery.
func PluginPath(home, pluginDir string) string {
	if dir := strings.TrimSpace(pluginDir); dir != "" {
		return filepath.Join(dir, pluginFileName)
	}
	return filepath.Join(GlobalConfigDir(home), "plugin", pluginFileName)
}

// GlobalConfigDir resolves Kilo's global configuration directory. Windows uses
// os.UserConfigDir()/kilo (the VS Code/CLI layout); macOS/Linux keep Kilo's
// ~/.config/kilo even when XDG_CONFIG_HOME is set, so discovery and PluginPath
// always agree on where Axivow installs and which configs it scans. The
// Windows path remains unverified on a real device.
func GlobalConfigDir(home string) string {
	return globalConfigDir(home, goruntime.GOOS, os.UserConfigDir)
}

func globalConfigDir(home, goos string, userConfigDir func() (string, error)) string {
	if goos == "windows" && userConfigDir != nil {
		if dir, err := userConfigDir(); err == nil && strings.TrimSpace(dir) != "" {
			return filepath.Join(dir, "kilo")
		}
	}
	if strings.TrimSpace(home) == "" {
		home, _ = os.UserHomeDir()
	}
	return filepath.Join(home, ".config", "kilo")
}
