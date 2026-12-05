package postgres

import (
	"context"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

// SandboxQueueStats 返回部署级沙箱队列快照：任务状态计数、deferred run 数
// 与最老 queued 任务的等待秒数。Worker 全局领取任务，因此这里不做组织过滤；
// 控制台仅在单组织视图展示该运维指标。
//
// Failed 统计全部处于 failed 的任务（不按时间窗裁剪），调用方应把它理解为
// 需要人工排查的累计积压，而不是当前一次检测的结果。
func (s *Store) SandboxQueueStats(ctx context.Context) (assessment.SandboxQueueStats, error) {
	var stats assessment.SandboxQueueStats
	// 只扫描需要计数的四种状态：完成的终态行不参与统计，旧实现全表扫描。
	if err := s.pool.QueryRow(ctx, `
SELECT
  COUNT(*) FILTER (WHERE state='queued'),
  COUNT(*) FILTER (WHERE state='running'),
  COUNT(*) FILTER (WHERE state='retry_wait'),
  COUNT(*) FILTER (WHERE state='failed'),
  COALESCE(EXTRACT(EPOCH FROM now() - MIN(created_at) FILTER (WHERE state='queued')), 0)::bigint
FROM sandbox_tasks
WHERE state IN ('queued','running','retry_wait','failed')`).Scan(
		&stats.Queued, &stats.Running, &stats.RetryWait, &stats.Failed, &stats.OldestQueuedSeconds,
	); err != nil {
		return assessment.SandboxQueueStats{}, err
	}
	if err := s.pool.QueryRow(ctx, `
SELECT COUNT(*) FROM assessment_runs
WHERE execution_details->'stage_states'->>'sandbox'='deferred'`).Scan(&stats.Deferred); err != nil {
		return assessment.SandboxQueueStats{}, err
	}
	return stats, nil
}
