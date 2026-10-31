// Package modsbridge 实现 Claude Code Mods adapter 与本机 axivow-agent 之间的
// loopback HTTP 桥接。
//
// 桥接只接收观察型事件（observe-only），不做策略决策，不持有设备身份、
// 策略快照或 Backend 凭证。事件由 Agent 的 Sink 写入有界本地队列，再由
// transport 负责上报。
package modsbridge

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// ModsPath 是 Mods adapter 提交事件的路由前缀，完整路由为 POST /v1/mods/{event}。
const ModsPath = "/v1/mods"

// DefaultLoopbackAddr 使用系统分配端口（127.0.0.1:0），避免固定端口在同一
// 主机多用户/多 Agent 场景下冲突或暴露稳定攻击面。实际地址由 Server.URL()
// 写入 state 文件，Mods 插件在 session.start 与 401 时重新读取。
const DefaultLoopbackAddr = "127.0.0.1:0"

// DefaultStateURL 是桥接启动前写入 state 文件的占位基地址；Agent 启动后会
// 用实际监听地址覆盖。事件提交使用 <url>/<event>。
const DefaultStateURL = "http://" + DefaultLoopbackAddr + ModsPath

// SubscribedEvents 是插件默认注册并转发的官方 Mods 事件（含 API 方法事件）。
// 每个事件都必须在插件中实际注册；未实现的事件放入 PlannedEvents。
// 必须与 agent/mods/claude-code/manifest.yaml 的 spec.subscribedEvents 完全一致
// （由 claudecode 包的测试校验）。调用方不得修改该切片。
var SubscribedEvents = []string{
	// Tools
	"tool.call", "tool.check", "tool.describe",
	// Prompts and what Claude reads
	"prompt.submit", "prompt.fill", "prompt.suggest", "prompt.edit",
	"prompt.autocomplete", "prompt.compose", "prompt.section", "prompt.context",
	"prompt.attachment", "prompt.mention", "skill.prompt", "attribution.text",
	// Commands and configuration
	"command.run", "command.describe", "config.set", "config.describe", "config.list", "settings.read",
	// Turns
	"turn.start", "turn.step", "turn.complete",
	// Session
	"session.start", "session.end", "session.compact", "session.receive", "session.send",
	"session.append", "session.attach", "session.detach", "session.measure",
	// Subagents
	"agent.offer", "agent.spawn",
	// Interface
	"ui.render", "ui.resolve", "ui.press", "ui.input", "ui.select",
	"ui.focus", "ui.scroll", "ui.close", "ui.message", "ui.fault",
	// Other mods
	"plugin.register", "engine.create",
	// Telemetry (registered with the official { to: 'collector' } matcher)
	"telemetry.log", "telemetry.mark",
	// Mods API method events (observe-only, redacted)
	"fs.read", "fs.write", "process.run", "process.spawn", "http.fetch", "model.complete",
	"fs.exists", "fs.stat", "fs.list", "fs.ancestors",
	"store.get", "store.set", "store.delete", "store.keys",
	"env.get", "env.set",
	"state.get", "state.set",
	"clock.now", "clock.sleep", "clock.after", "clock.every",
	"command.register", "command.list",
	"tool.register", "tool.list",
	"agent.register", "agent.list",
	"model.fork", "model.classify",
	"turn.abort",
	"session.messages", "session.cwd", "session.root", "session.model",
	"session.turns", "session.id", "session.repo", "session.surfaces",
	"session.usage", "session.version", "session.authorize",
	"prompt.read",
	"ui.invalidate", "ui.open", "ui.panes", "ui.toast", "ui.status",
	"ui.log", "ui.notice", "ui.notify", "ui.copy", "ui.selection", "ui.blit",
	"mcp.call", "mcp.connect",
	"audio.play", "audio.speak",
}

// ClassicFallbackEvents 是 Settings Hook 事件对应的 classic.<Event> Mods 事件。
// 插件仅在 userConfig.classicFallback=true 时注册，避免与 Go Settings Hook
// 重复采集。调用方不得修改该切片。
var ClassicFallbackEvents = []string{
	"classic.SessionStart", "classic.Setup", "classic.InstructionsLoaded",
	"classic.UserPromptSubmit", "classic.UserPromptExpansion", "classic.MessageDisplay",
	"classic.PreToolUse", "classic.PermissionRequest", "classic.PostToolUse",
	"classic.PostToolUseFailure", "classic.PostToolBatch", "classic.PermissionDenied",
	"classic.Notification", "classic.SubagentStart", "classic.SubagentStop",
	"classic.TaskCreated", "classic.TaskCompleted", "classic.Stop",
	"classic.StopFailure", "classic.TeammateIdle", "classic.ConfigChange",
	"classic.CwdChanged", "classic.DirectoryAdded", "classic.FileChanged",
	"classic.WorktreeCreate", "classic.WorktreeRemove", "classic.PreCompact",
	"classic.PostCompact", "classic.PreModelSwitch", "classic.PostModelSwitch",
	"classic.SessionEnd", "classic.Elicitation", "classic.ElicitationResult",
}

// PlannedEvents 是官方 Mods API 中不能按普通事件安全订阅的名称：
//   - ui.ask 是 API 方法，但官方类型未把它声明为可订阅事件；
//   - plugin.name、plugin.root 是属性，不是方法/事件。
//
// 桥接仍接受这些已知名称以容忍插件版本先于 Go Agent 的升级顺序，但不得把
// planned 报告为 supported，也不得注册空 handler。调用方不得修改该切片。
var PlannedEvents = []string{
	"ui.ask",
	"plugin.name", "plugin.root",
}

var knownEvents = func() map[string]struct{} {
	m := make(map[string]struct{}, len(SubscribedEvents)+len(ClassicFallbackEvents)+len(PlannedEvents))
	for _, name := range SubscribedEvents {
		m[name] = struct{}{}
	}
	for _, name := range ClassicFallbackEvents {
		m[name] = struct{}{}
	}
	for _, name := range PlannedEvents {
		m[name] = struct{}{}
	}
	return m
}()

// IsSubscribedEvent 报告事件是否属于插件默认注册清单。
func IsSubscribedEvent(name string) bool {
	for _, e := range SubscribedEvents {
		if e == name {
			return true
		}
	}
	return false
}

// IsClassicFallbackEvent 报告事件是否属于可选的 classic Settings Hook 回退。
func IsClassicFallbackEvent(name string) bool {
	for _, e := range ClassicFallbackEvents {
		if e == name {
			return true
		}
	}
	return false
}

// IsKnownEvent 报告事件是否在 manifest 的 subscribedEvents 或 plannedEvents 中。
func IsKnownEvent(name string) bool {
	_, ok := knownEvents[name]
	return ok
}

// State 是桥接的 loopback 端点与 capability 的持久化形式，供用户级 install
// 读取后写入插件 bridge.js。
type State struct {
	URL        string `json:"url"`
	Capability string `json:"capability"`
}

// LoadState 严格读取已有的 state 文件；文件不存在时返回 os.ErrNotExist。
func LoadState(path string) (State, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return State{}, err
	}
	var state State
	if err := json.Unmarshal(data, &state); err != nil {
		return State{}, fmt.Errorf("解析 Mods bridge state %s: %w", path, err)
	}
	if err := validateState(state); err != nil {
		return State{}, fmt.Errorf("校验 Mods bridge state %s: %w", path, err)
	}
	return state, nil
}

// LoadOrCreateState 读取 state 文件并轮换 capability；文件不存在时生成新的
// loopback capability 并按 0600 权限写入。保留已有 URL，由 Agent 随后用实际
// 监听地址覆盖。
//
// 信任边界：state 中的 capability 只允许向本机 loopback 桥接提交观察事件，
// 不是设备令牌，不能访问 Backend、读取策略或获取远程能力。文件使用 0600，
// 只有运行 Agent/Claude Code 的同一用户可读。每次 Agent 启动轮换 capability
// 缩短泄露窗口；插件在 session.start 与收到 401 时重新读取 state。任何能读
// 到该文件的本地用户都能向 loopback 端点提交事件，因此桥接必须始终只绑定
// loopback，且 capability 不授予额外权限。
func LoadOrCreateState(path string) (State, error) {
	capability, err := newCapability()
	if err != nil {
		return State{}, fmt.Errorf("生成 Mods bridge capability: %w", err)
	}
	existing, loadErr := LoadState(path)
	switch {
	case loadErr == nil:
		state := State{URL: existing.URL, Capability: capability}
		if err := SaveState(path, state); err != nil {
			return State{}, err
		}
		return state, nil
	case errors.Is(loadErr, fs.ErrNotExist):
		state := State{URL: DefaultStateURL, Capability: capability}
		if err := SaveState(path, state); err != nil {
			// 并发创建时另一方可能已成功写入；此时返回其 state。
			if current, retryErr := LoadState(path); retryErr == nil {
				return current, nil
			}
			return State{}, err
		}
		return state, nil
	default:
		return State{}, loadErr
	}
}

// SaveState 原子写入 state 文件，目录 0700、文件 0600（不受 umask 影响）。
func SaveState(path string, state State) error {
	if err := validateState(state); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建 Mods bridge state 目录 %s: %w", dir, err)
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, ".mods-state-*")
	if err != nil {
		return fmt.Errorf("创建 Mods bridge state 临时文件: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("设置 Mods bridge state 权限: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("写入 Mods bridge state: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("同步 Mods bridge state: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭 Mods bridge state 临时文件: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("替换 Mods bridge state %s: %w", path, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("设置 Mods bridge state 权限: %w", err)
	}
	return nil
}

// ValidateState 校验 state 是否只指向本机 loopback 的 Mods 桥接。
// 安装器可据此拒绝把插件指向非 loopback 或 Backend 地址。
func ValidateState(state State) error {
	return validateState(state)
}

func validateState(state State) error {
	if strings.TrimSpace(state.Capability) == "" {
		return errors.New("state.capability 不能为空")
	}
	if strings.TrimSpace(state.URL) == "" {
		return errors.New("state.url 不能为空")
	}
	u, err := url.Parse(state.URL)
	if err != nil {
		return fmt.Errorf("state.url 无效: %w", err)
	}
	if u.Scheme != "http" {
		return fmt.Errorf("state.url 必须使用 http，收到 %q", u.Scheme)
	}
	if u.Host == "" || u.Port() == "" {
		return errors.New("state.url 必须包含 loopback 主机和端口")
	}
	if !isLoopbackHost(u.Hostname()) {
		return fmt.Errorf("state.url 必须指向 loopback，收到 %q", u.Hostname())
	}
	if strings.TrimSuffix(u.Path, "/") != ModsPath {
		return fmt.Errorf("state.url 路径必须是 %s，收到 %q", ModsPath, u.Path)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return errors.New("state.url 不允许包含 query 或 fragment")
	}
	return nil
}

func newCapability() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "mods-" + hex.EncodeToString(buf), nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
