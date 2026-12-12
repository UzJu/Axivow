package transport

const (
	// maxInflightBatches 限制已发但未 ACK 的事件批次数。后端在持久化提交后
	// 才回 ACK，窗口把重连后的洪泛变成有界的流水线。
	maxInflightBatches = 2
	// maxInflightBytes 限制未 ACK 批次的近似字节数：2 个 1 MiB 批次，仍是
	// 与端点规模无关的常数。提高批次数不放宽字节上限，避免为提速抬高用户带宽。
	maxInflightBytes = 2 << 20
)

type inflightBatch struct {
	through uint64
	bytes   int64
}

// canSendBatch 报告窗口是否还有空间。窗口满时调用方应直接返回，等待 ACK
// 的 signal，而不是自旋。
func (c *Client) canSendBatch() bool {
	c.inflightMu.Lock()
	defer c.inflightMu.Unlock()
	return len(c.inflight) < maxInflightBatches && c.inflightBytes < maxInflightBytes
}

// recordInflight 登记一个已成功 Send 的批次。
func (c *Client) recordInflight(through uint64, bytes int64) {
	c.inflightMu.Lock()
	defer c.inflightMu.Unlock()
	c.inflight = append(c.inflight, inflightBatch{through: through, bytes: bytes})
	c.inflightBytes += bytes
}

// acknowledgeInflight 释放已被 ACK 覆盖的批次，返回是否释放了至少一个。
// through 使用 ACK 的 acknowledged_through_sequence（后端已处理的最高序号），
// 即使安全 spool 游标因 rejected 事件停在更早位置，窗口也不会永久占满。
func (c *Client) acknowledgeInflight(through uint64) bool {
	c.inflightMu.Lock()
	defer c.inflightMu.Unlock()
	released := false
	for len(c.inflight) > 0 && c.inflight[0].through <= through {
		c.inflightBytes -= c.inflight[0].bytes
		c.inflight = c.inflight[1:]
		released = true
	}
	return released
}

// resetInflight 在建立新流时清空窗口：上一代流上的批次永远不会再被 ACK，
// 若不清空，重连后的首次 flush 会被旧窗口挡住。
func (c *Client) resetInflight() {
	c.inflightMu.Lock()
	defer c.inflightMu.Unlock()
	c.inflight = nil
	c.inflightBytes = 0
}
