package transport

import (
	"context"
	"time"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// Enqueue 把事件放入本地 spool 并唤醒发送。序号由 spool 分配并写入事件，
// 保证后端 ACK 的连续序号能推进 spool。入队失败（序列化/磁盘）已由 spool
// 消耗序号并计入覆盖缺口；这里只做限频日志。
func (c *Client) Enqueue(event *agentv1.RuntimeEvent) error {
	if event == nil {
		return nil
	}
	_, err := c.spool.AppendFunc(func(seq uint64) []byte {
		event.Sequence = seq
		data, err := proto.Marshal(event)
		if err != nil {
			c.logger.Warn("序列化事件失败", "error", err)
			return nil
		}
		return data
	})
	if err != nil {
		c.warnEnqueueFailed(err)
	}
	c.signal()
	return err
}

// SendCapabilities queues a capability report for the current stream. The
// frame is volatile: a reconnect drops a stale copy and re-mirrors the stored
// capabilities after Hello instead.
func (c *Client) SendCapabilities(caps []*agentv1.AgentCapability) {
	c.enqueueVolatile(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Capabilities{Capabilities: &agentv1.CapabilityReport{Capabilities: caps}}}, "能力报告")
}

// SendAssetSnapshot queues an asset snapshot for the current stream.
func (c *Client) SendAssetSnapshot(snap *agentv1.AssetSnapshot) {
	c.enqueueVolatile(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_AssetSnapshot{AssetSnapshot: snap}}, "资产快照")
}

// SendActionResult queues a control-action result. Uninstall reports a second
// result after purge, and that frame must survive a reconnect.
func (c *Client) SendActionResult(res *agentv1.ActionResult) error {
	if c == nil || res == nil {
		return nil
	}
	return c.enqueueFrame(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_ActionResult{ActionResult: res}})
}

// WaitOutboxDrained returns when the control outbox is empty or ctx ends.
// A frame already taken by the sender may still be inside Send.
func (c *Client) WaitOutboxDrained(ctx context.Context) error {
	if c == nil {
		return nil
	}
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		if len(c.outbox) == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// SendUpgradeResult queues an upgrade result frame. It is used for the
// post-restart confirmation produced by Installer.ConsumePending and must not
// be dropped: the result frame survives a reconnect (at-least-once).
func (c *Client) SendUpgradeResult(res *agentv1.UpgradeResult) {
	if res == nil {
		return
	}
	if err := c.enqueueFrame(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_UpgradeResult{UpgradeResult: res}}); err != nil {
		c.log().Warn("发送升级结果失败，结果帧已丢失", "error", err)
	}
}

// SendEgressReport queues one model-endpoint egress state report. Reports are
// bounded by the builder; a full outbox drops the frame rather than blocking
// the control loop.
func (c *Client) SendEgressReport(report *agentv1.EgressReport) {
	if report == nil {
		return
	}
	c.enqueueVolatile(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_EgressReport{EgressReport: report}}, "入口/出口状态报告")
}

func (c *Client) signal() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}
