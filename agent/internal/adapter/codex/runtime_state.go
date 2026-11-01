// Codex hook 运行状态：记录 Axivow 安装证据与首个事件时间。
//
// 文件位于 $CODEX_HOME/.axivow-hook-state.json（0600，原子写）。Codex 配置目录
// 之外没有 Capabilities(home) 可读的安装状态目录，因此把 hooks.json 指纹与
// trust_required 放在这里；它只保存 Axivow 自有证据，绝不写 trusted_hash。
//
// HandleHook 只在状态文件已存在时刷新 last_hook_event_at：没有安装证据时不
// 凭空创建状态，避免把“曾运行过 hook”误报成 Axivow 已完成安装。

package codex

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// runtimeStateFileName 是 Codex 配置目录中的 Axivow 自有运行状态文件名。
const runtimeStateFileName = ".axivow-hook-state.json"

// RuntimeState 是一次 hooks 安装的运行证据。LastHookEventAt 为空表示尚未收到
// 首个 hook 事件，能力上报保持 pending_review。
type RuntimeState struct {
	LastHookEventAt *time.Time `json:"last_hook_event_at,omitempty"`
	HooksHash       string     `json:"hooks_hash,omitempty"`
	TrustRequired   bool       `json:"trust_required"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// RuntimeStatePath 返回用户 home 对应的运行状态文件路径。
func RuntimeStatePath(home string) string {
	return filepath.Join(CodexHome(home), runtimeStateFileName)
}

// ReadRuntimeState 读取运行状态。文件不存在时返回 os.ErrNotExist，内容损坏时
// 返回带上下文的错误；调用方必须把二者都当作“没有可用安装证据”。
func ReadRuntimeState(home string) (RuntimeState, error) {
	data, err := os.ReadFile(RuntimeStatePath(home))
	if err != nil {
		return RuntimeState{}, err
	}
	var state RuntimeState
	if err := json.Unmarshal(data, &state); err != nil {
		return RuntimeState{}, fmt.Errorf("解析 Codex hook 运行状态 %q: %w", RuntimeStatePath(home), err)
	}
	return state, nil
}

// WriteRuntimeState 以 0600 权限原子写入运行状态，并刷新 updated_at。
func WriteRuntimeState(home string, state RuntimeState) error {
	state.UpdatedAt = time.Now().UTC()
	return writeJSONState(RuntimeStatePath(home), state)
}

// RemoveRuntimeState 删除 Axivow 自有的运行状态文件；文件不存在时幂等返回
// nil，绝不触碰 Codex 配置目录中的其他文件。
func RemoveRuntimeState(home string) error {
	err := os.Remove(RuntimeStatePath(home))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// refreshRuntimeHookEvent 在事件成功记录后刷新 last_hook_event_at。刷新是
// fail-open 的：状态文件缺失、不可读或损坏时保持原样，不影响 hook 决策。
func refreshRuntimeHookEvent() {
	state, err := ReadRuntimeState("")
	if err != nil {
		return
	}
	now := time.Now().UTC()
	state.LastHookEventAt = &now
	_ = WriteRuntimeState("", state)
}

// writeJSONState 通过同目录临时文件 + rename 原子写入 JSON；调用方负责提供
// 目标目录。path 为空时不做任何事。
func writeJSONState(path string, value any) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".axivow-state-*")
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
