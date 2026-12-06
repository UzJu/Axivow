package app

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

// spoolCursorMark 用于去重回收游标写入：文件身份、大小或偏移变化时才落盘。
type spoolCursorMark struct {
	dev, ino    uint64
	hasIdentity bool
	size        int64
	offset      int64
}

// daemonSpool 判断路径是否属于守护进程自己的可写 spool（含 .1 段）。
func (a *App) daemonSpool(path string) bool {
	own := strings.TrimSuffix(a.config.EventSpoolPath(), agentruntime.EventSegmentSuffix)
	return own != "" && strings.TrimSuffix(path, agentruntime.EventSegmentSuffix) == own
}

// machineStateDir 返回机器级 state 目录；回收游标写在这里而不是用户 home。
func (a *App) machineStateDir() string {
	if dir := filepath.Dir(a.config.PolicyCachePath()); dir != "" && dir != "." {
		return dir
	}
	return platform.DefaultStateDir()
}

// writeSpoolCursor 把已持久化的用户 spool 消费位置交给 helper；只有文件身份、
// 大小或偏移变化时才重写。写失败只限频告警，回收退化到写者有界轮转。
func (a *App) writeSpoolCursor(path string, cursor agentruntime.EventCursor, marks map[string]spoolCursorMark, warnAt map[string]time.Time) {
	dev, ino, hasIdentity := cursor.Identity()
	mark := spoolCursorMark{dev: dev, ino: ino, hasIdentity: hasIdentity, size: cursor.Size(), offset: cursor.Offset()}
	if marks[path] == mark {
		return
	}
	if err := agentruntime.WriteReclaimCursor(a.machineStateDir(), path, cursor); err != nil {
		now := time.Now()
		if last, ok := warnAt[path]; !ok || now.Sub(last) >= spoolGapWindow {
			warnAt[path] = now
			a.logger.Warn("写入用户事件 spool 回收游标失败", "path", path, "error", err)
		}
		return
	}
	marks[path] = mark
}

// cursorForPath 在轮转后把活动段游标迁移到同一 spool 的 .1 段，避免把刚
// 读过的段重新上传。只允许同一 base 的两段之间迁移，避免 inode 复用让陈旧
// 游标误配到其他文件。
func cursorForPath(cursors map[string]agentruntime.EventCursor, path string) agentruntime.EventCursor {
	current := cursors[path]
	info, err := os.Lstat(path)
	if err != nil {
		return current
	}
	if current.SameFile(info) {
		return current
	}
	base := strings.TrimSuffix(path, agentruntime.EventSegmentSuffix)
	for otherPath, other := range cursors {
		if otherPath == path {
			continue
		}
		if strings.TrimSuffix(otherPath, agentruntime.EventSegmentSuffix) != base {
			continue
		}
		if other.SameFile(info) {
			return other
		}
	}
	return current
}
