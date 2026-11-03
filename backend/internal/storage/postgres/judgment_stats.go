package postgres

import (
	"context"

	"github.com/UzJu/Axivow/backend/internal/dlp"
)

// JudgmentStatsByRule 按规则聚合本组织已落库的研判结果。只查询显式给出的
// ruleID；ruleIDs 为空时直接返回空结果，避免全表扫描。预算跳过单独计数，
// 不混入失败：total = succeeded + failed + undetermined + skipped。
func (s *Store) JudgmentStatsByRule(ctx context.Context, orgID string, ruleIDs []string) (map[string]dlp.RuleJudgmentStats, error) {
	out := make(map[string]dlp.RuleJudgmentStats, len(ruleIDs))
	if len(ruleIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
SELECT rule_id,
       COUNT(*),
       COUNT(*) FILTER (WHERE status = 'succeeded'),
       COUNT(*) FILTER (WHERE status = 'failed'),
       COUNT(*) FILTER (WHERE status = 'undetermined'),
       COUNT(*) FILTER (WHERE status = 'skipped_budget'),
       MAX(created_at)
FROM runtime_judgments
WHERE organization_id = $1 AND rule_id = ANY($2)
GROUP BY rule_id`, orgID, ruleIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ruleID string
		var stats dlp.RuleJudgmentStats
		if err := rows.Scan(&ruleID, &stats.Total, &stats.Succeeded, &stats.Failed, &stats.Undetermined, &stats.Skipped, &stats.LastJudgedAt); err != nil {
			return nil, err
		}
		out[ruleID] = stats
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
