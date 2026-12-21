package openclaw

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"

	pluginasset "github.com/UzJu/Axivow/agent/plugins/openclaw"
)

const (
	// AxivowPluginID is the OpenClaw plugin ID owned by Axivow. It is the only
	// config entry the installer adds, updates or removes.
	AxivowPluginID = "axivow-security"

	cliTimeout                = 20 * time.Second
	DefaultHookTimeoutSeconds = 5
	DefaultMaxObserveInflight = 16
)

// InstallConfig carries the primitive install inputs. It mirrors
// integration.InstallOptions without importing the integration package.
type InstallConfig struct {
	Home               string
	ExePath            string
	AxivowConfigPath   string
	SettingsPath       string
	ProductStatePath   string
	HookTimeoutSeconds int
	MaxObserveInflight int
	HelperStatePath    string
}

type cliRunner func(ctx context.Context, exe, home, configPath string, args ...string) ([]byte, error)

// runOpenClawCLI is replaceable in tests. It executes OpenClaw's own CLI; the
// environment overrides are OpenClaw's configuration contract.
var runOpenClawCLI cliRunner = defaultRunOpenClawCLI

// findOpenClawBinary is replaceable in tests.
var findOpenClawBinary = ResolveBinary

func defaultRunOpenClawCLI(ctx context.Context, exe, home, configPath string, args ...string) ([]byte, error) {
	cctx, cancel := context.WithTimeout(ctx, cliTimeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, exe, args...)
	cmd.Env = append(os.Environ(),
		"OPENCLAW_CONFIG_PATH="+configPath,
		"OPENCLAW_STATE_DIR="+OpenClawHome(home),
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		// Return stdout plus stderr: 2026.12.x writes the failure envelope to
		// stdout, while 2026.4.x prints "Config path not found: <path>" to
		// stderr and leaves stdout empty. configPathUnset needs both.
		combined := append(stdout.Bytes(), stderr.Bytes()...)
		return combined, fmt.Errorf("openclaw %s: %w (stderr=%s stdout=%s)", strings.Join(args, " "), err,
			truncateCLI(stderr.String(), 160), truncateCLI(stdout.String(), 160))
	}
	return stdout.Bytes(), nil
}

func truncateCLI(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max]
}

// configErrorEnvelope detects OpenClaw's `{"ok":false,...}` response for an
// absent or unreadable config path.
func configErrorEnvelope(data []byte) bool {
	var probe struct {
		OK *bool `json:"ok"`
	}
	if err := json.Unmarshal(data, &probe); err != nil || probe.OK == nil {
		return false
	}
	return !*probe.OK
}

// configGetStrings reads a string array config path. A missing path yields an
// empty slice; execution and parse failures are errors.
func configGetStrings(ctx context.Context, exe, home, configPath, path string) ([]string, error) {
	if values, found, ok := readConfigStringList(configPath, path); ok {
		if !found {
			return nil, nil
		}
		return values, nil
	}
	out, err := runOpenClawCLI(ctx, exe, home, configPath, "config", "get", path, "--json")
	if err != nil {
		if configPathUnset(out, path) {
			return nil, nil
		}
		return nil, err
	}
	if configErrorEnvelope(out) {
		return nil, nil
	}
	if len(bytes.TrimSpace(out)) == 0 || bytes.Equal(bytes.TrimSpace(out), []byte("null")) {
		return nil, nil
	}
	var values []string
	if err := json.Unmarshal(out, &values); err != nil {
		return nil, fmt.Errorf("解析 OpenClaw 配置 %s: %w", path, err)
	}
	return values, nil
}

// configGetObject reads an object config path. A missing path yields nil.
func configGetObject(ctx context.Context, exe, home, configPath, path string) (map[string]any, error) {
	if value, parsed := readConfigPath(configPath, path); parsed {
		if value == nil {
			return nil, nil
		}
		if object, ok := value.(map[string]any); ok {
			return object, nil
		}
	}
	out, err := runOpenClawCLI(ctx, exe, home, configPath, "config", "get", path, "--json")
	if err != nil {
		if configPathUnset(out, path) {
			return nil, nil
		}
		return nil, err
	}
	if configErrorEnvelope(out) {
		return nil, nil
	}
	if len(bytes.TrimSpace(out)) == 0 || bytes.Equal(bytes.TrimSpace(out), []byte("null")) {
		return nil, nil
	}
	var value map[string]any
	if err := json.Unmarshal(out, &value); err != nil {
		return nil, fmt.Errorf("解析 OpenClaw 配置 %s: %w", path, err)
	}
	return value, nil
}

// readConfigPath 直接从配置文件按 dot path 取值，避免为能力探测/安装重复
// 启动 OpenClaw CLI（2026.4.x 的 `config get` 单次约 6 秒）。严格 JSON 与
// 常见 JSON5（注释、尾随逗号、单引号、无引号键）都在本地解析；只有文件
// 不可读或语法超出本地 JSON5 支持范围时才返回 parsed=false 回退到 CLI。
func readConfigPath(configPath, path string) (value any, parsed bool) {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil, false
	}
	var root any
	if err := json.Unmarshal(data, &root); err != nil {
		parsedRoot, parseErr := parseJSON5(data)
		if parseErr != nil {
			return nil, false
		}
		root = parsedRoot
	}
	current := root
	for _, part := range strings.Split(path, ".") {
		object, ok := current.(map[string]any)
		if !ok {
			return nil, true
		}
		next, exists := object[part]
		if !exists {
			return nil, true
		}
		current = next
	}
	return current, true
}

// readConfigStringList 把 readConfigPath 的结果收敛为字符串数组；类型不符时
// 返回 ok=false，让 CLI 给出权威错误。
func readConfigStringList(configPath, path string) (values []string, found, ok bool) {
	value, parsed := readConfigPath(configPath, path)
	if !parsed {
		return nil, false, false
	}
	if value == nil {
		return nil, false, true
	}
	items, isList := value.([]any)
	if !isList {
		return nil, false, false
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		s, isString := item.(string)
		if !isString {
			return nil, false, false
		}
		out = append(out, s)
	}
	return out, true, true
}

// configPathUnset recognizes OpenClaw's structured "config path not found or
// unset" response. `config get --json` writes the error envelope to stdout and
// exits 1; the requested path must be named (or a known unset error code used)
// so usage errors, permission failures and invalid-config envelopes stay errors.
func configPathUnset(data []byte, path string) bool {
	if len(data) == 0 {
		return false
	}
	var envelope struct {
		Error json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		// 2026.4.x prints a plain-text "Config path not found: <path>" instead
		// of the JSON error envelope; only the requested path or a known
		// config-path message may be treated as unset.
		return pathUnsetMessage(string(data), path)
	}
	if len(envelope.Error) == 0 {
		return false
	}
	var message string
	if err := json.Unmarshal(envelope.Error, &message); err == nil {
		return pathUnsetMessage(message, path)
	}
	var object struct {
		Message string `json:"message"`
		Code    string `json:"code"`
	}
	if err := json.Unmarshal(envelope.Error, &object); err == nil {
		if pathUnsetMessage(object.Message, path) {
			return true
		}
		switch object.Code {
		case "config_path_not_found", "config_path_unset", "config_path_missing":
			return true
		}
	}
	return pathUnsetMessage(string(envelope.Error), path)
}

func pathUnsetMessage(message, path string) bool {
	if strings.Contains(message, path) {
		return true
	}
	lower := strings.ToLower(message)
	if !strings.Contains(lower, "config path") {
		return false
	}
	return strings.Contains(lower, "not found") ||
		strings.Contains(lower, "not set") ||
		strings.Contains(lower, "unset") ||
		strings.Contains(lower, "missing")
}

func applyConfigPatch(ctx context.Context, exe, home, configPath, stateDir string, patch map[string]any, dryRun bool) error {
	data, err := json.MarshalIndent(patch, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(stateDir, ".openclaw-patch-*.json")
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
	args := []string{"config", "patch", "--file", tmpName}
	if dryRun {
		args = append(args, "--dry-run", "--json")
	}
	out, err := runOpenClawCLI(ctx, exe, home, configPath, args...)
	if err == nil || !legacyPatchUnsupported(err, out) {
		return err
	}
	return applyConfigSetFallback(ctx, exe, home, configPath, stateDir, patch, dryRun)
}

// legacyPatchUnsupported 识别 2026.4.x 没有 `config patch`（提示 unknown option
// '--file' / unknown command 'patch'）的情况。其他失败仍按原错误返回。
func legacyPatchUnsupported(err error, out []byte) bool {
	message := strings.ToLower(err.Error() + " " + string(out))
	if strings.Contains(message, "unknown option") && strings.Contains(message, "--file") {
		return true
	}
	if strings.Contains(message, "unknown command") && strings.Contains(message, "patch") {
		return true
	}
	return false
}

// applyConfigSetFallback 在旧版 CLI 上用 `config set --batch-file` / `config
// unset` 实现同一份 patch：叶子值为 nil 表示删除，其余按 dot path 写入。
// patch 的顶层对象保持“只改 Axivow 负责的键”，不覆盖用户的其他插件配置。
func applyConfigSetFallback(ctx context.Context, exe, home, configPath, stateDir string, patch map[string]any, dryRun bool) error {
	var sets []map[string]any
	var unsets []string
	var walk func(prefix string, value any)
	walk = func(prefix string, value any) {
		if prefix != "" && value == nil {
			unsets = append(unsets, prefix)
			return
		}
		object, ok := value.(map[string]any)
		if !ok {
			if prefix != "" {
				sets = append(sets, map[string]any{"path": prefix, "value": value})
			}
			return
		}
		// 插件条目按整个对象覆盖：patch 的 entry 语义是替换，不能把旧版
		// 遗留的 hooks 键逐叶子保留下来。
		if prefix == "plugins.entries" {
			keys := make([]string, 0, len(object))
			for key := range object {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				path := prefix + "." + key
				if object[key] == nil {
					unsets = append(unsets, path)
					continue
				}
				sets = append(sets, map[string]any{"path": path, "value": object[key]})
			}
			return
		}
		keys := make([]string, 0, len(object))
		for key := range object {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			next := key
			if prefix != "" {
				next = prefix + "." + key
			}
			walk(next, object[key])
		}
	}
	walk("", map[string]any(patch))

	if len(sets) > 0 {
		data, err := json.MarshalIndent(sets, "", "  ")
		if err != nil {
			return err
		}
		tmp, err := os.CreateTemp(stateDir, ".openclaw-set-*.json")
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
		args := []string{"config", "set", "--batch-file", tmpName}
		if dryRun {
			args = append(args, "--dry-run")
		}
		if _, err := runOpenClawCLI(ctx, exe, home, configPath, args...); err != nil {
			return err
		}
	}
	if dryRun {
		// 旧版 unset 没有 --dry-run；真正执行时再删除。
		return nil
	}
	for _, path := range unsets {
		if err := configUnset(ctx, exe, home, configPath, path); err != nil {
			return err
		}
	}
	return nil
}

// configUnset 删除一个配置路径；路径本来就不存在时视为成功，保证卸载幂等。
func configUnset(ctx context.Context, exe, home, configPath, path string) error {
	out, err := runOpenClawCLI(ctx, exe, home, configPath, "config", "get", path, "--json")
	if err != nil {
		if configPathUnset(out, path) {
			return nil
		}
		if len(bytes.TrimSpace(out)) == 0 {
			return nil
		}
		return err
	}
	if len(bytes.TrimSpace(out)) == 0 || bytes.Equal(bytes.TrimSpace(out), []byte("null")) {
		return nil
	}
	_, err = runOpenClawCLI(ctx, exe, home, configPath, "config", "unset", path)
	return err
}

// conversationAccessMinVersion 是 OpenClaw 首次接受
// plugins.entries.<id>.hooks.allowConversationAccess 的版本。更早的版本（例如
// 从新版回退到 2026.4.15）的插件 hooks schema 不认识该键。
const conversationAccessMinVersion = "2026.4.24"

// supportsConversationAccess reports whether the installed gateway understands
// the conversation-access config key. An undetected version keeps the key:
// writing it is what enables conversation hooks on current releases, and an
// empty detection must not silently disable them.
func supportsConversationAccess(version string) bool {
	if version == "" {
		return true
	}
	return compareVersions(version, conversationAccessMinVersion) >= 0
}

func buildInstallPatch(allow, loadPaths []string, pluginDir string, conversationAccess bool) map[string]any {
	entry := map[string]any{"enabled": true}
	if conversationAccess {
		entry["hooks"] = map[string]any{"allowConversationAccess": true}
	}
	plugins := map[string]any{
		"enabled": true,
		"load":    map[string]any{"paths": mergeUnique(loadPaths, pluginDir)},
		"entries": map[string]any{
			AxivowPluginID: entry,
		},
	}
	// An absent allowlist means "no allowlist restriction". Creating one that
	// contains only Axivow would silently disable every other plugin, so only
	// extend an allowlist the user already configured.
	if allow != nil {
		plugins["allow"] = mergeUnique(allow, AxivowPluginID)
	}
	return map[string]any{"plugins": plugins}
}

func buildUninstallPatch(allow, loadPaths []string, pluginDir string) map[string]any {
	plugins := map[string]any{
		"load": map[string]any{"paths": removeValue(loadPaths, pluginDir)},
		"entries": map[string]any{
			AxivowPluginID: nil,
		},
	}
	// Do not turn an absent allowlist into an empty (block-everything) one.
	if allow != nil {
		plugins["allow"] = removeValue(allow, AxivowPluginID)
	}
	return map[string]any{"plugins": plugins}
}

func mergeUnique(values []string, extra ...string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values)+len(extra))
	for _, value := range append(append([]string{}, values...), extra...) {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func removeValue(values []string, drop string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) == drop {
			continue
		}
		out = append(out, value)
	}
	return out
}

func pluginVersion() string { return pluginasset.Version }
