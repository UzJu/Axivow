package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/jackc/pgx/v5"
)

const taskJoin = ` FROM assessment_runs r JOIN asset_versions v ON v.id=r.asset_version_id AND v.organization_id=r.organization_id JOIN assets a ON a.id=v.asset_id AND a.organization_id=r.organization_id `

// taskSelect 每个 run 只做一次观测聚合和一次 findings 聚合：观测 lateral 同时
// 给出最近一次观测与不同端点数（替代原先的 LATERAL + 相关 COUNT 子查询），
// findings lateral 在一次扫描里同时构建分类 top-3 与严重度计数（替代原先两个
// 独立聚合）。列顺序必须与 scanTask 保持一致。
const taskSelect = `SELECT r.id,r.organization_id,r.asset_version_id,r.request_hash,r.state,r.detectors,r.provider,r.model,r.created_at,r.completed_at,r.attempt,r.execution_details,r.request_config,r.origin,r.policy_revision,a.id,a.name,v.version,v.content_hash,COALESCE(risks.counts,'{}'),COALESCE(obs.endpoint_id::text,''),COALESCE(e.hostname,''),COALESCE(e.os,''),COALESCE(e.status,''),e.last_seen_at,COALESCE(obs.agent_product,''),COALESCE(obs.source_path,''),COALESCE(obs.observation_count,0),COALESCE(risks.items,'[]'),COALESCE(disp.id::text,''),COALESCE(disp.type,''),COALESCE(disp.status,''),disp.created_at ` + taskJoin + `
LEFT JOIN LATERAL (
  SELECT COUNT(DISTINCT o.endpoint_id) AS observation_count,
         (array_agg(o.endpoint_id ORDER BY o.last_seen_at DESC,o.endpoint_id))[1] AS endpoint_id,
         (array_agg(o.agent_product ORDER BY o.last_seen_at DESC,o.endpoint_id))[1] AS agent_product,
         (array_agg(o.source_path ORDER BY o.last_seen_at DESC,o.endpoint_id))[1] AS source_path
  FROM endpoint_asset_observations o
  WHERE o.organization_id=r.organization_id AND o.asset_version_id=r.asset_version_id
) obs ON true
LEFT JOIN endpoints e ON e.id=obs.endpoint_id AND e.organization_id=r.organization_id
LEFT JOIN LATERAL (
  SELECT ca.id, ca.type, ca.status, ca.created_at
  FROM control_actions ca
  WHERE ca.organization_id=r.organization_id AND ca.target_type='endpoint'
    AND ca.target_id=obs.endpoint_id::text
    AND ca.parameters->>'asset_id'=a.id::text
    AND ca.type IN ('skill_quarantine','skill_delete','skill_restore')
  ORDER BY ca.created_at DESC
  LIMIT 1
) disp ON true
LEFT JOIN LATERAL (
  WITH per_category AS (
    SELECT category, severity, COUNT(*)::int AS n
    FROM findings f
    WHERE f.assessment_run_id=r.id AND f.organization_id=r.organization_id
    GROUP BY category, severity
  ), top AS (
    SELECT category,
           sum(n)::int AS cnt,
           MIN(CASE severity WHEN 'critical' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2 WHEN 'low' THEN 3 ELSE 4 END) AS rank,
           (ARRAY['critical','high','medium','low','info'])[MIN(CASE severity WHEN 'critical' THEN 1 WHEN 'high' THEN 2 WHEN 'medium' THEN 3 WHEN 'low' THEN 4 ELSE 5 END)] AS severity
    FROM per_category
    GROUP BY category
    ORDER BY rank, cnt DESC
    LIMIT 3
  )
  SELECT
    COALESCE((SELECT jsonb_agg(jsonb_build_object('category', category, 'severity', severity, 'count', cnt) ORDER BY rank, cnt DESC) FROM top), '[]'::jsonb) AS items,
    jsonb_build_object(
      'critical', COALESCE(sum(n) FILTER (WHERE severity='critical'), 0),
      'high', COALESCE(sum(n) FILTER (WHERE severity='high'), 0),
      'medium', COALESCE(sum(n) FILTER (WHERE severity='medium'), 0),
      'low', COALESCE(sum(n) FILTER (WHERE severity='low'), 0),
      'info', COALESCE(sum(n) FILTER (WHERE severity='info'), 0)
    ) AS counts
  FROM per_category
) risks ON true `

func scanTask(row rowScanner) (assessment.Task, error) {
	var task assessment.Task
	var detectors, details, config, risks, topRisks []byte
	var lastSeen, dispositionAt *time.Time
	var dispositionID, dispositionType, dispositionStatus string
	err := row.Scan(&task.ID, &task.OrganizationID, &task.AssetVersionID, &task.RequestHash, &task.State, &detectors, &task.Provider, &task.Model, &task.CreatedAt, &task.CompletedAt, &task.Attempt, &details, &config, &task.Origin, &task.PolicyRevision, &task.AssetID, &task.AssetName, &task.Version, &task.ContentHash, &risks, &task.EndpointID, &task.EndpointHostname, &task.EndpointOS, &task.EndpointStatus, &lastSeen, &task.AgentProduct, &task.SourcePath, &task.ObservationCount, &topRisks, &dispositionID, &dispositionType, &dispositionStatus, &dispositionAt)
	if err != nil {
		return task, err
	}
	task.EndpointLastSeenAt = lastSeen
	if dispositionID != "" {
		task.Disposition = &assessment.TaskDisposition{ActionID: dispositionID, Type: dispositionType, Status: dispositionStatus, CreatedAt: dispositionAt}
	}
	for _, entry := range []struct {
		data   []byte
		target any
	}{{detectors, &task.Detectors}, {details, &task.ExecutionDetails}, {config, &task.RequestConfig}, {risks, &task.Risks}, {topRisks, &task.TopRisks}} {
		if err := json.Unmarshal(entry.data, entry.target); err != nil {
			return task, err
		}
	}
	return task, nil
}

// riskFilterLevels 把风险筛选值展开为命中的严重度集合；空值或未知值表示
// 不筛选。critical..low 表示“该等级及以上”。
func riskFilterLevels(risk string) []string {
	switch risk {
	case "has_risk":
		return []string{"critical", "high", "medium", "low", "info"}
	case "critical":
		return []string{"critical"}
	case "high":
		return []string{"critical", "high"}
	case "medium":
		return []string{"critical", "high", "medium"}
	case "low":
		return []string{"critical", "high", "medium", "low"}
	}
	return nil
}

func (s *Store) ListSkillTasks(ctx context.Context, org string, filter assessment.TaskFilter) (assessment.TaskPage, error) {
	page := assessment.TaskPage{Items: []assessment.Task{}}
	args := []any{org}
	where := ` WHERE r.organization_id=$1 AND a.asset_type='skill'`
	if filter.Query != "" {
		args = append(args, "%"+filter.Query+"%")
		where += fmt.Sprintf(` AND a.name ILIKE $%d`, len(args))
	}
	if filter.State == "running" {
		where += ` AND r.state IN ('static_running','ai_running','sandbox_pending','sandbox_running')`
	} else if filter.State == "incomplete" {
		where += ` AND r.state IN ('partial','inconclusive')`
	} else if filter.State != "" {
		args = append(args, filter.State)
		where += fmt.Sprintf(` AND r.state=$%d`, len(args))
	}
	if filter.Mode == "ai" {
		where += ` AND r.detectors ? 'ai'`
	} else if filter.Mode == "static" {
		where += ` AND NOT (r.detectors ? 'ai')`
	}
	if filter.Days > 0 {
		args = append(args, filter.Days)
		where += fmt.Sprintf(` AND r.created_at>=now()-($%d::integer * interval '1 day')`, len(args))
	}
	// 风险筛选与 taskSelect 的 risks 聚合同口径：按该 run 的 findings 严重度
	// 判断最高等级，包含 info 与 coverage.* 覆盖缺口条目，保证筛选结果与
	// 列表展示的风险分布一致。
	if levels := riskFilterLevels(filter.Risk); len(levels) > 0 {
		args = append(args, levels)
		where += fmt.Sprintf(` AND EXISTS (SELECT 1 FROM findings f WHERE f.assessment_run_id=r.id AND f.organization_id=r.organization_id AND f.severity=ANY($%d))`, len(args))
	}
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*)`+taskJoin+where, args...).Scan(&page.Total); err != nil {
		return page, err
	}
	limit := filter.Limit
	if limit < 1 || limit > 100 {
		limit = 20
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	args = append(args, limit, offset)
	rows, err := s.pool.Query(ctx, taskSelect+where+fmt.Sprintf(` ORDER BY r.created_at DESC,r.id DESC LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return page, err
		}
		page.Items = append(page.Items, task)
	}
	return page, rows.Err()
}
func (s *Store) GetSkillTask(ctx context.Context, org, id string) (assessment.Task, error) {
	task, err := scanTask(s.pool.QueryRow(ctx, taskSelect+` WHERE r.organization_id=$1 AND r.id=$2 AND a.asset_type='skill'`, org, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return task, assessment.ErrNotFound
	}
	return task, err
}
func (s *Store) ListTaskDispositions(ctx context.Context, org, id string, limit, offset int) (assessment.DispositionPage, error) {
	if _, err := s.GetSkillTask(ctx, org, id); err != nil {
		return assessment.DispositionPage{}, err
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 200 {
		limit = 200
	}
	if offset < 0 {
		offset = 0
	}
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM finding_dispositions WHERE organization_id=$1 AND assessment_run_id=$2`, org, id).Scan(&total); err != nil {
		return assessment.DispositionPage{}, err
	}
	rows, err := s.pool.Query(ctx, `SELECT h.id,h.finding_id,f.category,h.previous_state,h.state,h.actor_name,COALESCE(NULLIF(u.display_name,''),u.username,''),h.comment,h.created_at FROM finding_dispositions h JOIN findings f ON f.id=h.finding_id AND f.organization_id=h.organization_id LEFT JOIN users u ON u.id=h.assignee_id AND u.organization_id=h.organization_id WHERE h.organization_id=$1 AND h.assessment_run_id=$2 ORDER BY h.created_at DESC,h.id DESC LIMIT $3 OFFSET $4`, org, id, limit, offset)
	if err != nil {
		return assessment.DispositionPage{}, err
	}
	defer rows.Close()
	items := []assessment.Disposition{}
	for rows.Next() {
		var d assessment.Disposition
		if err := rows.Scan(&d.ID, &d.FindingID, &d.Category, &d.PreviousState, &d.State, &d.ActorName, &d.AssigneeName, &d.Comment, &d.CreatedAt); err != nil {
			return assessment.DispositionPage{}, err
		}
		items = append(items, d)
	}
	if err := rows.Err(); err != nil {
		return assessment.DispositionPage{}, err
	}
	return assessment.DispositionPage{Items: items, Total: total}, nil
}

func (s *Store) AssessmentContentAvailable(ctx context.Context, org, version string) (bool, error) {
	var available bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM asset_versions v JOIN assets a ON a.id=v.asset_id AND a.organization_id=v.organization_id JOIN skill_contents c ON c.sha256=v.content_hash AND c.organization_id=v.organization_id WHERE v.organization_id=$1 AND v.id=$2 AND a.asset_type='skill' AND (v.retention_until IS NULL OR v.retention_until>now()) AND (c.retention_until IS NULL OR c.retention_until>now()))`, org, version).Scan(&available)
	return available, err
}
