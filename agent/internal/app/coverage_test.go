package app

import (
	"testing"

	"github.com/UzJu/Axivow/agent/internal/spool"
)

func TestCoverageDeltaReportsOnlyIncrements(t *testing.T) {
	prev := coverageCounters{Dropped: 3, Corrupt: 1}
	cur := coverageCounters{Dropped: 5, Corrupt: 1, WriteFailed: 2}
	delta, nonzero := coverageDelta(prev, cur)
	if !nonzero || delta.Dropped != 2 || delta.Corrupt != 0 || delta.WriteFailed != 2 {
		t.Fatalf("delta=%+v nonzero=%v", delta, nonzero)
	}
	if _, nonzero := coverageDelta(prev, prev); nonzero {
		t.Fatal("无变化不得报告缺口")
	}
}

func TestCoverageGapEventCarriesReasonAndCounts(t *testing.T) {
	ev := coverageGapEvent(coverageCounters{Corrupt: 2}, spool.Stats{Depth: 7, OldestSequence: 11}, false, 200)
	if ev == nil || ev.NativeEventName != "AxivowCoverageGap" {
		t.Fatalf("ev=%+v", ev)
	}
	fields := ev.NormalizedFields.AsMap()
	if fields["events_corrupt"] != float64(2) || fields["reason"] != "spool_corrupt" {
		t.Fatalf("fields=%v", fields)
	}
	if fields["queue_depth"] != float64(7) || fields["oldest_sequence"] != float64(11) {
		t.Fatalf("队列字段错误: %v", fields)
	}
}

func TestCoverageGapEventReasons(t *testing.T) {
	cases := map[string]struct {
		delta   coverageCounters
		unclean bool
		want    string
	}{
		"capacity":  {coverageCounters{Dropped: 1}, false, "spool_capacity"},
		"lost-tail": {coverageCounters{LostTail: 1}, false, "spool_lost_tail"},
		"write":     {coverageCounters{WriteFailed: 1}, false, "spool_write_failed"},
		"ack":       {coverageCounters{AckRejected: 1}, false, "spool_ack_rejected"},
		"unclean":   {coverageCounters{}, true, "spool_unclean_shutdown"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			ev := coverageGapEvent(tc.delta, spool.Stats{}, tc.unclean, 200)
			if ev == nil {
				t.Fatal("应生成覆盖缺口事件")
			}
			if got := ev.NormalizedFields.AsMap()["reason"]; got != tc.want {
				t.Fatalf("reason=%v，期望 %s", got, tc.want)
			}
			if tc.unclean {
				if got := ev.NormalizedFields.AsMap()["possible_loss_window_ms"]; got != float64(200) {
					t.Fatalf("掉电窗口字段=%v", got)
				}
			}
		})
	}
	if ev := coverageGapEvent(coverageCounters{}, spool.Stats{}, false, 200); ev != nil {
		t.Fatal("无缺口且正常关闭时不得生成事件")
	}
}

func TestCoverageMigrationEvent(t *testing.T) {
	ev := coverageMigrationEvent(spool.Stats{Migrated: true, MigratedRecords: 12, Depth: 3})
	if ev == nil {
		t.Fatal("迁移必须上报覆盖缺口事件")
	}
	fields := ev.NormalizedFields.AsMap()
	if fields["reason"] != "spool_migrated" || fields["events_migrated"] != float64(12) {
		t.Fatalf("fields=%v", fields)
	}
}
