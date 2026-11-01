// Qoder 集成状态文件（Axivow 自有，0600）。
//
// 记录期望的 hook 命令指纹、安装时间与最近一次真实事件时间。它不保存 Qoder
// 的信任材料（Qoder 没有 Codex 式 per-hook 信任哈希）。
package qoder

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// IntegrationState 是 <configDir>/qoder-integration.json 的结构。
type IntegrationState struct {
	Product         string     `json:"product"`
	AdapterVersion  string     `json:"adapter_version"`
	Home            string     `json:"home,omitempty"`
	Mode            string     `json:"mode"`
	HooksHash       string     `json:"hooks_hash,omitempty"`
	Integrity       string     `json:"integrity,omitempty"`
	InstalledAt     time.Time  `json:"installed_at"`
	LastHookEventAt *time.Time `json:"last_hook_event_at,omitempty"`
}

// NewIntegrationState 构造安装成功后写入的状态。
func NewIntegrationState(home string, hooksHash string, v Variant) IntegrationState {
	return IntegrationState{
		Product:        v.id(),
		AdapterVersion: adapterVersion,
		Home:           filepath.Clean(home),
		Mode:           "hooks",
		HooksHash:      hooksHash,
		Integrity:      "ok",
		InstalledAt:    time.Now().UTC(),
	}
}

// WriteIntegrationState 以同目录临时文件 + rename 原子写入（0600）。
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
	tmp, err := os.CreateTemp(filepath.Dir(path), ".qoder-integration-*")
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

// ReadIntegrationState 读取状态文件；不存在时返回零值与 false。
func ReadIntegrationState(path string) (IntegrationState, bool) {
	var state IntegrationState
	data, err := os.ReadFile(path)
	if err != nil {
		return state, false
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return IntegrationState{}, false
	}
	return state, true
}

// MarkHookEvent 在成功记录一条真实事件后刷新 last_hook_event_at。状态文件不存在
// 时不做任何事，避免在钩子进程里伪造安装状态。
func MarkHookEvent(path string) {
	state, ok := ReadIntegrationState(path)
	if !ok {
		return
	}
	now := time.Now().UTC()
	state.LastHookEventAt = &now
	_ = WriteIntegrationState(path, state)
}

// RemoveIntegrationState 只删除 Axivow 自有状态文件。
func RemoveIntegrationState(path string) error {
	if path == "" {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
