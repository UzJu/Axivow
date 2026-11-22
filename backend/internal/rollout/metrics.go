package rollout

import (
	"context"
	"errors"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// ErrMetricsUnavailable 表示 Service 没有装配 MetricsStore；HTTP 层据此返回
// 503，而不是输出全 0 指标伪装成功。
var ErrMetricsUnavailable = errors.New("rollout: metrics store unavailable")

// PauseReasonManual 是暂停指标中唯一的兜底标签：人工暂停填写的自由文本
// pause_reason（以及空串、其他未来值）一律收敛到这里，避免把用户输入写入
// 无认证的指标出口，也避免标签基数无界。
const PauseReasonManual = "manual"

// UpgradeDuration 是 verified target 从 offered_at 到 verified_at 的耗时统计，
// 单位秒。没有样本时全部为零值。
type UpgradeDuration struct {
	Count      int64
	P50Seconds float64
	P95Seconds float64
	MaxSeconds float64
}

// MetricsSnapshot 是部署级升级计划聚合。指标不带组织标签（单组织部署），
// 避免高基数和跨组织信息泄露；状态/reason 都是枚举，标签基数有界。
type MetricsSnapshot struct {
	Rollouts map[inventory.RolloutStatus]int64
	Targets  map[inventory.RolloutTargetStatus]int64
	Waves    map[inventory.WaveStatus]int64
	// Pauses 是 pause_reason -> paused 计划数；空 reason 不计入。
	Pauses  map[string]int64
	Upgrade UpgradeDuration
}

// 以下切片是固定输出顺序，供文本出口为缺失状态补 0；顺序与升级计划 spec 的状态
// 定义一致。
var (
	AllRolloutStatuses = []inventory.RolloutStatus{
		inventory.RolloutActive, inventory.RolloutPaused, inventory.RolloutCompleted,
		inventory.RolloutAborted, inventory.RolloutRolledBack,
	}
	AllTargetStatuses = []inventory.RolloutTargetStatus{
		inventory.RolloutTargetPending, inventory.RolloutTargetOffered,
		inventory.RolloutTargetAcknowledged, inventory.RolloutTargetDownloading,
		inventory.RolloutTargetApplying, inventory.RolloutTargetRestarted,
		inventory.RolloutTargetVerified, inventory.RolloutTargetFailed,
		inventory.RolloutTargetRolledBack, inventory.RolloutTargetSkipped,
	}
	AllWaveStatuses = []inventory.WaveStatus{
		inventory.WavePending, inventory.WaveActive, inventory.WavePaused,
		inventory.WaveCompleted, inventory.WaveFailed,
	}
)

// MetricsStore 由 postgres.Store 实现；NewService 在 store 实现该接口时自动
// 注入，测试可用 WithMetricsStore 覆盖。
type MetricsStore interface {
	RolloutMetrics(ctx context.Context) (MetricsSnapshot, error)
}

// WithMetricsStore 覆盖自动注入的指标存储，供测试或可选装配使用。
func WithMetricsStore(store MetricsStore) Option {
	return func(s *Service) {
		if store != nil {
			s.metrics = store
		}
	}
}

// MetricsSnapshot 读取当前聚合计数并补齐缺失状态。计数来自数据库实时聚合，
// 不是进程内累积值，重启或多实例部署都不会漂移。
func (s *Service) MetricsSnapshot(ctx context.Context) (MetricsSnapshot, error) {
	if s.metrics == nil {
		return MetricsSnapshot{}, ErrMetricsUnavailable
	}
	snap, err := s.metrics.RolloutMetrics(ctx)
	if err != nil {
		return MetricsSnapshot{}, err
	}
	return normalizeMetrics(snap), nil
}

// normalizeMetrics 返回新快照，保证固定状态集合都有条目（缺失为 0），并让
// 暂停 map 非 nil，避免文本出口把“没出现”误读为未知。
func normalizeMetrics(snap MetricsSnapshot) MetricsSnapshot {
	return MetricsSnapshot{
		Rollouts: fillStatusCounts(snap.Rollouts, AllRolloutStatuses),
		Targets:  fillStatusCounts(snap.Targets, AllTargetStatuses),
		Waves:    fillStatusCounts(snap.Waves, AllWaveStatuses),
		Pauses:   BoundedPauseReasons(snap.Pauses),
		Upgrade:  snap.Upgrade,
	}
}

// BoundedPauseReasons 把暂停原因收敛为有界标签集合：只有系统自动写入的
// failure_threshold_exceeded / window_elapsed 保留原值，其余（管理员自定义
// 备注、空串及未来新增值）统一记为 manual 并合并计数。pause_reason 是用户
// 可控文本，指标出口无认证，绝不能原样输出。
func BoundedPauseReasons(counts map[string]int64) map[string]int64 {
	out := make(map[string]int64, len(counts))
	for reason, count := range counts {
		switch reason {
		case PauseReasonFailureRate, PauseReasonWindowElapsed:
			out[reason] += count
		default:
			out[PauseReasonManual] += count
		}
	}
	return out
}

// fillStatusCounts 深拷贝计数并补齐缺失状态；存储返回的未知枚举值保留在
// map 中，但文本出口只按固定状态列表输出，标签基数仍然有界。
func fillStatusCounts[K comparable](src map[K]int64, statuses []K) map[K]int64 {
	out := make(map[K]int64, len(src)+len(statuses))
	for status, count := range src {
		out[status] = count
	}
	for _, status := range statuses {
		if _, ok := out[status]; !ok {
			out[status] = 0
		}
	}
	return out
}
