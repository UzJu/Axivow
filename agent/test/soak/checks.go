package main

import (
	"errors"
	"fmt"
	"math"
)

// Sample 是一次周期性采样。
type Sample struct {
	ElapsedS        float64 `json:"elapsed_s"`
	Phase           string  `json:"phase"`
	Depth           int     `json:"spool_depth"`
	Bytes           int64   `json:"spool_bytes"`
	WriteFailed     uint64  `json:"write_failed"`
	CorruptRetired  uint64  `json:"corrupt_retired"`
	LostTail        uint64  `json:"lost_tail"`
	CapacityDropped uint64  `json:"capacity_dropped"`
	AckRejected     uint64  `json:"ack_rejected"`
	RSSKB           int64   `json:"rss_kb"`
	Goroutines      int     `json:"goroutines"`
	FDs             int     `json:"fd"`
	HeapAllocBytes  int64   `json:"heap_alloc_bytes"`
	HeapInuseBytes  int64   `json:"heap_inuse_bytes"`
	HeapSysBytes    int64   `json:"heap_sys_bytes"`
	StackInuseBytes int64   `json:"stack_inuse_bytes"`
	NumGC           uint32  `json:"num_gc"`
}

// Report 是 soak 的最终摘要。守恒判据：
//
//	Produced = Acked + FinalDepth + Dropped + CorruptRetired + LostTail + WriteFailed
//	           + 未解释缺口
//
// Dropped 只计容量淘汰（spool.Stats().CapacityDropped），且必须全部计入
// GapReported（覆盖缺口上报）。损坏/残尾/写失败额外计入 GapReported。
//
// 有界误差：Backend 采用 max-sequence ACK，会把“被淘汰/退休但仍低于 ACK 游标”
// 的序号也算作已确认，因此未解释缺口允许为负；负值绝对值不得超过
// Dropped+CorruptRetired+LostTail+WriteFailed。正值超过
// thresholds.conservation_tolerance（按 Produced 的比例）即失败。
type Report struct {
	DurationS float64 `json:"duration_s"`
	// Produced 是成功交给 transport.Enqueue 的事件数（含 spool 写失败的序号）。
	Produced    uint64 `json:"events_in"`
	Acked       uint64 `json:"events_acked"`
	FinalDepth  int    `json:"events_pending"`
	Dropped     uint64 `json:"events_dropped"`
	Corrupt     uint64 `json:"events_corrupt"`
	GapReported uint64 `json:"events_gap_reported"`

	CorruptRetired uint64 `json:"corrupt_retired"`
	LostTail       uint64 `json:"lost_tail"`
	WriteFailed    uint64 `json:"write_failed"`
	AckRejected    uint64 `json:"ack_rejected"`
	Reconnects     uint64 `json:"reconnects"`

	MaxDepth        int   `json:"max_depth"`
	MaxBytes        int64 `json:"max_bytes"`
	QueueLimitBytes int64 `json:"queue_limit_bytes"`
	Unexplained     int64 `json:"unexplained"`

	RSSKB      int64 `json:"rss_kb"`
	Goroutines int   `json:"goroutines"`
	FD         int   `json:"fd"`

	BaselineRSSKB      int64   `json:"baseline_rss_kb"`
	TailRSSKB          int64   `json:"tail_rss_kb"`
	RSSGrowthPercent   float64 `json:"rss_growth_percent"`
	BaselineFD         int     `json:"baseline_fd"`
	TailFD             int     `json:"tail_fd"`
	FDGrowth           int     `json:"fd_growth"`
	BaselineGoroutines int     `json:"baseline_goroutines"`
	TailGoroutines     int     `json:"tail_goroutines"`
	GoroutineGrowth    int     `json:"goroutine_growth"`

	Panics  int  `json:"panics"`
	Drained bool `json:"drained"`
	Pass    bool `json:"pass"`

	// GrowthEvaluated 表示运行时长足以形成 warmup 基线（>= 30s）；短于此仅观察，
	// 不把 Go runtime heap 预热当成泄漏。
	GrowthEvaluated bool `json:"growth_evaluated"`
}

// Check 应用 soak 判据；返回 nil 表示通过。
func Check(r Report, cfg Config) error {
	var errs []error

	if r.Panics > 0 {
		errs = append(errs, fmt.Errorf("进程内发生 %d 次 panic", r.Panics))
	}
	if !r.Drained {
		errs = append(errs, errors.New("恢复后队列未能排空（drain 超时）"))
	}

	limit := r.QueueLimitBytes
	if limit <= 0 {
		limit = cfg.queueLimitBytes()
	}
	if limit > 0 && r.MaxBytes > limit {
		errs = append(errs, fmt.Errorf("队列字节超过上限: max=%d > limit=%d", r.MaxBytes, limit))
	}

	allowed := conservationAllowance(r.Produced, cfg)
	accounted := int64(r.Dropped) + int64(r.CorruptRetired) + int64(r.LostTail) + int64(r.WriteFailed)
	unexplained := int64(r.Produced) - int64(r.Acked) - int64(r.FinalDepth) - accounted
	if r.GapReported < r.Dropped {
		errs = append(errs, fmt.Errorf("有 %d 条容量淘汰未计入覆盖缺口（GapReported=%d Dropped=%d）",
			r.Dropped-r.GapReported, r.GapReported, r.Dropped))
	}
	if unexplained > allowed {
		errs = append(errs, fmt.Errorf("未解释丢失 %d 条（Produced=%d Acked=%d Pending=%d 已记账缺口=%d，允许 %d）",
			unexplained, r.Produced, r.Acked, r.FinalDepth, accounted, allowed))
	}
	if -unexplained > accounted+allowed {
		errs = append(errs, fmt.Errorf("守恒记账不一致：未解释缺口 %d 超过已记录缺口 %d", unexplained, accounted))
	}

	// 资源增长判据需要足够的 warmup 样本；短于 30s 的观察性运行只报告不判定。
	// DurationS==0 表示调用方直接构造 Report 做单元判定，仍按阈值严格检查。
	if r.GrowthEvaluated || r.DurationS == 0 {
		maxG := cfg.Thresholds.MaxGoroutineGrowth
		if maxG <= 0 {
			maxG = defaultMaxGoroutineGrowth
		}
		if r.GoroutineGrowth > maxG {
			errs = append(errs, fmt.Errorf("goroutine 增长 %d 超过阈值 %d", r.GoroutineGrowth, maxG))
		}

		maxRSS := cfg.Thresholds.MaxRSSGrowthPercent
		if maxRSS <= 0 {
			maxRSS = defaultMaxRSSGrowthPercent
		}
		if r.BaselineRSSKB > 0 && r.RSSGrowthPercent > maxRSS {
			errs = append(errs, fmt.Errorf("RSS 增长 %.2f%% 超过阈值 %.2f%%", r.RSSGrowthPercent, maxRSS))
		}

		maxFD := cfg.Thresholds.MaxFDGrowth
		if maxFD <= 0 {
			maxFD = defaultMaxFDGrowth
		}
		if r.BaselineFD > 0 && r.FDGrowth > maxFD {
			errs = append(errs, fmt.Errorf("FD 增长 %d 超过阈值 %d", r.FDGrowth, maxFD))
		}
	}

	return errors.Join(errs...)
}

func conservationAllowance(produced uint64, cfg Config) int64 {
	tol := cfg.conservationTolerance()
	if tol <= 0 {
		return 0
	}
	allowed := int64(math.Ceil(float64(produced) * tol))
	if allowed < 1 {
		allowed = 1
	}
	return allowed
}
