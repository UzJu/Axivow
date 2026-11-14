package egress

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// maxCoordinatorStateBytes 限制状态文件读取量，损坏文件不应拖垮启动。
const maxCoordinatorStateBytes = 1 << 20

// loadCoordinatorState 严格读取状态文件。文件不存在或损坏都返回错误，
// 调用方按“无活动来源”处理，绝不清除无法解释的表。
func loadCoordinatorState(path string) (CoordinatorState, error) {
	if path == "" {
		return CoordinatorState{}, os.ErrNotExist
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return CoordinatorState{}, err
	}
	if len(data) > maxCoordinatorStateBytes {
		return CoordinatorState{}, errors.New("egress 状态文件超过大小上限")
	}
	var state CoordinatorState
	if err := json.Unmarshal(data, &state); err != nil {
		return CoordinatorState{}, fmt.Errorf("解析 egress 状态文件: %w", err)
	}
	if state.Version != 1 {
		return CoordinatorState{}, fmt.Errorf("不支持的 egress 状态版本 %d", state.Version)
	}
	if state.Sources == nil {
		state.Sources = map[string]SourceState{}
	}
	return state, nil
}

// writeCoordinatorState 原子写入状态文件（0600），只保存 hash 与元数据。
func writeCoordinatorState(path string, state CoordinatorState) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建 egress 状态目录 %s: %w", dir, err)
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".egress-state-*")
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
	return os.Rename(name, path)
}

func removeCoordinatorState(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
