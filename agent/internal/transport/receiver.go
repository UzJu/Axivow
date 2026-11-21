package transport

import (
	"context"
	"fmt"
	"time"

	"google.golang.org/protobuf/proto"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

const (
	// policyQueueCap = 1：策略必须串行，且新快照覆盖未执行的旧快照。
	policyQueueCap = 1
	// commandQueueCap 限制待执行命令积压；满时丢弃投递，由 Backend 重投，
	// 而不是无界占用内存。
	commandQueueCap = 32
	// upgradeQueueCap = 1：升级单飞，执行期间出现的新 offer 直接拒绝。
	upgradeQueueCap = 1

	// policyApplyTimeout 限制一次策略校验/落盘/egress 应用（egress 的 20s
	// 预算是其子操作）。
	policyApplyTimeout = 30 * time.Second
	// upgradeApplyTimeout 限制下载+落盘，且不晚于 offer deadline。
	upgradeApplyTimeout = 10 * time.Minute
	// commandSlowThreshold 超过即记录 Warn；OS 进程操作不可中断，不强制取消。
	commandSlowThreshold = 30 * time.Second
	// skipReportWindow 限流 spool.skipped 覆盖事件：每窗口最多一条。
	skipReportWindow = time.Minute
	// skipRecentLimit 是覆盖事件里保留的最近跳过序号数量。
	skipRecentLimit = 10
)

// recvLoop 只做 ACK 与投递；任何回调都不在接收路径上执行，ACK 不会被慢回调阻塞。
func (c *Client) recvLoop(ctx context.Context, sr *streamRun) error {
	ready := c.callbacks.OnReady
	for {
		msg, err := sr.stream.Recv()
		if err != nil {
			return err
		}
		c.noteRecv()
		if ready != nil && msg.GetWelcome() != nil {
			ready()
			ready = nil
		}
		switch body := msg.GetBody().(type) {
		case *agentv1.BackendMessage_Ack:
			// ACK 契约归 W1：handleAck 钳制 max-seq 并维护 spool 游标；
			// recvLoop 不直接操作 spool。之后发一次 wake，让 flush 立即重试。
			c.handleAck(body.Ack.GetAcknowledgedThroughSequence())
			c.signal()
		case *agentv1.BackendMessage_Policy:
			c.dispatchPolicy(body.Policy)
		case *agentv1.BackendMessage_UpgradeOffer:
			c.dispatchUpgrade(body.UpgradeOffer)
		case *agentv1.BackendMessage_Command:
			c.dispatchCommand(body.Command)
		}
	}
}

func (c *Client) noteRecv() { c.lastRecvUnix.Store(time.Now().UnixNano()) }

func (c *Client) lastRecv() time.Time { return time.Unix(0, c.lastRecvUnix.Load()) }

// dispatchPolicy enqueues a snapshot with cap-1 overwrite semantics: an
// unexecuted older snapshot is merged into the newest one.
func (c *Client) dispatchPolicy(p *agentv1.PolicySnapshot) {
	if p == nil {
		return
	}
	select {
	case c.policyQ <- p:
	default:
		select { // 丢弃未执行的旧快照，保留最新
		case <-c.policyQ:
		default:
		}
		select {
		case c.policyQ <- p:
		default:
		}
		c.log().Warn("策略应用积压，已合并为最新快照", "version", p.GetPolicyVersion())
	}
}

func (c *Client) policyWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case p := <-c.policyQ:
			pctx, cancel := context.WithTimeout(ctx, policyApplyTimeout)
			var err error
			if c.callbacks.OnPolicy != nil {
				err = c.callbacks.OnPolicy(pctx, p.GetPolicyVersion(), p.GetExpiresAtUnixNano(), p.GetPolicyYaml(), p.GetSignature())
			}
			cancel()
			if err != nil {
				c.log().Warn("应用平台策略失败，保留原策略", "version", p.GetPolicyVersion(), "error", err)
			} else {
				c.log().Info("已应用平台策略", "version", p.GetPolicyVersion())
			}
		}
	}
}

// dispatchCommand enqueues a command after an in-flight dedupe check. The same
// CommandId never runs concurrently; a duplicate arriving after completion is
// executed again so the journal can replay the recorded result.
func (c *Client) dispatchCommand(cmd *agentv1.ControlCommand) {
	if cmd == nil {
		return
	}
	c.commandMu.Lock()
	if _, busy := c.commandInflight[cmd.CommandId]; busy {
		c.commandMu.Unlock()
		c.stats.commandDeduped.Add(1)
		return
	}
	c.commandInflight[cmd.CommandId] = struct{}{}
	c.commandMu.Unlock()
	select {
	case c.commandQ <- cmd:
	default:
		c.commandMu.Lock()
		delete(c.commandInflight, cmd.CommandId)
		c.commandMu.Unlock()
		c.stats.commandDropped.Add(1)
		c.log().Warn("控制命令队列已满，丢弃本次投递；后端将重投", "command_id", cmd.CommandId)
	}
}

func (c *Client) commandWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case cmd := <-c.commandQ:
			started := time.Now()
			var result *agentv1.ActionResult
			if c.callbacks.OnCommand != nil {
				result = c.callbacks.OnCommand(cmd)
			}
			if result == nil {
				result = &agentv1.ActionResult{
					ActionId:            cmd.CommandId,
					CommandId:           cmd.CommandId,
					Status:              agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED,
					Reason:              "未配置处理程序",
					CompletedAtUnixNano: time.Now().UnixNano(),
				}
			}
			c.commandMu.Lock()
			delete(c.commandInflight, cmd.CommandId)
			c.commandMu.Unlock()
			if d := time.Since(started); d > commandSlowThreshold {
				c.stats.commandSlow.Add(1)
				c.log().Warn("控制命令执行缓慢", "command_id", cmd.CommandId, "elapsed", d)
			}
			if err := c.enqueueFrame(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_ActionResult{ActionResult: result}}); err != nil {
				c.log().Warn("命令结果无法送出，工作进程已停止", "command_id", cmd.CommandId, "error", err)
				return
			}
		}
	}
}

// dispatchUpgrade enqueues an offer single-flight. An offer arriving while one
// is executing (busy flag) or queued is rejected immediately instead of queued,
// so the same release is never applied twice concurrently.
func (c *Client) dispatchUpgrade(offer *agentv1.UpgradeOffer) {
	if offer == nil {
		return
	}
	if !c.upgradeBusy.CompareAndSwap(false, true) {
		c.rejectUpgrade(offer, "已有升级任务在执行")
		return
	}
	select {
	case c.upgradeQ <- offer:
	default:
		c.upgradeBusy.Store(false)
		c.rejectUpgrade(offer, "已有升级任务在执行")
	}
}

func (c *Client) rejectUpgrade(offer *agentv1.UpgradeOffer, reason string) {
	c.stats.upgradeRejected.Add(1)
	reject := &agentv1.UpgradeResult{
		JobId:       offer.JobId,
		FromVersion: c.agentVersion,
		ToVersion:   offer.Version,
		Stage:       agentv1.UpgradeStage_UPGRADE_STAGE_OFFERED,
		Outcome:     agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED,
		Reason:      reason,
	}
	if ok := c.enqueueNonBlocking(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_UpgradeResult{UpgradeResult: reject}}); !ok {
		c.log().Warn("发送队列已满，丢弃升级拒绝结果；后端会重新下发", "job_id", offer.JobId)
	}
}

func (c *Client) upgradeWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case offer := <-c.upgradeQ:
			// 超时取 min(upgradeApplyTimeout, offer 剩余期限)，绝不超过 offer deadline。
			timeout := upgradeApplyTimeout
			if deadline := offer.GetDeadlineUnixNano(); deadline > 0 {
				if remaining := time.Until(time.Unix(0, deadline)); remaining < timeout {
					timeout = remaining
				}
			}
			if timeout <= 0 {
				timeout = time.Second
			}
			uctx, cancel := context.WithTimeout(ctx, timeout)
			var result *agentv1.UpgradeResult
			if c.callbacks.OnUpgradeOffer != nil {
				result = c.callbacks.OnUpgradeOffer(uctx, offer)
			}
			cancel()
			if result == nil {
				result = &agentv1.UpgradeResult{
					JobId:       offer.JobId,
					FromVersion: c.agentVersion,
					ToVersion:   offer.Version,
					Stage:       agentv1.UpgradeStage_UPGRADE_STAGE_OFFERED,
					Outcome:     agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED,
					Reason:      "未配置升级处理程序",
				}
			}
			if err := c.enqueueFrame(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_UpgradeResult{UpgradeResult: result}}); err != nil {
				c.upgradeBusy.Store(false)
				c.log().Warn("升级结果无法送出，工作进程已停止", "job_id", offer.JobId, "error", err)
				return
			}
			c.upgradeBusy.Store(false)
		}
	}
}

// skipStats accumulates retired (corrupt) sequences between report windows.
type skipStats struct {
	Total      uint64
	Count      uint64
	First      uint64
	Last       uint64
	Recent     []uint64
	LastReport time.Time
}

// noteSkipped records a retired sequence for the coverage-gap report.
func (c *Client) noteSkipped(seq uint64) {
	c.skipMu.Lock()
	defer c.skipMu.Unlock()
	c.skipStats.Total++
	c.skipStats.Count++
	if c.skipStats.First == 0 {
		c.skipStats.First = seq
	}
	c.skipStats.Last = seq
	c.skipStats.Recent = append(c.skipStats.Recent, seq)
	if len(c.skipStats.Recent) > skipRecentLimit {
		c.skipStats.Recent = c.skipStats.Recent[len(c.skipStats.Recent)-skipRecentLimit:]
	}
}

// recordSkipped emits at most one spool.skipped coverage event per window.
// The event goes through the same Enqueue path as runtime events; a write
// failure is counted by the spool and surfaced as a coverage gap there.
func (c *Client) recordSkipped() {
	c.skipMu.Lock()
	if c.skipStats.Count == 0 || time.Since(c.skipStats.LastReport) < skipReportWindow {
		c.skipMu.Unlock()
		return
	}
	count, first, last := c.skipStats.Count, c.skipStats.First, c.skipStats.Last
	c.skipStats.Count = 0
	c.skipStats.First = 0
	c.skipStats.Last = 0
	c.skipStats.Recent = nil
	c.skipStats.LastReport = time.Now()
	c.skipMu.Unlock()

	_, _ = c.spool.AppendFunc(func(seq uint64) []byte {
		ev := &agentv1.RuntimeEvent{
			EventId:            fmt.Sprintf("spool-skip-%d", time.Now().UnixNano()),
			Sequence:           seq,
			AgentProduct:       "axivow-agent",
			Surface:            "daemon",
			NativeEventName:    "spool.skipped",
			ObservedAtUnixNano: time.Now().UnixNano(),
			FieldCoverage: []*agentv1.FieldCoverage{{
				FieldPath: "spool.event",
				State:     agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_NOT_COLLECTED,
				Reason:    fmt.Sprintf("本地队列中有 %d 条事件无法解析（序号 %d..%d），已回收并上报覆盖缺口", count, first, last),
			}},
		}
		data, err := proto.Marshal(ev)
		if err != nil {
			return nil
		}
		return data
	})
	c.signal()
}
