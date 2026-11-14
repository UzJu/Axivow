package transport

import (
	"errors"
	"time"

	"github.com/UzJu/Axivow/agent/internal/spool"
)

// enqueueWarnInterval 是入队失败日志的最小间隔，避免磁盘故障时刷屏。
const enqueueWarnInterval = 30 * time.Second

// handleAck 把 Backend 的 ACK 转交给本地队列。越界 ACK 由 spool 拒绝并计数，
// 这里只记录日志；其他错误（unlink 失败等）同样只记录，游标已由 spool 推进。
func (c *Client) handleAck(through uint64) {
	if err := c.spool.Ack(through); err != nil {
		if errors.Is(err, spool.ErrAckOutOfRange) {
			c.logger.Warn("收到越界 ACK，已忽略", "through", through)
			return
		}
		c.logger.Warn("处理 Backend ACK 失败", "through", through, "error", err)
	}
}

// warnEnqueueFailed 对入队失败做限频日志；失败本身已计入 spool 统计并由
// events.go 上报为覆盖缺口。
func (c *Client) warnEnqueueFailed(err error) {
	now := time.Now().UnixNano()
	last := c.lastEnqueueWarn.Load()
	if now-last < int64(enqueueWarnInterval) {
		return
	}
	if !c.lastEnqueueWarn.CompareAndSwap(last, now) {
		return
	}
	c.logger.Warn("本地事件队列写入失败，已计入覆盖缺口", "error", err)
}
