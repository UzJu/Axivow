// Hermes 集成状态文件：Axivow 自有的 hermes-integration.json。
//
// 该文件只记录 Axivow 自己的集成事实：安装时间、最近一次成功写入 spool 的
// hook 事件时间、安装时的 Hermes 版本与自有条目指纹、完整性、consent 快照。
// 它不是 Hermes 配置，也不改变 Hermes 的 consent 记录；状态文件损坏只让相关
// 事实变成“未知”，绝不阻断 hook 执行。
//
// 写入规则：目录 0700、文件 0600、同目录临时文件 + rename 原子替换。多个 hook
// 进程可能并发刷新，后写覆盖先写可以接受；rename 保证读者不会看到半截 JSON。

package hermes

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// IntegrationStateFile 是 Axivow 自有 Hermes 集成状态的文件名。
const IntegrationStateFile = "hermes-integration.json"

// 集成模式：已写入自有 shell hook 条目时为 hooks，只做发现时为 discovery_only。
const (
	stateModeHooks         = "hooks"
	stateModeDiscoveryOnly = "discovery_only"
	// stateModeUnknown 用于状态文件损坏后重建的最小状态：除本次可确认的事实外，
	// 其余字段保持缺失，而不是猜测。
	stateModeUnknown = "unknown"
)

// IntegrationState 是 hermes-integration.json 的内容。
//
// installed_at 与 last_hook_event_at 使用指针：状态重建或从未收到事件时字段
// 缺失，明确表达“未知”，不写入伪造的零值时间。
type IntegrationState struct {
	Product         string     `json:"product"`
	AdapterVersion  string     `json:"adapter_version"`
	Home            string     `json:"home,omitempty"`
	Mode            string     `json:"mode"`
	InstalledAt     *time.Time `json:"installed_at,omitempty"`
	LastHookEventAt *time.Time `json:"last_hook_event_at,omitempty"`
	HermesVersion   string     `json:"hermes_version,omitempty"`
	CommandsHash    string     `json:"commands_hash,omitempty"`
	Integrity       string     `json:"integrity,omitempty"`
	Consent         string     `json:"consent,omitempty"`
}

// DefaultStatePath 返回 home 下默认状态目录中的集成状态路径。能力探测只能
// 拿到 home，因此按仓库默认约定使用 ~/.axivow；安装路径由 integration.Paths
// 显式传入 ProductStatePath，两者在同一部署中指向同一文件。
func DefaultStatePath(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return filepath.Join(home, ".axivow", IntegrationStateFile)
}

// StatePathForSpool 返回与 spool 文件同目录的集成状态路径。hook 进程只拿到
// spool 路径（不加载完整 daemon 配置之外的信息），按“状态目录 = spool 目录”
// 约定推断；与 helper.StatePath 使用同一规则。
func StatePathForSpool(spoolPath string) string {
	if spoolPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(spoolPath), IntegrationStateFile)
}

// ReadIntegrationState 读取状态文件。文件缺失或 JSON 损坏都返回错误，由调用方
// 决定降级为“未知”；hook 执行路径不得因此失败。
func ReadIntegrationState(path string) (IntegrationState, error) {
	if path == "" {
		return IntegrationState{}, errors.New("集成状态路径不能为空")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return IntegrationState{}, err
	}
	var state IntegrationState
	if err := json.Unmarshal(data, &state); err != nil {
		return IntegrationState{}, fmt.Errorf("解析 Hermes 集成状态 %q 失败: %w", path, err)
	}
	if state.Product != "" && state.Product != productID {
		return IntegrationState{}, fmt.Errorf("Hermes 集成状态 %q 的产品为 %q", path, state.Product)
	}
	return state, nil
}

// WriteIntegrationState 写入（或刷新）Axivow 自有状态文件。安装路径调用它：
// 记录 installed_at、当前 Hermes 版本、自有条目指纹与完整性、consent 快照，
// 并保留已有的 last_hook_event_at。状态文件损坏时直接重建，不阻断安装。
func WriteIntegrationState(path, home string) error {
	if path == "" {
		return nil
	}
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	previous, err := ReadIntegrationState(path)
	if err != nil {
		// 损坏或缺失的状态不阻断安装；只重建本次可确认的事实。
		previous = IntegrationState{}
	}

	version, _ := DetectVersion(home)
	hash, hashErr := CommandsHash(ConfigPath(home))
	mode := stateModeDiscoveryOnly
	integrity := HookStateMissing
	switch {
	case hashErr != nil:
		// 配置不可读时无法确认完整性；保持空值表示未知。
		integrity = ""
	case hash != "":
		mode = stateModeHooks
		integrity = HookStateOK
	}

	installedAt := previous.InstalledAt
	if installedAt == nil {
		now := time.Now().UTC()
		installedAt = &now
	}
	state := IntegrationState{
		Home:            filepath.Clean(home),
		Mode:            mode,
		InstalledAt:     installedAt,
		LastHookEventAt: previous.LastHookEventAt,
		HermesVersion:   version,
		CommandsHash:    hash,
		Integrity:       integrity,
		Consent:         string(ReadConsent(home)),
	}
	return writeIntegrationState(path, state)
}

// RefreshLastHookEvent 记录一次成功写入 spool 的 hook 事件时间，完成
// pending_restart → supported 的状态闭环。它只更新 last_hook_event_at，保留
// 其他事实；状态损坏时写入最小可恢复状态，绝不把错误升级为 hook 失败。
func RefreshLastHookEvent(path string, observedAt time.Time) error {
	if path == "" {
		return nil
	}
	state, err := ReadIntegrationState(path)
	if err != nil {
		state = IntegrationState{Mode: stateModeUnknown}
	}
	if observedAt.IsZero() {
		observedAt = time.Now().UTC()
	}
	observedAt = observedAt.UTC()
	if state.LastHookEventAt != nil && state.LastHookEventAt.After(observedAt) {
		// 已有更新的观测时间；并发刷新时不回退。
		return nil
	}
	state.LastHookEventAt = &observedAt
	return writeIntegrationState(path, state)
}

// writeIntegrationState 补齐产品标识后原子写入。
func writeIntegrationState(path string, state IntegrationState) error {
	state.Product = productID
	state.AdapterVersion = adapterVersion
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return writeStateAtomic(path, append(data, '\n'))
}

// writeStateAtomic 在目标目录创建 0600 临时文件，写入后 rename 覆盖。临时文件
// 与目标同目录，rename 在同一文件系统内原子生效。
func writeStateAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+IntegrationStateFile+"-*")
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

// RemoveIntegrationState 只删除 Axivow 自有状态文件，不触碰 Hermes 配置。
func RemoveIntegrationState(path string) error {
	if path == "" {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
