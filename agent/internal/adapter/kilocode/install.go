// Kilo Code 全局插件的安装、卸载与完整性状态。
//
// 安装器只写 Axivow 自有的 ~/.config/kilo/plugin/axivow.js（或显式
// integrations.kilocode.plugin_dir）和 Agent 状态目录中的 kilocode-install.json；
// 不修改 Kilo 自身配置。插件渲染使用本仓库嵌入的模板，路径用 JSON 引号写入，
// 避免字符串拼接注入。版本门控见 docs/architecture/kilocode-adapter-hooks.md §1。

package kilocode

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter/installfile"
	modsasset "github.com/UzJu/Axivow/agent/mods/kilocode"
)

const (
	defaultHookTimeoutMS     = 1500
	defaultFallbackTimeoutMS = 3000
	installStateValue        = "installed"
)

// 模板占位符。字符串占位符包含引号，安装器整体替换为 JSON 编码的字符串；
// 数值占位符是合法标识符，替换为十进制整数。
const (
	tokenStatePath       = `"__AXIVOW_STATE_PATH__"`
	tokenExePath         = `"__AXIVOW_EXE_PATH__"`
	tokenConfigPath      = `"__AXIVOW_CONFIG_PATH__"`
	tokenProductVersion  = `"__AXIVOW_PRODUCT_VERSION__"`
	tokenHookTimeout     = "__AXIVOW_HOOK_TIMEOUT_MS__"
	tokenFallbackTimeout = "__AXIVOW_FALLBACK_TIMEOUT_MS__"
	tokenObserveThrottle = "__AXIVOW_OBSERVE_THROTTLE_MS__"
)

var (
	// ErrUnsupportedVersion 表示当前 Kilo 版本或证据不足，安装器拒绝写插件。
	ErrUnsupportedVersion = errors.New("kilocode: 当前 Kilo 版本不支持插件安装（unsupported）")
	// ErrForeignPluginFile 表示目标文件存在但不是 Axivow 自有文件。
	ErrForeignPluginFile = errors.New("kilocode: 拒绝覆盖非 Axivow 自有插件文件")
)

// InstallOptions 是 Kilo 安装器的纯字段输入。它刻意不引用 integration/config
// 类型，避免 adapter 与装配层循环依赖；调用方负责把 YAML 配置映射到这些字段。
type InstallOptions struct {
	// Home is the user home whose global Kilo plugin directory is managed.
	Home string
	// PluginDir overrides the platform plugin directory (integrations.kilocode.plugin_dir).
	PluginDir string
	// ExePath is the absolute axivow-agent executable used by the CLI fallback.
	ExePath string
	// ConfigPath is the absolute YAML config passed to `axivow-agent hook`.
	ConfigPath string
	// HelperStatePath is the absolute helper.json written by the per-user helper.
	HelperStatePath string
	// ProductStatePath is the absolute kilocode-install.json path. Empty derives
	// it from HelperStatePath's directory.
	ProductStatePath string
	// ProductVersion is the detected Kilo CLI version; empty means unknown.
	ProductVersion string
	// HookTimeoutMS bounds the synchronous helper call. Zero selects 1500 ms.
	HookTimeoutMS int
	// FallbackTimeoutMS bounds the CLI fallback. Zero selects 3000 ms.
	FallbackTimeoutMS int
	// ObserveThrottleMS throttles observe events; 0 disables throttling.
	ObserveThrottleMS int
}

// kiloInstallDocument is the Axivow-owned kilocode-install.json. readKiloInstallState
// in state.go parses the pluginPath/pluginHash subset of the same document.
type kiloInstallDocument struct {
	State          string    `json:"state"`
	ProductVersion string    `json:"productVersion"`
	PluginPath     string    `json:"pluginPath"`
	PluginHash     string    `json:"pluginHash"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

// Install renders the embedded plugin template, atomically writes the owned
// plugin file and records kilocode-install.json. It refuses versions below
// 7.8.0, unknown versions without evidence, and any target file that lacks the
// Axivow marker.
func Install(opts InstallOptions) error {
	pluginPath := PluginPath(opts.Home, opts.PluginDir)
	if err := checkInstallVersion(opts, pluginPath); err != nil {
		return err
	}
	content, err := renderPlugin(opts)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(pluginPath), 0o700); err != nil {
		return fmt.Errorf("创建 Kilo 插件目录: %w", err)
	}
	// installfile.Update 负责加锁、写前备份与原子替换；marker 校验在 mutate
	// 内再次执行，避免检查与写入之间的竞态。
	if err := installfile.Update(pluginPath, func(original []byte) ([]byte, error) {
		if original != nil && !hasPluginMarker(original) {
			return nil, fmt.Errorf("%w: %s", ErrForeignPluginFile, pluginPath)
		}
		return content, nil
	}); err != nil {
		return fmt.Errorf("写入 Kilo 插件 %s: %w", pluginPath, err)
	}

	statePath := resolveInstallStatePath(opts)
	if statePath == "" {
		return nil
	}
	document := kiloInstallDocument{
		State:          installStateValue,
		ProductVersion: strings.TrimSpace(opts.ProductVersion),
		PluginPath:     pluginPath,
		PluginHash:     sha256Hex(content),
		UpdatedAt:      time.Now().UTC(),
	}
	data, err := json.Marshal(document)
	if err != nil {
		return fmt.Errorf("编码 Kilo 安装状态: %w", err)
	}
	if err := writeFileAtomic(statePath, data, 0o600); err != nil {
		return fmt.Errorf("写入 Kilo 安装状态 %s: %w", statePath, err)
	}
	return nil
}

// Uninstall removes only the marker-owned plugin file, its Axivow backups and
// kilocode-install.json. It never removes the plugin directory or foreign files.
func Uninstall(opts InstallOptions) error {
	pluginPath := PluginPath(opts.Home, opts.PluginDir)
	if Installed(pluginPath) {
		if err := os.Remove(pluginPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("删除 Kilo 插件 %s: %w", pluginPath, err)
		}
	}
	installfile.RemoveOwnedBackups(pluginPath)
	if statePath := resolveInstallStatePath(opts); statePath != "" {
		if err := os.Remove(statePath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("删除 Kilo 安装状态 %s: %w", statePath, err)
		}
		installfile.RemoveOwnedBackups(statePath)
	}
	return nil
}

// PluginHash returns the SHA-256 of the plugin file content. It is drift
// evidence only: Kilo does not verify plugin signatures.
func PluginHash(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return sha256Hex(data), nil
}

// checkInstallVersion implements the version gate: a known version below 7.8.0
// is always refused. An unknown/unparsable version is only accepted when the
// plugin directory is explicit or Kilo's config directory already exists.
func checkInstallVersion(opts InstallOptions, pluginPath string) error {
	version := strings.TrimSpace(opts.ProductVersion)
	if _, _, _, ok := splitVersion(version); ok {
		if !versionAtLeast(version, MinSupportedVersion) {
			return fmt.Errorf("%w: Kilo %s 低于最低支持版本 %s", ErrUnsupportedVersion, version, MinSupportedVersion)
		}
		return nil
	}
	if strings.TrimSpace(opts.PluginDir) != "" {
		return nil
	}
	// 默认路径为 <home>/.config/kilo/plugin/axivow.js（Windows 为
	// os.UserConfigDir()/kilo/plugin/axivow.js）；其上两级是 Kilo 配置目录。
	kiloConfigDir := filepath.Dir(filepath.Dir(pluginPath))
	if info, err := os.Stat(kiloConfigDir); err == nil && info.IsDir() {
		return nil
	}
	return fmt.Errorf("%w: 无法探测 Kilo 版本，且未显式配置 plugin_dir", ErrUnsupportedVersion)
}

// renderPlugin substitutes the template constants with JSON-quoted absolute
// paths and numeric timeouts. It fails if any placeholder remains.
func renderPlugin(opts InstallOptions) ([]byte, error) {
	hookTimeout := opts.HookTimeoutMS
	if hookTimeout <= 0 {
		hookTimeout = defaultHookTimeoutMS
	}
	fallbackTimeout := opts.FallbackTimeoutMS
	if fallbackTimeout <= 0 {
		fallbackTimeout = defaultFallbackTimeoutMS
	}
	replacements := []struct {
		token string
		value string
	}{
		{tokenStatePath, jsonQuote(resolveHelperStatePath(opts))},
		{tokenExePath, jsonQuote(opts.ExePath)},
		{tokenConfigPath, jsonQuote(opts.ConfigPath)},
		{tokenProductVersion, jsonQuote(strings.TrimSpace(opts.ProductVersion))},
		{tokenHookTimeout, strconv.Itoa(hookTimeout)},
		{tokenFallbackTimeout, strconv.Itoa(fallbackTimeout)},
		{tokenObserveThrottle, strconv.Itoa(opts.ObserveThrottleMS)},
	}
	content := modsasset.PluginJS
	for _, replacement := range replacements {
		content = strings.ReplaceAll(content, replacement.token, replacement.value)
	}
	if strings.Contains(content, "__AXIVOW_") {
		return nil, errors.New("kilocode: 插件模板存在未替换的占位符")
	}
	return []byte(content), nil
}

// resolveHelperStatePath returns the absolute helper.json path. If only the
// product state path is set, helper.json is assumed to live beside it.
func resolveHelperStatePath(opts InstallOptions) string {
	if path := strings.TrimSpace(opts.HelperStatePath); path != "" {
		return path
	}
	if path := strings.TrimSpace(opts.ProductStatePath); path != "" {
		return filepath.Join(filepath.Dir(path), "helper.json")
	}
	return ""
}

// resolveInstallStatePath returns kilocode-install.json. If ProductStatePath is
// empty it is derived from HelperStatePath's directory.
func resolveInstallStatePath(opts InstallOptions) string {
	if path := strings.TrimSpace(opts.ProductStatePath); path != "" {
		return path
	}
	if path := strings.TrimSpace(opts.HelperStatePath); path != "" {
		return ProductStatePath(filepath.Dir(path))
	}
	return ""
}

// hasPluginMarker reports whether the first line carries the Axivow marker.
func hasPluginMarker(data []byte) bool {
	firstLine := string(data)
	if index := strings.IndexByte(firstLine, '\n'); index >= 0 {
		firstLine = firstLine[:index]
	}
	return strings.Contains(firstLine, pluginMarker)
}

// writeFileAtomic writes data with mode 0600 via a same-directory temp file and
// rename. Unchanged content is left untouched so reinstalls are idempotent.
func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, data) {
		return nil
	}
	tmp, err := os.CreateTemp(dir, ".kilocode-install-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(mode); err != nil {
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

// jsonQuote renders value as a JSON string literal, safe for embedding in JS.
func jsonQuote(value string) string {
	data, err := json.Marshal(value)
	if err != nil {
		// json.Marshal 对 string 不会失败；保守回退为空字符串。
		return `""`
	}
	return string(data)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
