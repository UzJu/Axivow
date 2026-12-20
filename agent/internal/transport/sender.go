package transport

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

const (
	// outboxCapacity 限制控制结果帧的积压。结果帧会阻塞等待空位（命令/升级
	// 结果不能丢）；能力/快照/报告等易失帧在满时丢弃并计数。
	outboxCapacity = 64
	// outboxBurst 是连续发送控制帧的预算：用尽后必须检查一次 wake（事件
	// flush）与心跳，防止持续命令/结果流把事件上报饿死并误触看门狗。
	outboxBurst = 8
	// stallPeriods 是看门狗阈值（心跳周期数）。检查发生在心跳 tick，
	// 因此检测上界 = stallPeriods+1 = 3 个心跳周期。
	stallPeriods = 2
)

// ErrStreamStalled 表示控制流超过 2 个心跳周期未收到任何后端消息，且本地
// 仍有已发送未确认事件；调用方应重连。
var ErrStreamStalled = errors.New("控制流超过 2 个心跳周期未收到任何后端消息且存在未确认事件")

// counters 是只增不减的 worker 计数器。
type counters struct {
	commandDeduped  atomic.Uint64
	commandDropped  atomic.Uint64
	commandSlow     atomic.Uint64
	upgradeRejected atomic.Uint64
	upgradeDeduped  atomic.Uint64
	outboxDropped   atomic.Uint64
	controlDropped  atomic.Uint64
}

// streamRun 表示一条已建立的流。send 只允许由 sender goroutine（或建流引导
// 代码，此时尚未启动 goroutine）调用，保证同一时刻只有一个 Send。
type streamRun struct {
	stream agentv1.AgentControlService_ConnectClient
	gen    uint64
}

func (s *streamRun) send(msg *agentv1.AgentMessage) error { return s.stream.Send(msg) }

// enqueueFrame 把必须送达的控制结果帧放入 outbox，队列满时阻塞等待，直到有
// 空位或 worker 生命周期结束。
func (c *Client) enqueueFrame(msg *agentv1.AgentMessage) error {
	ctx := c.workerContext()
	select {
	case c.outbox <- msg:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// enqueueVolatile 投递可丢弃的易失帧（能力/快照/egress 报告）。队列满时丢弃
// 并计数，绝不阻塞接收循环或 worker。
func (c *Client) enqueueVolatile(msg *agentv1.AgentMessage, kind string) {
	select {
	case c.outbox <- msg:
	default:
		c.stats.outboxDropped.Add(1)
		c.log().Warn("发送队列已满，丢弃帧", "kind", kind)
	}
}

// enqueueNonBlocking 尝试投递但绝不阻塞。用于 recvLoop 上的拒绝结果帧：
// 接收循环必须保持处理 ACK 的能力，丢帧由调用方计数并可被 Backend 重投。
func (c *Client) enqueueNonBlocking(msg *agentv1.AgentMessage) bool {
	select {
	case c.outbox <- msg:
		return true
	default:
		c.stats.outboxDropped.Add(1)
		return false
	}
}

// sendLoop 是唯一向流发送的 goroutine：控制结果优先，但每发送 outboxBurst
// 个控制帧就强制检查一次 wake/心跳，避免持续命令流饿死事件上报。任何 Send
// 错误都会结束本流。
func (c *Client) sendLoop(ctx context.Context, sr *streamRun, sentThrough uint64) error {
	_, _, _, interval := c.snapshotState()
	heartbeat := time.NewTicker(interval)
	defer heartbeat.Stop()
	budget := outboxBurst
	for {
		// A ready heartbeat takes priority over replay and volatile snapshots.
		select {
		case <-ctx.Done():
			return nil
		case <-heartbeat.C:
			if err := c.heartbeatTick(sr, interval); err != nil {
				return err
			}
			budget = outboxBurst
		default:
		}
		if budget == 0 {
			// 预算耗尽：优先处理积压事件（非阻塞）；否则阻塞等待事件唤醒、
			// 下一帧控制消息或心跳。内层 select 必须监听 wake，否则预算耗尽
			// 后到达的新事件会一直等到下一次心跳才被发送。
			select {
			case <-c.wake:
				next, err := c.flushOnWake(sr.stream, sentThrough)
				if err != nil {
					return err
				}
				sentThrough = next
			default:
				select {
				case <-ctx.Done():
					return nil
				case <-c.wake:
					next, err := c.flushOnWake(sr.stream, sentThrough)
					if err != nil {
						return err
					}
					sentThrough = next
				case msg := <-c.outbox:
					if err := sr.send(msg); err != nil {
						return err
					}
				case <-heartbeat.C:
					if err := c.heartbeatTick(sr, interval); err != nil {
						return err
					}
				}
			}
			budget = outboxBurst
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case msg := <-c.outbox:
			if err := sr.send(msg); err != nil {
				return err
			}
			budget--
		case <-c.wake:
			next, err := c.flushOnWake(sr.stream, sentThrough)
			if err != nil {
				return err
			}
			sentThrough = next
			budget = outboxBurst
		case <-heartbeat.C:
			if err := c.heartbeatTick(sr, interval); err != nil {
				return err
			}
			budget = outboxBurst
		}
	}
}

// flushOnWake flushes pending events for the current stream and re-arms wake
// when more records remain.
func (c *Client) flushOnWake(stream agentv1.AgentControlService_ConnectClient, sentThrough uint64) (uint64, error) {
	next, more, err := c.flush(stream, sentThrough)
	if err != nil {
		return sentThrough, err
	}
	if more {
		c.signal()
	}
	return next, nil
}

// heartbeatTick runs the application-level watchdog, then sends the heartbeat.
func (c *Client) heartbeatTick(sr *streamRun, interval time.Duration) error {
	if c.awaitingEvents() && time.Since(c.lastRecv()) > stallPeriods*interval {
		return ErrStreamStalled
	}
	return c.sendHeartbeat(sr)
}

func (c *Client) sendHeartbeat(sr *streamRun) error {
	_, policyVersion, status, _ := c.snapshotState()
	stats := c.spool.Stats()
	return sr.send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Heartbeat{
		Heartbeat: buildHeartbeat(policyVersion, status, uint64(stats.Depth), c.spool.LastAcked(), time.Now()),
	}})
}

// buildHeartbeat snapshots the periodic state report, including the current
// device name so a system rename reaches the console without re-enrollment.
func buildHeartbeat(policyVersion, status string, spoolDepth, lastAcked uint64, now time.Time) *agentv1.AgentHeartbeat {
	return &agentv1.AgentHeartbeat{
		ObservedAtUnixNano: now.UnixNano(),
		Status:             status,
		PolicyVersion:      policyVersion,
		SpoolDepth:         spoolDepth,
		LastAckedSequence:  lastAcked,
		Hostname:           platform.Hostname(),
	}
}

// awaitingEvents reports whether this connection sent events the Backend has
// not ACKed while the spool still holds records. An empty spool (all records
// retired or evicted) must not arm the watchdog forever.
func (c *Client) awaitingEvents() bool {
	return c.lastSentEvents.Load() > c.spool.LastAcked() && c.spool.Depth() > 0
}

// purgeVolatileOutbox drops volatile frames left over from a previous stream
// and keeps control result frames (ActionResult/UpgradeResult), which are
// re-sent at-least-once on the new stream.
func (c *Client) purgeVolatileOutbox() int {
	var keep []*agentv1.AgentMessage
	dropped := 0
	for {
		select {
		case msg := <-c.outbox:
			if isVolatileFrame(msg) {
				dropped++
				continue
			}
			keep = append(keep, msg)
		default:
			dropped += c.requeueKept(keep)
			return dropped
		}
	}
}

// requeueKept puts cross-stream frames back into the outbox. Volatile frames
// are counted as dropped; a control result frame is never dropped silently:
// when it cannot be retained it increments ControlDropped and logs an Error.
func (c *Client) requeueKept(keep []*agentv1.AgentMessage) int {
	dropped := 0
	for _, msg := range keep {
		select {
		case c.outbox <- msg:
		default:
			dropped++
			if isVolatileFrame(msg) {
				c.stats.outboxDropped.Add(1)
				continue
			}
			c.stats.controlDropped.Add(1)
			c.log().Error("重连时无法保留控制结果帧，已丢弃", "frame", frameKind(msg))
		}
	}
	return dropped
}

// frameKind names a control frame for logs without exposing its payload.
func frameKind(msg *agentv1.AgentMessage) string {
	switch msg.GetBody().(type) {
	case *agentv1.AgentMessage_ActionResult:
		return "action_result"
	case *agentv1.AgentMessage_UpgradeResult:
		return "upgrade_result"
	case *agentv1.AgentMessage_AssetSnapshot:
		return "asset_snapshot"
	case *agentv1.AgentMessage_Capabilities:
		return "capabilities"
	case *agentv1.AgentMessage_EgressReport:
		return "egress_report"
	case *agentv1.AgentMessage_Heartbeat:
		return "heartbeat"
	case *agentv1.AgentMessage_Events:
		return "events"
	default:
		return "unknown"
	}
}

// drainWake clears stale wake signals so a new stream does not replay the
// previous stream's backpressure instantly.
func (c *Client) drainWake() {
	for {
		select {
		case <-c.wake:
		default:
			return
		}
	}
}

func isVolatileFrame(msg *agentv1.AgentMessage) bool {
	switch msg.GetBody().(type) {
	case *agentv1.AgentMessage_AssetSnapshot,
		*agentv1.AgentMessage_Capabilities,
		*agentv1.AgentMessage_EgressReport:
		return true
	}
	return false
}
