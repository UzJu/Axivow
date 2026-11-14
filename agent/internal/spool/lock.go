package spool

import (
	"errors"
	"sync"
)

// ErrQueueLocked 表示同一队列目录已被其他进程占用。
var ErrQueueLocked = errors.New("本地事件队列已被其他进程占用")

var memLocks sync.Map

// lockQueue 取得队列目录的单实例锁。
// 真实文件系统走 OS 级独占（flock / Windows 独占句柄）；测试注入的假文件
// 系统使用进程内按目录加锁，避免触碰真实路径。
func lockQueue(fs fileOps, dir string) (func() error, error) {
	if _, ok := fs.(osFS); ok {
		return lockQueueOS(dir)
	}
	if _, loaded := memLocks.LoadOrStore(dir, struct{}{}); loaded {
		return nil, ErrQueueLocked
	}
	return func() error {
		memLocks.Delete(dir)
		return nil
	}, nil
}
