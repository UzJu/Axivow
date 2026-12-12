// Package installfile 提供 Hook 安装器共享的受锁原子文件更新。
//
// Update 组合了原有的锁、写前备份、临时文件 + rename 原子替换和备份清理
// 语义，使 Claude Code 与 Codex 安装器对同一文件采用一致的并发与失败行为。
package installfile

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"time"
)

const (
	// lockSuffix 追加在目标路径后形成锁文件路径；保持与既有 Claude 安装器一致。
	lockSuffix = ".axivow.lock"
	// 锁等待上限：40 次 × 50ms = 2s。
	lockAttempts = 40
	lockInterval = 50 * time.Millisecond
	// 锁文件超过该时长未释放视为持有者已死亡。安装/卸载写入本身是秒级操作，
	// 60s 远大于正常持锁时间，同时避免永久等待遗留锁。
	lockStaleAfter = 60 * time.Second
	// tempPattern 是原子写入临时文件的前缀模式。
	tempPattern = ".axivow-settings-*"
	// backupTimeFormat 生成 path+".axivow.<UTC时间戳>.bak" 中的时间戳。
	backupTimeFormat = "20060102T150405.000000000"
)

// Update 在目标文件的排他锁内执行读-改-写。
//
// 语义：
//   - 锁文件为 path+".axivow.lock"，最多等待 2s；
//   - 文件不存在时向 mutate 传入 nil；mutate 返回 nil 表示不创建文件；
//   - mutate 返回错误时不触碰原文件；
//   - 内容未变化时不做任何写入（与原安装器的 changed 判定一致）；
//   - 写入前把原内容备份为 path+".axivow.<UTC时间戳>.bak"，沿用原文件权限；
//   - 先写同目录临时文件再 rename，失败不会留下半写目标文件。
func Update(path string, mutate func(original []byte) ([]byte, error)) error {
	unlock, err := acquireLock(path + lockSuffix)
	if err != nil {
		return err
	}
	defer unlock()

	original, err := os.ReadFile(path)
	exists := err == nil
	if errors.Is(err, os.ErrNotExist) {
		original = nil
	} else if err != nil {
		return err
	}

	updated, err := mutate(original)
	if err != nil {
		return err
	}
	if updated == nil {
		return nil
	}
	if exists && bytes.Equal(updated, original) {
		return nil
	}
	return writeAtomic(path, original, exists, updated)
}

// UpdateIfExists is Update for uninstall paths: when the target file does not
// exist there is nothing to remove, so the parent directory must not be
// created (a machine service would otherwise create root-owned product
// directories for users who never installed the product).
func UpdateIfExists(path string, mutate func(original []byte) ([]byte, error)) error {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return Update(path, mutate)
}

// RemoveOwnedBackups 只删除本安装器创建的 path+".axivow.*.bak" 备份。写入可能
// 跟随符号链接落到目标文件，备份也在目标路径旁，因此清理同样先解析链接。
func RemoveOwnedBackups(path string) {
	path = resolveWriteTarget(path)
	matches, _ := filepath.Glob(path + ".axivow.*.bak")
	for _, match := range matches {
		_ = os.Remove(match)
	}
}

// acquireLock 以 O_EXCL 创建锁文件来串行化对同一安装目标的并发写入。
func acquireLock(path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	for i := 0; i < lockAttempts; i++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_ = f.Close()
			return func() { _ = os.Remove(path) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		// 持有者被杀死时不会执行 unlock；遗留锁会让后续安装/卸载永久超时。
		// 只在锁文件超过安全阈值时删除，并按 mtime 二次确认，避免误删刚被
		// 其他进程重建的活跃锁。
		if removeStaleLock(path) {
			continue
		}
		time.Sleep(lockInterval)
	}
	return nil, errors.New("等待设置文件锁超时")
}

// removeStaleLock 删除超过 lockStaleAfter 未更新的锁文件。返回 true 表示已
// 删除，调用方应立即重试获取锁。
func removeStaleLock(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	if time.Since(info.ModTime()) < lockStaleAfter {
		return false
	}
	// 二次确认：如果删除前锁文件已被其他进程替换，保留新的锁。
	again, err := os.Stat(path)
	if err != nil || !again.ModTime().Equal(info.ModTime()) {
		return false
	}
	return os.Remove(path) == nil
}

// writeAtomic 写前备份，通过同目录临时文件 + rename 原子替换目标文件。
// 目标可能是 dotfiles 的符号链接：直接 rename 会把链接本身替换成普通文件，
// 因此写入、备份和 owner 恢复都作用在解析后的最终目标上，保留链接。
func writeAtomic(path string, original []byte, exists bool, updated []byte) error {
	path = resolveWriteTarget(path)
	mode := os.FileMode(0o600)
	var previous os.FileInfo
	if exists {
		if info, err := os.Stat(path); err == nil {
			mode = info.Mode().Perm()
			previous = info
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if exists {
		backup := path + ".axivow." + time.Now().UTC().Format(backupTimeFormat) + ".bak"
		if err := os.WriteFile(backup, original, mode); err != nil {
			return err
		}
		// 机器级服务以 root 写用户配置时，备份也要回到原属主，否则用户删不掉。
		restoreOwner(backup, previous)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), tempPattern)
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(updated); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	if previous != nil {
		restoreOwner(path, previous)
	} else {
		restoreCreated(path)
	}
	return nil
}

// resolveWriteTarget 返回真正应被写入的路径。常规文件或不存在的新文件返回
// 原路径；符号链接（包括悬空链接）返回其最终目标，使 rename 不会替换链接。
func resolveWriteTarget(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	// EvalSymlinks 要求最终目标存在；悬空链接仍应保留链接本身并创建目标。
	target, err := os.Readlink(path)
	if err != nil {
		return path
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	return filepath.Clean(target)
}
