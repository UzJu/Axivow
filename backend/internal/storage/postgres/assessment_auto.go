package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

// ListAssetVersionIDsByHash 返回组织中内容哈希匹配的 skill 版本，最新优先。
// 一个哈希可能对应多个版本（同一内容被不同 skill 复用）；非 skill 版本不参与
// 自动评估。
func (s *Store) ListAssetVersionIDsByHash(ctx context.Context, orgID, contentHash string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
SELECT v.id FROM asset_versions v
JOIN assets a ON a.id=v.asset_id AND a.organization_id=v.organization_id
WHERE v.organization_id=$1 AND v.content_hash=$2 AND a.asset_type='skill'
ORDER BY v.created_at DESC`, orgID, contentHash)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// CreateAutoRun 为自动评估创建 run；同一版本与请求哈希幂等复用已有 run。
// 只允许组织内 skill 资产版本入队。
func (s *Store) CreateAutoRun(ctx context.Context, orgID, versionID, requestHash, policyRevision, origin string, detectors []string, cfg assessment.RequestConfig) (assessment.Run, error) {
	detJSON, err := json.Marshal(detectors)
	if err != nil {
		return assessment.Run{}, err
	}
	cfgJSON, err := json.Marshal(cfg)
	if err != nil {
		return assessment.Run{}, err
	}
	var id string
	err = s.pool.QueryRow(ctx, `
INSERT INTO assessment_runs
  (organization_id, asset_version_id, request_hash, detectors, request_config, origin, policy_revision)
SELECT $1, v.id, $3, $4, $5, $6, $7
FROM asset_versions v
JOIN assets a ON a.id=v.asset_id AND a.organization_id=v.organization_id
WHERE v.id=$2 AND v.organization_id=$1 AND a.asset_type='skill'
ON CONFLICT (asset_version_id, request_hash) DO UPDATE SET request_hash=EXCLUDED.request_hash
RETURNING id`, orgID, versionID, requestHash, detJSON, cfgJSON, origin, policyRevision).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return assessment.Run{}, assessment.ErrNotFound
	}
	if err != nil {
		return assessment.Run{}, err
	}
	return s.GetRun(ctx, orgID, id)
}

// CountAutoRunsSince 统计窗口内自动/回填创建的 run 数量，用于每小时限流。
func (s *Store) CountAutoRunsSince(ctx context.Context, orgID string, since time.Time) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `
SELECT COUNT(*) FROM assessment_runs
WHERE organization_id=$1 AND origin IN ('auto','backfill') AND created_at >= $2`, orgID, since).Scan(&n)
	return n, err
}

// ListAutoAssessmentCandidates 返回尚未在当前策略版本下评估过的 skill 版本。
// failed/cancelled 的 run 不算已评估，允许后续重试；内容缺失或已过保留期的
// 版本不进入候选。
func (s *Store) ListAutoAssessmentCandidates(ctx context.Context, orgID, policyRevision string, limit int) ([]string, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
SELECT v.id FROM asset_versions v
JOIN assets a ON a.id=v.asset_id AND a.organization_id=v.organization_id
JOIN skill_contents sc ON sc.organization_id=v.organization_id AND sc.sha256=v.content_hash
WHERE v.organization_id=$1 AND a.asset_type='skill' AND v.content_hash<>''
  AND (sc.retention_until IS NULL OR sc.retention_until>now())
  AND NOT EXISTS (
    SELECT 1 FROM assessment_runs r
    WHERE r.organization_id=v.organization_id AND r.asset_version_id=v.id
      AND r.policy_revision=$2 AND r.state NOT IN ('failed','cancelled'))
ORDER BY v.created_at ASC LIMIT $3`, orgID, policyRevision, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ListOrganizationIDs 返回全部组织，供自动评估扫描按组织遍历。
func (s *Store) ListOrganizationIDs(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM organizations ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
