package transport

import (
	"google.golang.org/protobuf/proto"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// 一个事件批次的边界。字节上限决定成败：gRPC 服务端按字节拒绝超限消息，
// 而被拒绝的批次永远不会被 ACK，会随重连无限重发。提速只来自每批更多事件
// 带来的更少往返与更少数据库事务，不靠放大字节数、突发量、压缩或重复流量：
// 单批仍为 1 MiB，1000 条与 Backend eventInsertChunkSize 对齐，一批即一个
// 插入块；在途窗口（inflight.go）随之限制为 2 MiB，端侧内存与用户带宽上限
// 都不变。
const (
	maxEventBatchCount = 1000
	maxEventBatchBytes = 1 << 20
)

// flush sends pending events newer than after using ReadBatch's byte budget and
// returns the spool cursor (last sequence read or retired). more reports that
// records remain, so the caller can drain the spool without waiting for a new
// event to arrive.
func (c *Client) flush(stream agentv1.AgentControlService_ConnectClient, after uint64) (uint64, bool, error) {
	if !c.canSendBatch() {
		return after, false, nil
	}
	if lastAcked := c.spool.LastAcked(); lastAcked > after {
		after = lastAcked
	}
	batch := &agentv1.RuntimeEventBatch{}
	cursor := after
	budget := maxEventBatchBytes
	retired := 0
	more := false
	sentMax := after
	for len(batch.Events) < maxEventBatchCount {
		requested := maxEventBatchCount - len(batch.Events)
		events, nextAfter, err := c.spool.ReadBatch(cursor, requested, budget)
		if err != nil {
			return cursor, false, err
		}
		if len(events) == 0 {
			cursor = nextAfter
			break
		}
		for _, ev := range events {
			var re agentv1.RuntimeEvent
			if err := proto.Unmarshal(ev.Data, &re); err != nil {
				// W1 契约：损坏记录必须显式 Retire 并计入缺口，不得静默推进。
				if rerr := c.spool.Retire(ev.Sequence, "unmarshal_failed"); rerr != nil {
					c.log().Warn("回收损坏事件失败", "sequence", ev.Sequence, "error", rerr)
				}
				c.noteSkipped(ev.Sequence)
				retired++
				continue
			}
			batch.Events = append(batch.Events, &re)
			c.recordSent(ev.Sequence, re.GetEventId())
			c.sentCount.Add(1)
			sentMax = ev.Sequence
			budget -= proto.Size(&re)
			if budget < 0 {
				budget = 0 // 单条超预算事件仍发送；gRPC 8MiB 上限兜底
			}
		}
		cursor = nextAfter
		if budget <= 0 {
			// 预算已耗尽：不能再用 maxBytes=0（=不限制）继续读，否则会把
			// 整个积压塞进一条消息。
			more = true
			break
		}
		if len(events) == requested {
			more = true
			continue
		}
		// ReadBatch 返回数量不足：可能已到队尾，也可能下一条记录超出剩余
		// 字节预算。用一次无预算探测区分，避免剩余积压等到下一条新事件。
		if probe, _, perr := c.spool.ReadBatch(cursor, 1, 0); perr == nil && len(probe) > 0 {
			more = true
		}
		break
	}
	if retired > 0 {
		c.recordSkipped()
	}
	if len(batch.Events) == 0 {
		// 只有损坏记录：游标已随显式 Retire 前进，继续排空（more=true），
		// 否则等待后续 ACK 的 signal()。
		return cursor, retired > 0 && cursor > after, nil
	}
	if err := stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Events{Events: batch}}); err != nil {
		c.maybeRetirePoisonBatch(batch.Events[0].GetSequence(), err)
		return cursor, more, err
	}
	c.recordInflight(sentMax, int64(proto.Size(batch)))
	// 只有真正发出的 spool 序号才算“已发未确认”；本地 Retire 的损坏序号不影响看门狗。
	c.lastSentEvents.Store(sentMax)
	return cursor, more || retired > 0, nil
}
