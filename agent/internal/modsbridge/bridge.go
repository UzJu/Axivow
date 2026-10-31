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

// DefaultLoopbackAddr 与 agent/mods/claude-code/manifest.yaml 中的
// ipc.defaultBaseUrl 保持一致。
const DefaultLoopbackAddr = "127.0.0.1:47827"

// DefaultStateURL 是在桥接尚未启动时写入 state 文件的默认基地址。
// 事件提交使用 <url>/<event>。
const DefaultStateURL = "http://" + DefaultLoopbackAddr + ModsPath

// SubscribedEvents 是当前插件订阅并转发的 Mods 事件。
// 必须与 agent/mods/claude-code/manifest.yaml 的 spec.subscribedEvents
// 完全一致（由 claudecode 包的测试校验）。调用方不得修改该切片。
var SubscribedEvents = []string{
	"turn.start", "turn.step", "turn.complete",
	"tool.call", "tool.check", "tool.describe",
	"session.start", "session.end", "session.compact",
	"session.append", "session.attach", "session.detach", "session.measure",
	"prompt.submit", "prompt.fill", "prompt.suggest", "prompt.edit",
	"prompt.context", "prompt.section", "prompt.attachment",
}

// PlannedEvents 是 manifest 中标记为 planned、尚未订阅的事件。
// 桥接接受这些已知事件名以容忍插件版本先于 Go Agent 的升级顺序，但在真实
// Mods runtime 验证前它们仍保持 unverified/planned。调用方不得修改该切片。
var PlannedEvents = []string{
	"agent.offer", "agent.spawn", "command.run", "config.set", "settings.read",
	"session.receive", "session.send", "skill.prompt", "attribution.text",
}

var knownEvents = func() map[string]struct{} {
	m := make(map[string]struct{}, len(SubscribedEvents)+len(PlannedEvents))
	for _, name := range SubscribedEvents {
		m[name] = struct{}{}
	}
	for _, name := range PlannedEvents {
		m[name] = struct{}{}
	}
	return m
}()

// IsSubscribedEvent 报告事件是否属于当前插件订阅清单。
func IsSubscribedEvent(name string) bool {
	for _, e := range SubscribedEvents {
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

// LoadOrCreateState 读取 state 文件；不存在时生成新的 loopback capability 并按
// 0644 权限写入。
//
// 信任边界：state 中的 capability 只允许向本机 loopback 桥接提交观察事件，
// 不是设备令牌，不能访问 Backend、读取策略或获取远程能力。文件使用 0644
// 以便同机用户级 install 命令读取；任何能读到该文件的本地用户都能向
// loopback 端点提交事件，因此桥接必须始终只绑定 loopback，且 capability
// 不授予额外权限。Agent 启动时可用该 capability 调用 Start，再用
// Server.SaveState 写回实际监听地址。
func LoadOrCreateState(path string) (State, error) {
	state, err := LoadState(path)
	if err == nil {
		return state, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return State{}, err
	}
	capability, err := newCapability()
	if err != nil {
		return State{}, fmt.Errorf("生成 Mods bridge capability: %w", err)
	}
	state = State{URL: DefaultStateURL, Capability: capability}
	if err := SaveState(path, state); err != nil {
		// 并发创建时另一方可能已成功写入，优先返回已有 state。
		if existing, loadErr := LoadState(path); loadErr == nil {
			return existing, nil
		}
		return State{}, err
	}
	return state, nil
}

// SaveState 原子写入 state 文件，并显式设置 0644 权限（不受 umask 影响）。
func SaveState(path string, state State) error {
	if err := validateState(state); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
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
	if err := tmp.Chmod(0o644); err != nil {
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
	if err := os.Chmod(path, 0o644); err != nil {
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
