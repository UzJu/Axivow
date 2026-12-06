package transport

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/UzJu/Axivow/agent/internal/spool"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// enqueueWarnInterval 是入队失败日志的最小间隔，避免磁盘故障时刷屏。
const enqueueWarnInterval = 30 * time.Second

const (
	// ackGapReportWindow 限流 spool.ack_rejected 覆盖事件：每窗口最多一条。
	ackGapReportWindow = time.Minute
	// ackMissingRetryLimit 是同一序号连续缺失确认后允许跳过的次数，避免
	// 后端永久忽略某条事件时整流卡死。
	ackMissingRetryLimit = 3
	// sendPoisonRetryLimit 是同一批次首序号连续发送失败后允许回收的次数。
	sendPoisonRetryLimit = 3
)

// ackGapStats 累计被拒绝/因缺失而回收的事件，用于限频上报覆盖缺口。
type ackGapStats struct {
	Rejected   uint64
	Missing    uint64
	Reasons    map[string]uint64
	LastSeq    uint64
	LastReport time.Time
}

// handleAck 处理完整 AgentAck：accepted_event_ids / acknowledged_through_sequence /
// rejected。只有未带任何接受/拒绝明细的旧式 ACK 才按 max-seq 全量推进；
// 有明细时计算安全游标，绝不因 max-seq 连带删除被拒绝或缺失的事件。
func (c *Client) handleAck(ack *agentv1.AgentAck) {
	if ack == nil {
		return
	}
	// 窗口按后端已处理到的最高序号释放；安全 spool 游标可能在 rejected
	// 事件处停留，不能用来释放窗口，否则会永久卡住发送。
	c.acknowledgeInflight(ack.GetAcknowledgedThroughSequence())
	maxSeq := ack.GetAcknowledgedThroughSequence()
	accepted := make(map[string]struct{}, len(ack.GetAcceptedEventIds()))
	for _, id := range ack.GetAcceptedEventIds() {
		accepted[id] = struct{}{}
	}
	rejected := make(map[string]string, len(ack.GetRejected()))
	for _, r := range ack.GetRejected() {
		if r != nil {
			rejected[r.GetEventId()] = r.GetReason()
		}
	}
	if len(accepted) == 0 && len(rejected) == 0 {
		// 兼容只带 max-seq 的旧式/简化 ACK：保持既有全量确认语义。
		c.forwardAck(maxSeq)
		return
	}
	through := c.safeAckCursor(maxSeq, accepted, rejected)
	c.forwardAck(through)
	c.recordAckGap()
	if through < maxSeq {
		c.log().Warn("ACK 未覆盖全部已发送事件，游标停在首个被拒绝/缺失序号之前",
			"through", through, "ack_max", maxSeq)
	}
}

// forwardAck 把安全游标交给本地队列。越界 ACK 由 spool 拒绝并计数，这里只
// 记录日志；其他错误（unlink 失败等）同样只记录，游标已由 spool 推进。
func (c *Client) forwardAck(through uint64) {
	if err := c.spool.Ack(through); err != nil {
		if errors.Is(err, spool.ErrAckOutOfRange) {
			c.log().Warn("收到越界 ACK，已忽略", "through", through)
			return
		}
		c.log().Warn("处理 Backend ACK 失败", "through", through, "error", err)
		return
	}
	c.pruneSent(through)
}

// recordSent 记录一条已发送事件的 event_id→sequence 映射，供 ACK 计算安全游标。
func (c *Client) recordSent(seq uint64, eventID string) {
	c.ackMu.Lock()
	if c.ackPending == nil {
		c.ackPending = map[uint64]string{}
	}
	c.ackPending[seq] = eventID
	c.ackMu.Unlock()
}

// pruneSent 删除游标已覆盖的映射，避免长期积压。
func (c *Client) pruneSent(through uint64) {
	c.ackMu.Lock()
	for seq := range c.ackPending {
		if seq <= through {
			delete(c.ackPending, seq)
		}
	}
	c.ackMu.Unlock()
}

// forgetSent 删除单条映射（本地回收后不再等待确认）。
func (c *Client) forgetSent(seq uint64) {
	c.ackMu.Lock()
	delete(c.ackPending, seq)
	c.ackMu.Unlock()
}

// safeAckCursor 按序号升序遍历已发送事件：接受的推进游标；显式 rejected 的
// 事件立即回收并成为游标边界（不重试无限）；缺失事件先等待重发，连续缺失
// 达到上限后回收并跳过。返回游标永远不会越过被拒绝或缺失的序号。
func (c *Client) safeAckCursor(maxSeq uint64, accepted map[string]struct{}, rejected map[string]string) uint64 {
	c.ackMu.Lock()
	defer c.ackMu.Unlock()
	safe := c.spool.LastAcked()

	// 显式拒绝的事件：回收并计数，同时记录为不可越过的序号边界。
	rejectedSeqs := make(map[uint64]struct{}, len(rejected))
	tracked := make(map[string]struct{}, len(rejected))
	for seq, id := range c.ackPending {
		reason, isRejected := rejected[id]
		if !isRejected {
			continue
		}
		delete(c.ackPending, seq)
		rejectedSeqs[seq] = struct{}{}
		tracked[id] = struct{}{}
		c.noteAckGap(reason, 1, 0, seq)
		_ = c.spool.Retire(seq, "ack_rejected:"+reason)
	}
	for id, reason := range rejected {
		if _, ok := tracked[id]; !ok {
			// 已不在发送窗口内的拒绝事件仍要计数，避免原因被静默丢弃。
			c.noteAckGap(reason, 1, 0, 0)
		}
	}
	nextRejected := uint64(0)
	for seq := range rejectedSeqs {
		if seq > safe && (nextRejected == 0 || seq < nextRejected) {
			nextRejected = seq
		}
	}

	seqs := make([]uint64, 0, len(c.ackPending))
	for seq := range c.ackPending {
		if seq <= maxSeq {
			seqs = append(seqs, seq)
		}
	}
	sort.Slice(seqs, func(i, j int) bool { return seqs[i] < seqs[j] })
	for _, seq := range seqs {
		if nextRejected != 0 && seq > nextRejected {
			break
		}
		id := c.ackPending[seq]
		if seq <= safe {
			delete(c.ackPending, seq)
			continue
		}
		if _, ok := accepted[id]; !ok {
			if seq == c.ackBlockedSeq {
				c.ackMissingCnt++
			} else {
				c.ackBlockedSeq, c.ackMissingCnt = seq, 1
			}
			if c.ackMissingCnt < ackMissingRetryLimit {
				break
			}
			// 有界跳过：同一序号连续缺失多次，回收并继续，避免整流永久卡死。
			delete(c.ackPending, seq)
			_ = c.spool.Retire(seq, "ack_missing_after_retries")
			c.noteAckGap("", 0, 1, seq)
			c.ackBlockedSeq, c.ackMissingCnt = 0, 0
			safe = seq
			continue
		}
		delete(c.ackPending, seq)
		safe = seq
	}
	return safe
}

// noteAckGap 累计一次拒绝/缺失分类。
func (c *Client) noteAckGap(reason string, rejected, missing, seq uint64) {
	c.ackGapMu.Lock()
	defer c.ackGapMu.Unlock()
	c.ackGap.Rejected += rejected
	c.ackGap.Missing += missing
	if reason != "" {
		if c.ackGap.Reasons == nil {
			c.ackGap.Reasons = map[string]uint64{}
		}
		c.ackGap.Reasons[reason]++
	}
	if seq > c.ackGap.LastSeq {
		c.ackGap.LastSeq = seq
	}
}

// recordAckGap 每窗口最多上报一条 spool.ack_rejected 覆盖缺口，携带拒绝原因
// 与计数；不携带事件正文。
func (c *Client) recordAckGap() {
	c.ackGapMu.Lock()
	if c.ackGap.Rejected == 0 && c.ackGap.Missing == 0 {
		c.ackGapMu.Unlock()
		return
	}
	if time.Since(c.ackGap.LastReport) < ackGapReportWindow {
		c.ackGapMu.Unlock()
		return
	}
	rejected, missing, last := c.ackGap.Rejected, c.ackGap.Missing, c.ackGap.LastSeq
	reasons := formatAckReasons(c.ackGap.Reasons)
	c.ackGap.Rejected, c.ackGap.Missing = 0, 0
	c.ackGap.Reasons = nil
	c.ackGap.LastReport = time.Now()
	c.ackGapMu.Unlock()

	now := time.Now().UTC()
	c.emitCoverageEvent(&agentv1.RuntimeEvent{
		EventId:            fmt.Sprintf("spool-ack-gap-%d", now.UnixNano()),
		AgentProduct:       "axivow-agent",
		Surface:            "daemon",
		NativeEventName:    "spool.ack_rejected",
		ObservedAtUnixNano: now.UnixNano(),
		NormalizedFields: ackGapFields(map[string]any{
			"reason":          "spool_ack_rejected",
			"rejected_count":  rejected,
			"missing_count":   missing,
			"last_sequence":   last,
			"rejected_reason": reasons,
		}),
		FieldCoverage: []*agentv1.FieldCoverage{{
			FieldPath: "spool.event",
			State:     agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_NOT_COLLECTED,
			Reason: fmt.Sprintf("后端拒绝或缺失确认 %d 条事件（序号截至 %d），已回收并上报覆盖缺口",
				rejected+missing, last),
		}},
	})
}

// formatAckReasons 把拒绝原因计数压成有界字符串（最多 5 类、200 字符）。
func formatAckReasons(reasons map[string]uint64) string {
	if len(reasons) == 0 {
		return ""
	}
	keys := make([]string, 0, len(reasons))
	for k := range reasons {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for i, k := range keys {
		if i == 5 {
			b.WriteString(",...")
			break
		}
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, "%s:%d", k, reasons[k])
	}
	out := b.String()
	if len(out) > 200 {
		out = out[:200]
	}
	return out
}

// ackGapFields 构造 protobuf Struct；失败时返回 nil（覆盖声明仍在）。
func ackGapFields(fields map[string]any) *structpb.Struct {
	out, err := structpb.NewStruct(fields)
	if err != nil {
		return nil
	}
	return out
}

// emitCoverageEvent 把覆盖缺口事件写入本地队列并唤醒发送。
func (c *Client) emitCoverageEvent(ev *agentv1.RuntimeEvent) {
	if ev == nil {
		return
	}
	_, err := c.spool.AppendFunc(func(seq uint64) []byte {
		ev.Sequence = seq
		data, merr := proto.Marshal(ev)
		if merr != nil {
			return nil
		}
		return data
	})
	if err != nil {
		c.log().Warn("覆盖缺口事件入队失败", "event", ev.GetNativeEventName(), "error", err)
		return
	}
	c.signal()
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

// noteSendFailure 统计同一批次首序号的连续发送失败。只把“批次本身可能被
// 服务端永久拒绝”的状态码计为毒批，传输层错误（EOF/Unavailable 等）不计，
// 避免重连抖动误删事件。
func (c *Client) noteSendFailure(firstSeq uint64, err error) bool {
	if !poisonSendError(err) {
		return false
	}
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	if c.sendBlockSeq != firstSeq {
		c.sendBlockSeq, c.sendBlockCount = firstSeq, 0
	}
	c.sendBlockCount++
	if c.sendBlockCount < sendPoisonRetryLimit {
		return false
	}
	c.sendBlockSeq, c.sendBlockCount = 0, 0
	return true
}

func poisonSendError(err error) bool {
	switch status.Code(err) {
	case codes.ResourceExhausted, codes.InvalidArgument, codes.OutOfRange,
		codes.FailedPrecondition, codes.Internal:
		return true
	default:
		return false
	}
}

// maybeRetirePoisonBatch 在同一个批次首序号连续被服务端拒绝（非传输层错误）
// 达到上限后回收该事件并上报覆盖缺口，避免整流因单个毒事件永久重连卡死。
func (c *Client) maybeRetirePoisonBatch(firstSeq uint64, err error) {
	if !c.noteSendFailure(firstSeq, err) {
		return
	}
	if rerr := c.spool.Retire(firstSeq, "send_failed_after_retries"); rerr != nil {
		c.log().Warn("回收毒批首事件失败", "sequence", firstSeq, "error", rerr)
		return
	}
	c.forgetSent(firstSeq)
	c.noteSkipped(firstSeq)
	c.recordSkipped()
	c.log().Warn("同一首序号连续发送失败，已回收并跳过该事件", "sequence", firstSeq, "error", err)
}
