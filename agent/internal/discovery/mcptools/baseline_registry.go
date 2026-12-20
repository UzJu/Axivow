package mcptools

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

var (
	baselineRegistryMu sync.Mutex
	baselineRegistry   = map[string]*MCPToolBaseline{}
	// baselineWriteFile is a test seam; nil is never used because tests swap it
	// only to observe serialization of baseline writes.
	baselineWriteFile = writeBaselineFile
)

// NewMCPToolBaseline 返回指向 stateDir 的共享基线存储；同一目录复用已加载的
// 索引和状态，实际文件仍在首次 Observe 时读取。
func NewMCPToolBaseline(stateDir string) *MCPToolBaseline {
	dir := strings.TrimSpace(stateDir)
	if dir == "" {
		return &MCPToolBaseline{}
	}
	key := filepath.Clean(dir)
	baselineRegistryMu.Lock()
	defer baselineRegistryMu.Unlock()
	if existing, ok := baselineRegistry[key]; ok {
		return existing
	}
	baseline := &MCPToolBaseline{dir: dir}
	baselineRegistry[key] = baseline
	return baseline
}

// FlushMCPToolBaseline 立即持久化 stateDir 对应基线的未落盘观测。未创建过
// 基线实例时返回 nil。
func FlushMCPToolBaseline(stateDir string) error {
	baseline := lookupBaseline(stateDir)
	if baseline == nil {
		return nil
	}
	return baseline.Flush()
}

// CloseMCPToolBaseline 停止定时刷写、持久化未落盘观测并把实例从共享缓存移除。
// 删除与 Close 全程持有注册表锁，与同一 stateDir 的 NewMCPToolBaseline 串行化，
// 避免旧实例刷写与新实例写入并发操作同一个基线文件。
func CloseMCPToolBaseline(stateDir string) error {
	dir := strings.TrimSpace(stateDir)
	if dir == "" {
		return nil
	}
	key := filepath.Clean(dir)
	baselineRegistryMu.Lock()
	defer baselineRegistryMu.Unlock()
	baseline := baselineRegistry[key]
	if baseline == nil {
		return nil
	}
	delete(baselineRegistry, key)
	return baseline.Close()
}

// FlushMCPToolBaselines 立即持久化所有已缓存基线的未落盘观测。
func FlushMCPToolBaselines() error {
	baselineRegistryMu.Lock()
	items := make([]*MCPToolBaseline, 0, len(baselineRegistry))
	for _, baseline := range baselineRegistry {
		items = append(items, baseline)
	}
	baselineRegistryMu.Unlock()
	var errs []error
	for _, baseline := range items {
		if err := baseline.Flush(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func lookupBaseline(stateDir string) *MCPToolBaseline {
	dir := strings.TrimSpace(stateDir)
	if dir == "" {
		return nil
	}
	key := filepath.Clean(dir)
	baselineRegistryMu.Lock()
	defer baselineRegistryMu.Unlock()
	return baselineRegistry[key]
}

// writeBaselineFile 原子写入基线：临时文件写入并 fsync 后 rename 替换，失败时
// 旧文件保持完整，权限固定为 0600。
func writeBaselineFile(dir string, data []byte) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建 MCP 工具基线目录 %s: %w", dir, err)
	}
	path := filepath.Join(dir, MCPToolBaselineFileName)
	tmp, err := os.CreateTemp(dir, ".mcp-tools-*")
	if err != nil {
		return fmt.Errorf("创建 MCP 工具基线临时文件: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("设置 MCP 工具基线权限: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("写入 MCP 工具基线: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("同步 MCP 工具基线: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭 MCP 工具基线临时文件: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("替换 MCP 工具基线 %s: %w", path, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("设置 MCP 工具基线文件权限: %w", err)
	}
	return nil
}
