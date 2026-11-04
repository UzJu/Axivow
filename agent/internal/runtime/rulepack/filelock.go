package rulepack

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// 会话状态文件是跨进程共享的：helper 与 CLI 回退可能同时评估同一事件。
// 没有跨进程互斥时两次读改写会互相覆盖，污点时间戳、资源计数和用量会被
// 重复累计或丢失。这里用 O_EXCL 创建锁文件实现三平台通用的有界互斥，
// 不依赖 syscall.Flock（Windows 缺失）。
const (
	stateLockFileName = "rulepack-session.lock"
	// staleLockAge 之后视为持锁进程已退出。评估路径本身的超时预算远小于该值；
	// 只有进程被强杀才会遗留锁文件。
	staleLockAge = 30 * time.Second
	// lockRetryInterval 是自旋间隔；锁持有时间以毫秒计。
	lockRetryInterval = 2 * time.Millisecond
	// stateLockTimeout 是单次评估等待锁的预算。Hook 的总超时预算由产品配置
	// 控制（DeepSeek Harness 默认 5 秒），这里留出足够余量。
	stateLockTimeout = 3 * time.Second
)

// ErrLockTimeout 表示在预算内没有取得跨进程锁。调用方必须把该错误写成
// 覆盖缺口，不能当成“状态已更新”。
var ErrLockTimeout = errors.New("rulepack 状态锁超时")

// acquireStateLock 在 dir 上取得跨进程互斥锁，返回释放函数。超时返回
// ErrLockTimeout；目录不可写时返回底层错误。
func acquireStateLock(dir string, timeout time.Duration) (func(), error) {
	if dir == "" {
		return func() {}, nil
	}
	if timeout <= 0 {
		timeout = time.Second
	}
	path := filepath.Join(dir, stateLockFileName)
	deadline := time.Now().Add(timeout)
	staleRemovals := 0
	for {
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = fmt.Fprintf(file, "%d %d\n", os.Getpid(), time.Now().UnixNano())
			_ = file.Close()
			return func() { _ = os.Remove(path) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		// 持锁进程已退出（或锁文件被截断）。只允许有限次清理：删除失败
		// （例如权限问题）不能变成无上限自旋。
		if stale(path) && staleRemovals < 3 {
			staleRemovals++
			if removeErr := os.Remove(path); removeErr == nil {
				continue
			}
		}
		if time.Now().After(deadline) {
			return nil, ErrLockTimeout
		}
		time.Sleep(lockRetryInterval)
	}
}

func stale(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return time.Since(info.ModTime()) > staleLockAge
}
