// Qoder settings.json 的保留式安装、卸载、旁路检测与完整性校验。
//
// 契约见 docs/architecture/qoder-adapter-hooks.md §7：
//   - 安装到 <configDir>/settings.json 的用户级 hooks；
//   - 配置支持 // 注释，必须保留注释、未知字段、键顺序与换行风格；
//   - Axivow 只增量管理命令含 `--managed-by axivow` 且 `--agent <product>` 的
//     command handler；
//   - 写入通过 installfile.Update（加锁、备份、原子替换）；
//   - 损坏的 JSON 返回错误且绝不覆盖原文件。
package qoder

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter/installfile"
	"github.com/UzJu/Axivow/agent/internal/adapter/jsonc"
)

const (
	managedArg     = "axivow"
	managedFlag    = "--managed-by"
	defaultTimeout = 10
	minTimeout     = 1
	maxTimeout     = 120
)

// managedEvents 是契约事件目录中的 18 个事件；安装时为每个事件写入一个
// matcher 缺省（匹配全部）的 group。
var managedEvents = []string{
	"SessionStart", "SessionEnd",
	"UserPromptSubmit",
	"PreToolUse", "PostToolUse", "PostToolUseFailure",
	"PermissionRequest", "PermissionDenied",
	"Stop", "StopFailure",
	"SubagentStart", "SubagentStop",
	"PreCompact", "PostCompact",
	"Notification", "ConfigChange",
	"Elicitation", "ElicitationResult",
}

// HookTimeouts 是安装时写入 handler 的超时（秒）。零值使用默认值。
type HookTimeouts struct {
	Normal int
}

func (t HookTimeouts) normalized() (HookTimeouts, error) {
	out := t
	if out.Normal == 0 {
		out.Normal = defaultTimeout
	}
	if out.Normal < minTimeout || out.Normal > maxTimeout {
		return HookTimeouts{}, fmt.Errorf("Qoder hook 超时必须在 %d 到 %d 秒之间，实际 %d", minTimeout, maxTimeout, out.Normal)
	}
	return out, nil
}

// hookHandler 是 Axivow 写入的 command handler（exec form，不经过 shell）。
type hookHandler struct {
	Type    string   `json:"type"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Timeout int      `json:"timeout"`
	Async   bool     `json:"async"`
}

type outputGroup struct {
	Hooks []hookHandler `json:"hooks"`
}

func desiredHandler(v Variant, exePath, configPath, event string, timeout int) hookHandler {
	return hookHandler{
		Type:    "command",
		Command: exePath,
		Args: []string{
			"hook",
			"--config", configPath,
			"--agent", v.id(),
			"--event", event,
			"--managed-by", managedArg,
		},
		Timeout: timeout,
		Async:   false,
	}
}

func desiredGroup(v Variant, exePath, configPath, event string, timeout int) ([]byte, error) {
	return json.Marshal(outputGroup{Hooks: []hookHandler{desiredHandler(v, exePath, configPath, event, timeout)}})
}

// ownedGroup 只按命令参数判定所有权：必须同时出现 --managed-by axivow 与
// 该变体的 --agent 值，避免国际版与国内版互相清理。
func ownedGroup(v Variant) func([]byte) bool {
	agent := `"` + v.id() + `"`
	return func(group []byte) bool {
		text := string(group)
		return strings.Contains(text, managedFlag) &&
			strings.Contains(text, `"`+managedArg+`"`) &&
			strings.Contains(text, agent)
	}
}

// InstallHooks 在 path 中增量安装带 Axivow 标记的 handler。幂等：已存在且内容
// 一致时不触发写入；升级时原地替换。JSON 损坏时返回错误，原文件不变。
func InstallHooks(path string, v Variant, exePath, configPath string, opts HookTimeouts) error {
	timeouts, err := opts.normalized()
	if err != nil {
		return err
	}
	groups := make(map[string][]byte, len(managedEvents))
	for _, event := range managedEvents {
		group, err := desiredGroup(v, exePath, configPath, event, timeouts.Normal)
		if err != nil {
			return err
		}
		groups[event] = group
	}
	return installfile.Update(path, func(original []byte) ([]byte, error) {
		updated := original
		for _, event := range managedEvents {
			next, err := jsonc.UpsertManagedGroup(updated, event, ownedGroup(v), groups[event])
			if err != nil {
				return nil, err
			}
			updated = next
		}
		if bytes.Equal(updated, original) {
			return nil, nil
		}
		return updated, nil
	})
}

// UninstallHooks 只移除该变体的自有 handler；组空删组、事件空删事件，保留注释
// 与其他顶层字段。文件不存在时不做任何事。
func UninstallHooks(path string, v Variant) error {
	return installfile.Update(path, func(original []byte) ([]byte, error) {
		if len(bytes.TrimSpace(original)) == 0 {
			return nil, nil
		}
		updated, err := jsonc.RemoveManagedGroups(original, ownedGroup(v))
		if err != nil {
			return nil, err
		}
		if bytes.Equal(updated, original) {
			return nil, nil
		}
		return updated, nil
	})
}

// VerifyHooks 比较 settings.json 中 Axivow 自有 group 的指纹与 expectedHash。
// 返回 "ok"、"missing"、"modified" 或 "foreign"；文件存在但无法解析时返回
// error，调用方必须按 unknown 处理。
func VerifyHooks(path string, v Variant, expectedHash string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "missing", nil
	}
	if err != nil {
		return "", err
	}
	actual, err := managedHash(data, v)
	if err != nil {
		return "", err
	}
	if actual == "" {
		return "foreign", nil
	}
	if expectedHash != "" && actual == expectedHash {
		return "ok", nil
	}
	return "modified", nil
}

// ExpectedHooksHash 返回一次成功安装后自有 group 集合的 SHA-256。
func ExpectedHooksHash(v Variant, exePath, configPath string, opts HookTimeouts) string {
	timeouts, err := opts.normalized()
	if err != nil {
		timeouts, _ = HookTimeouts{}.normalized()
	}
	groups := make(map[string][]byte, len(managedEvents))
	for _, event := range managedEvents {
		group, err := desiredGroup(v, exePath, configPath, event, timeouts.Normal)
		if err != nil {
			continue
		}
		groups[event] = group
	}
	return hashGroups(groups)
}

// managedHash 读取文件中该变体的自有 group 并计算指纹。
func managedHash(data []byte, v Variant) (string, error) {
	hooks, err := jsonc.ParseHooks(data)
	if err != nil {
		return "", fmt.Errorf("Qoder settings.json 无法解析: %w", err)
	}
	groups := make(map[string][]byte)
	owned := ownedGroup(v)
	for event, raw := range hooks {
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			continue
		}
		for _, item := range items {
			if owned(item) {
				groups[event] = append(groups[event], item...)
			}
		}
	}
	return hashGroups(groups), nil
}

// hashGroups 对事件与 group 计算稳定指纹：事件按字典序，group 先压缩为规范
// JSON 再参与计算，避免文件缩进变化导致误报 modified。
func hashGroups(groups map[string][]byte) string {
	events := make([]string, 0, len(groups))
	for event := range groups {
		events = append(events, event)
	}
	sort.Strings(events)
	var lines []string
	for _, event := range events {
		lines = append(lines, event+"\x00"+canonicalJSON(groups[event]))
	}
	if len(lines) == 0 {
		return ""
	}
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(sum[:])
}

// canonicalJSON 把 group 压缩为无空白的规范 JSON；失败时退回原字节。
func canonicalJSON(raw []byte) string {
	var out bytes.Buffer
	if err := json.Compact(&out, raw); err != nil {
		return string(raw)
	}
	return out.String()
}

// BypassState 描述 Qoder 是否会跳过用户 hook。
type BypassState struct {
	State  string
	Reason string
}

const (
	BypassEnabled              = "enabled"
	BypassDisabledByKillSwitch = "disabled_by_kill_switch"
	BypassDisabledByConfig     = "disabled_by_config"
	BypassHeadlessFastMode     = "headless_fast_mode"
	BypassUnknown              = "unknown"
)

// DetectBypass 只读检测会关闭用户 hook 的配置：顶层 disableAllHooks、
// hooksConfig.enabled=false、hooksConfig.headlessFastMode=true，以及
// headless fast hook 环境变量。检测不到问题不等于 hook 必然执行（未信任目录、
// --setting-sources 等无法从文件观察），调用方仍以真实事件到达为准。
func DetectBypass(configDir string, v Variant) BypassState {
	if truthyEnv(v.HeadlessFastEnv) {
		return BypassState{State: BypassHeadlessFastMode, Reason: v.HeadlessFastEnv + " 已设置：headless 模式下用户 hook 被跳过"}
	}
	path := SettingsPath(configDir)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return BypassState{State: BypassEnabled}
	}
	if err != nil {
		return BypassState{State: BypassUnknown, Reason: "无法读取 settings.json: " + err.Error()}
	}
	top, err := jsonc.TopLevel(data)
	if err != nil {
		return BypassState{State: BypassUnknown, Reason: "settings.json 无法解析，无法确认 hooks 是否被禁用"}
	}
	if raw, ok := top["disableAllHooks"]; ok && isTrue(raw) {
		return BypassState{State: BypassDisabledByKillSwitch, Reason: "settings.json 的 disableAllHooks=true，用户 hook 被全局禁用"}
	}
	if raw, ok := top["hooksConfig"]; ok {
		var cfg struct {
			Enabled          *bool `json:"enabled"`
			HeadlessFastMode bool  `json:"headlessFastMode"`
		}
		if err := json.Unmarshal(raw, &cfg); err == nil {
			if cfg.HeadlessFastMode {
				return BypassState{State: BypassHeadlessFastMode, Reason: "hooksConfig.headlessFastMode=true，headless 会话跳过用户 hook"}
			}
			if cfg.Enabled != nil && !*cfg.Enabled {
				return BypassState{State: BypassDisabledByConfig, Reason: "hooksConfig.enabled=false，hooks 被禁用"}
			}
		}
	}
	return BypassState{State: BypassEnabled}
}

func isTrue(raw json.RawMessage) bool {
	var b bool
	return json.Unmarshal(raw, &b) == nil && b
}

func truthyEnv(name string) bool {
	if name == "" {
		return false
	}
	value := strings.ToLower(strings.TrimSpace(os.Getenv(name)))
	switch value {
	case "", "0", "false", "no", "off":
		return false
	default:
		return true
	}
}

// DurationSeconds 供状态与能力展示使用。
func DurationSeconds(t HookTimeouts) int {
	out, err := t.normalized()
	if err != nil {
		return defaultTimeout
	}
	return out.Normal
}
