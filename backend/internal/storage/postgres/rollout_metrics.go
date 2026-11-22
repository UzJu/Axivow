package postgres

import (
	"context"
	"fmt"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
)

// RolloutMetrics 返回部署级升级计划聚合。查询直接统计当前表状态，不依赖
// 进程内计数器；指标不带组织标签（单组织部署），标签值只有枚举状态和
// pause_reason，基数有界。调用方（rollout.Service）负责补齐缺失状态。
func (s *Store) RolloutMetrics(ctx context.Context) (rollout.MetricsSnapshot, error) {
	snap := rollout.MetricsSnapshot{
		Rollouts: map[inventory.RolloutStatus]int64{},
		Targets:  map[inventory.RolloutTargetStatus]int64{},
		Waves:    map[inventory.WaveStatus]int64{},
		Pauses:   map[string]int64{},
	}

	rolloutCounts, err := s.rolloutGroupedCounts(ctx,
		`SELECT status, count(*) FROM agent_rollouts GROUP BY status`)
	if err != nil {
		return rollout.MetricsSnapshot{}, fmt.Errorf("查询 rollout 状态计数: %w", err)
	}
	for status, count := range rolloutCounts {
		snap.Rollouts[inventory.RolloutStatus(status)] = count
	}

	targetCounts, err := s.rolloutGroupedCounts(ctx,
		`SELECT status, count(*) FROM agent_rollout_targets GROUP BY status`)
	if err != nil {
		return rollout.MetricsSnapshot{}, fmt.Errorf("查询 rollout target 状态计数: %w", err)
	}
	for status, count := range targetCounts {
		snap.Targets[inventory.RolloutTargetStatus(status)] = count
	}

	waveCounts, err := s.rolloutGroupedCounts(ctx,
		`SELECT status, count(*) FROM agent_rollout_waves GROUP BY status`)
	if err != nil {
		return rollout.MetricsSnapshot{}, fmt.Errorf("查询 rollout wave 状态计数: %w", err)
	}
	for status, count := range waveCounts {
		snap.Waves[inventory.WaveStatus(status)] = count
	}

	pauseCounts, err := s.rolloutGroupedCounts(ctx,
		`SELECT pause_reason, count(*) FROM agent_rollouts
		 WHERE status = 'paused' AND pause_reason <> '' GROUP BY pause_reason`)
	if err != nil {
		return rollout.MetricsSnapshot{}, fmt.Errorf("查询 rollout 暂停原因计数: %w", err)
	}
	snap.Pauses = pauseCounts

	upgrade, err := s.rolloutUpgradeDuration(ctx)
	if err != nil {
		return rollout.MetricsSnapshot{}, fmt.Errorf("查询 rollout 升级耗时: %w", err)
	}
	snap.Upgrade = upgrade
	return snap, nil
}

// rolloutGroupedCounts 执行 “分组键, count(*)” 查询。SQL 是包内常量，不接受
// 调用方拼接的表名/列名。
func (s *Store) rolloutGroupedCounts(ctx context.Context, query string) (map[string]int64, error) {
	rows, err := s.pool.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var key string
		var count int64
		if err := rows.Scan(&key, &count); err != nil {
			return nil, err
		}
		out[key] = count
	}
	return out, rows.Err()
}

// rolloutUpgradeDuration 只统计同时有 offered_at 与 verified_at 的 verified
// target；分位数由 PostgreSQL percentile_cont 计算，结果为空时 coalesce 归零。
func (s *Store) rolloutUpgradeDuration(ctx context.Context) (rollout.UpgradeDuration, error) {
	var (
		count int64
		p50   float64
		p95   float64
		max   float64
	)
	err := s.pool.QueryRow(ctx, `
SELECT count(*),
       coalesce(percentile_cont(0.5) WITHIN GROUP (
           ORDER BY EXTRACT(EPOCH FROM (verified_at - offered_at))), 0),
       coalesce(percentile_cont(0.95) WITHIN GROUP (
           ORDER BY EXTRACT(EPOCH FROM (verified_at - offered_at))), 0),
       coalesce(max(EXTRACT(EPOCH FROM (verified_at - offered_at))), 0)
FROM agent_rollout_targets
WHERE status = 'verified' AND offered_at IS NOT NULL AND verified_at IS NOT NULL`).
		Scan(&count, &p50, &p95, &max)
	if err != nil {
		return rollout.UpgradeDuration{}, err
	}
	return rollout.UpgradeDuration{Count: count, P50Seconds: p50, P95Seconds: p95, MaxSeconds: max}, nil
}
