// Package bridgeipc 是 daemon 与每用户 helper 之间唯一的桥接状态 handoff。
//
// systemd 单元使用 ProtectHome=read-only，daemon 不能写用户 home。daemon 只
// 写机器级 /run/axivow/<uid>.json（0600、属主为该用户）；helper 以用户身份
// 读取后原子写入自己的 ~/.axivow/mods-bridge.json 与 judge-bridge.json。
// capability 因此不会暴露给其他本地用户，也不需要新增 IPC。
package bridgeipc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/platform"
	"time"

	"github.com/UzJu/Axivow/agent/internal/judgebridge"
	"github.com/UzJu/Axivow/agent/internal/modsbridge"
)

const stateVersion = 1

// State 是机器级 handoff 文件内容，同时携带两个 loopback bridge 的状态。
type State struct {
	Version     int                `json:"version"`
	ModsBridge  *modsbridge.State  `json:"mods_bridge,omitempty"`
	JudgeBridge *judgebridge.State `json:"judge_bridge,omitempty"`
	UpdatedAt   time.Time          `json:"updated_at"`
}

// Path 返回某个用户的 handoff 文件路径。root 为空时使用平台默认目录。
func Path(root, home string) string {
	if root == "" {
		root = DefaultRoot()
	}
	name, _ := homeKey(home)
	return filepath.Join(root, name+".json")
}

// Write 原子写入 handoff 文件：目录 0755、文件 0600、属主为 home 的所有者。
func Write(root, home string, state State) error {
	if root == "" {
		root = DefaultRoot()
	}
	if home == "" {
		return errors.New("handoff home 不能为空")
	}
	if state.Version == 0 {
		state.Version = stateVersion
	}
	state.UpdatedAt = time.Now().UTC()
	if err := os.MkdirAll(root, 0o755); err != nil {
		return fmt.Errorf("创建 handoff 目录 %s: %w", root, err)
	}
	_ = os.Chmod(root, 0o755)
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(root, ".userstate-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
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
	if err := chownForHome(name, home); err != nil {
		return err
	}
	if err := os.Rename(name, Path(root, home)); err != nil {
		return err
	}
	target := Path(root, home)
	if err := os.Chmod(target, 0o600); err != nil {
		return err
	}
	// Windows 不认 0600：handoff 含 bridge capability，必须收紧为该用户 +
	// SYSTEM/Administrators，避免同机其他用户读取。
	return platform.SecureUserFile(target, home)
}

// Read 读取指定用户的 handoff 文件；不存在时返回 os.ErrNotExist。
func Read(root, home string) (State, error) {
	data, err := os.ReadFile(Path(root, home))
	if err != nil {
		return State{}, err
	}
	var state State
	if err := json.Unmarshal(data, &state); err != nil {
		return State{}, fmt.Errorf("解析 handoff 状态: %w", err)
	}
	if state.Version != stateVersion {
		return State{}, fmt.Errorf("不支持的 handoff 版本 %d", state.Version)
	}
	return state, nil
}

// WriteHomeFiles 以 helper 用户身份把 handoff 状态写入自己的 ~/.axivow。
// 内容未变化时不重写，避免每次轮询都产生磁盘写。
func WriteHomeFiles(home string, state State) error {
	if home == "" {
		return errors.New("home 不能为空")
	}
	dir := filepath.Join(home, ".axivow")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建用户状态目录 %s: %w", dir, err)
	}
	var errs []error
	if state.ModsBridge != nil {
		path := filepath.Join(dir, "mods-bridge.json")
		if current, err := modsbridge.LoadState(path); err != nil || current.URL != state.ModsBridge.URL || current.Capability != state.ModsBridge.Capability {
			if err := modsbridge.SaveState(path, *state.ModsBridge); err != nil {
				errs = append(errs, fmt.Errorf("写入 mods-bridge.json: %w", err))
			}
		}
	}
	if state.JudgeBridge != nil {
		path := judgebridge.StatePath(home)
		if current, err := judgebridge.LoadState(path); err != nil || current.URL != state.JudgeBridge.URL || current.Capability != state.JudgeBridge.Capability {
			if err := judgebridge.SaveState(path, *state.JudgeBridge); err != nil {
				errs = append(errs, fmt.Errorf("写入 judge-bridge.json: %w", err))
			}
		}
	}
	return errors.Join(errs...)
}

// SyncOnce 读取默认 handoff 并同步到用户 home。handoff 不存在时返回 false，
// 不创建或修改任何用户文件（helper 可能先于 daemon 启动）。
func SyncOnce(home string) (bool, error) {
	return SyncOnceFrom("", home)
}

// SyncOnceFrom 允许测试指定 handoff 根目录。
func SyncOnceFrom(root, home string) (bool, error) {
	state, err := Read(root, home)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if err := WriteHomeFiles(home, state); err != nil {
		return true, err
	}
	return true, nil
}

// SyncLoop 在 helper 启动时立即同步，之后按 interval 轮询状态变化。
func SyncLoop(ctx context.Context, home string, interval time.Duration, onError func(error)) {
	if interval <= 0 {
		interval = 10 * time.Second
	}
	sync := func() {
		if _, err := SyncOnce(home); err != nil && onError != nil {
			onError(err)
		}
	}
	sync()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sync()
		}
	}
}

// homeKey 的平台差异由 userkey_* 文件实现；这里只做兜底清理。
func sanitizeKey(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		default:
			return '-'
		}
	}, value)
	return strings.Trim(value, "-")
}
