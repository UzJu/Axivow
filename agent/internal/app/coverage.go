package app

import (
	"time"

	"google.golang.org/protobuf/types/known/structpb"

	"github.com/UzJu/Axivow/agent/internal/spool"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// coverageCounters 是覆盖缺口分类计数的快照，用于按增量上报。
type coverageCounters struct {
	Dropped     uint64 // CapacityDropped
	Corrupt     uint64 // CorruptRetired
	LostTail    uint64
	WriteFailed uint64
	AckRejected uint64
}

func coverageCountersFromStats(st spool.Stats) coverageCounters {
	return coverageCounters{
		Dropped:     st.CapacityDropped,
		Corrupt:     st.CorruptRetired,
		LostTail:    st.LostTail,
		WriteFailed: st.WriteFailed,
		AckRejected: st.AckRejected,
	}
}

// coverageDelta 返回相对上一次快照的增量，并报告是否存在非零增量。
// 计数理论上单调；出现回退（重启重建）时按 0 处理，避免负数。
func coverageDelta(prev, cur coverageCounters) (coverageCounters, bool) {
	sub := func(c, p uint64) uint64 {
		if c < p {
			return 0
		}
		return c - p
	}
	d := coverageCounters{
		Dropped:     sub(cur.Dropped, prev.Dropped),
		Corrupt:     sub(cur.Corrupt, prev.Corrupt),
		LostTail:    sub(cur.LostTail, prev.LostTail),
		WriteFailed: sub(cur.WriteFailed, prev.WriteFailed),
		AckRejected: sub(cur.AckRejected, prev.AckRejected),
	}
	nonzero := d.Dropped > 0 || d.Corrupt > 0 || d.LostTail > 0 || d.WriteFailed > 0 || d.AckRejected > 0
	return d, nonzero
}

// spoolCoverageReason 取首个非零类别，保证 reason 与计数一致。
// 注意：app 包另有面向单条事件的 coverageReason 测试辅助函数，避免重名。
func spoolCoverageReason(delta coverageCounters) string {
	switch {
	case delta.Dropped > 0:
		return "spool_capacity"
	case delta.Corrupt > 0:
		return "spool_corrupt"
	case delta.LostTail > 0:
		return "spool_lost_tail"
	case delta.WriteFailed > 0:
		return "spool_write_failed"
	case delta.AckRejected > 0:
		return "spool_ack_rejected"
	default:
		return ""
	}
}

// coverageGapEvent 把覆盖缺口增量转换为端点点位事件。无增量且不需要上报
// 非正常关闭时返回 nil。
func coverageGapEvent(delta coverageCounters, st spool.Stats, unclean bool, syncWindowMS int) *agentv1.RuntimeEvent {
	nonzero := delta.Dropped > 0 || delta.Corrupt > 0 || delta.LostTail > 0 ||
		delta.WriteFailed > 0 || delta.AckRejected > 0
	if !nonzero && !unclean {
		return nil
	}
	reason := spoolCoverageReason(delta)
	if reason == "" && unclean {
		reason = "spool_unclean_shutdown"
	}
	fields := map[string]any{
		"events_dropped":      delta.Dropped,
		"events_corrupt":      delta.Corrupt,
		"events_lost_tail":    delta.LostTail,
		"events_write_failed": delta.WriteFailed,
		"ack_rejected":        delta.AckRejected,
		"queue_depth":         uint64(st.Depth),
		"oldest_sequence":     st.OldestSequence,
		"reason":              reason,
	}
	if unclean {
		fields["possible_loss_window_ms"] = syncWindowMS
	}
	normalized, err := structpb.NewStruct(fields)
	if err != nil {
		return nil
	}
	return &agentv1.RuntimeEvent{
		EventId:            newCoverageEventID(),
		Surface:            "cli",
		NativeEventName:    "AxivowCoverageGap",
		NormalizedFields:   normalized,
		ObservedAtUnixNano: time.Now().UTC().UnixNano(),
	}
}

// coverageMigrationEvent 上报一次 v1 队列迁移，避免升级过程静默。
func coverageMigrationEvent(st spool.Stats) *agentv1.RuntimeEvent {
	normalized, err := structpb.NewStruct(map[string]any{
		"events_migrated": st.MigratedRecords,
		"queue_depth":     uint64(st.Depth),
		"oldest_sequence": st.OldestSequence,
		"reason":          "spool_migrated",
	})
	if err != nil {
		return nil
	}
	return &agentv1.RuntimeEvent{
		EventId:            newCoverageEventID(),
		Surface:            "cli",
		NativeEventName:    "AxivowCoverageGap",
		NormalizedFields:   normalized,
		ObservedAtUnixNano: time.Now().UTC().UnixNano(),
	}
}
