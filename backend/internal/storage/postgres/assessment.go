package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

// defaultAssessmentLease 是未显式配置时快速阶段 run 的领取窗口。Worker 的
// 单次执行超时可能更长（大 Skill 的多块 AI 调用），装配层必须用
// ConfigureAssessmentLease 把该窗口设为不小于任务超时。
const defaultAssessmentLease = 15 * time.Minute

// ConfigureAssessmentLease 设置快速阶段 run 的领取租约。窗口小于 Worker 的
// 单次执行超时时，长任务会被重复领取并以 attempts_exhausted 失败；调用方应
// 传任务超时加安全余量。必须在 Worker 启动前调用。
func (s *Store) ConfigureAssessmentLease(lease time.Duration) {
	if lease > 0 {
		s.assessmentLease = lease
	}
}

func (s *Store) CreateRun(ctx context.Context, orgID, assetVersionID, requestHash string, detectors []string, snapshot ...assessment.RequestConfig) (assessment.Run, error) {
	var requestConfig assessment.RequestConfig
	if len(snapshot) > 0 {
		requestConfig = snapshot[0]
	}
	return s.CreateRunWithMeta(ctx, orgID, assetVersionID, requestHash, "", detectors, requestConfig)
}

// CreateRunWithMeta 创建人工提交的 run，并绑定快速阶段策略修订版本与请求
// 配置。policyRevision 为空时保持旧行为，仅由人工提交路径写入非空值。
func (s *Store) CreateRunWithMeta(ctx context.Context, orgID, assetVersionID, requestHash, policyRevision string, detectors []string, requestConfig assessment.RequestConfig) (assessment.Run, error) {
	detJSON, err := json.Marshal(detectors)
	if err != nil {
		return assessment.Run{}, err
	}
	configJSON, err := json.Marshal(requestConfig)
	if err != nil {
		return assessment.Run{}, err
	}
	var id string
	err = s.pool.QueryRow(ctx, `
INSERT INTO assessment_runs (organization_id, asset_version_id, request_hash, detectors, request_config, origin, policy_revision)
SELECT $1, v.id, $3, $4, $5, 'manual', $6 FROM asset_versions v
JOIN assets a ON a.id = v.asset_id AND a.organization_id = v.organization_id
WHERE v.id = $2 AND v.organization_id = $1 AND a.asset_type = 'skill'
ON CONFLICT (asset_version_id, request_hash) DO UPDATE SET request_hash = EXCLUDED.request_hash
RETURNING id`,
		orgID, assetVersionID, requestHash, detJSON, configJSON, policyRevision).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return assessment.Run{}, assessment.ErrNotFound
	}
	if err != nil {
		return assessment.Run{}, err
	}
	return s.GetRun(ctx, orgID, id)
}

func scanRun(row rowScanner) (assessment.Run, error) {
	var r assessment.Run
	var detectors, details, requestConfig []byte
	err := row.Scan(&r.ID, &r.OrganizationID, &r.AssetVersionID, &r.RequestHash, &r.State, &detectors, &r.Provider, &r.Model, &r.CreatedAt, &r.CompletedAt, &r.Attempt, &details, &requestConfig, &r.Origin, &r.PolicyRevision)
	if err != nil {
		return r, err
	}
	if len(detectors) > 0 {
		_ = json.Unmarshal(detectors, &r.Detectors)
	}
	_ = json.Unmarshal(requestConfig, &r.RequestConfig)
	if len(details) > 0 {
		_ = json.Unmarshal(details, &r.ExecutionDetails)
	}
	return r, nil
}

func (s *Store) GetRun(ctx context.Context, orgID, runID string) (assessment.Run, error) {
	r, err := scanRun(s.pool.QueryRow(ctx, `
SELECT id, organization_id, asset_version_id, request_hash, state, detectors, provider, model, created_at, completed_at, attempt, execution_details,request_config,origin,policy_revision
FROM assessment_runs WHERE organization_id = $1 AND id = $2`, orgID, runID))
	if errors.Is(err, pgx.ErrNoRows) {
		return assessment.Run{}, assessment.ErrNotFound
	}
	return r, err
}

func scanFinding(row rowScanner) (assessment.Finding, error) {
	var f assessment.Finding
	err := row.Scan(&f.ID, &f.OrganizationID, &f.AssessmentRunID, &f.AssetID, &f.AssetVersionID, &f.ContentHash,
		&f.Category, &f.Severity, &f.Confidence, &f.Detector, &f.DetectorVersion, &f.File, &f.Line,
		&f.RuleID, &f.Quote, &f.ColumnStart, &f.ColumnEnd, &f.Context, &f.EvidenceRedacted, &f.EvidenceHash,
		&f.Trigger, &f.Impact, &f.Recommendation, &f.State, &f.AssigneeID, &f.Comment, &f.DueDate, &f.CreatedAt, &f.UpdatedAt)
	return f, err
}

const findingSelect = `
SELECT id, organization_id, assessment_run_id, asset_id, asset_version_id, content_hash,
       category, severity, confidence, detector, detector_version, file, line,
       rule_id, quote, column_start, column_end, context, evidence_redacted, evidence_hash,
       trigger, impact, recommendation, state, assignee_id, comment, due_date, created_at, updated_at
FROM findings`

func (s *Store) ListFindings(ctx context.Context, orgID, cursor string, limit int, filter assessment.FindingFilter) ([]assessment.Finding, string, error) {
	if limit <= 0 {
		limit = 50
	}
	q := findingSelect + ` WHERE organization_id = $1`
	args := []any{orgID}
	if filter.AssessmentRunID != "" {
		args = append(args, filter.AssessmentRunID)
		q += fmt.Sprintf(` AND assessment_run_id = $%d`, len(args))
	}
	if filter.AssetID != "" {
		args = append(args, filter.AssetID)
		q += fmt.Sprintf(` AND asset_id = $%d`, len(args))
	}
	if filter.EndpointID != "" {
		args = append(args, filter.EndpointID)
		// Findings belong to the asset (and its assessed content version), while
		// endpoint presence is an observation. Joining through the observation
		// keeps that distinction instead of inventing a finding.endpoint_id.
		q += fmt.Sprintf(` AND EXISTS (
  SELECT 1 FROM endpoint_asset_observations o
  WHERE o.organization_id = findings.organization_id
    AND o.asset_id = findings.asset_id
    AND o.endpoint_id = $%d)`, len(args))
	}
	if filter.Severity != "" {
		args = append(args, string(filter.Severity))
		q += fmt.Sprintf(` AND severity = $%d`, len(args))
	}
	if filter.State != "" {
		args = append(args, string(filter.State))
		q += fmt.Sprintf(` AND state = $%d`, len(args))
	}
	if cursor != "" {
		args = append(args, cursor)
		q += fmt.Sprintf(` AND id > $%d`, len(args))
	}
	args = append(args, limit+1)
	q += fmt.Sprintf(` ORDER BY id ASC LIMIT $%d`, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []assessment.Finding
	for rows.Next() {
		f, err := scanFinding(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = out[limit-1].ID
	}
	return out, next, nil
}

func (s *Store) GetFinding(ctx context.Context, orgID, findingID string) (assessment.Finding, error) {
	f, err := scanFinding(s.pool.QueryRow(ctx, findingSelect+` WHERE organization_id = $1 AND id = $2`, orgID, findingID))
	if errors.Is(err, pgx.ErrNoRows) {
		return assessment.Finding{}, assessment.ErrNotFound
	}
	return f, err
}

func (s *Store) UpdateFinding(ctx context.Context, orgID, findingID string, patch assessment.FindingPatch) (assessment.Finding, error) {
	if _, err := s.GetFinding(ctx, orgID, findingID); err != nil {
		return assessment.Finding{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return assessment.Finding{}, err
	}
	defer tx.Rollback(ctx)
	var previous, runID string
	if err := tx.QueryRow(ctx, `SELECT state,assessment_run_id FROM findings WHERE id=$1 AND organization_id=$2 FOR UPDATE`, findingID, orgID).Scan(&previous, &runID); err != nil {
		return assessment.Finding{}, err
	}
	if patch.AssigneeID != nil && *patch.AssigneeID != "" {
		var authorized bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=$1 AND organization_id=$2 AND disabled_at IS NULL)`, *patch.AssigneeID, orgID).Scan(&authorized); err != nil || !authorized {
			return assessment.Finding{}, assessment.ErrInvalidPatch
		}
	}

	if patch.State != nil {
		if _, err := tx.Exec(ctx, `UPDATE findings SET state = $1, updated_at = now() WHERE id = $2 AND organization_id = $3`, string(*patch.State), findingID, orgID); err != nil {
			return assessment.Finding{}, err
		}
	}
	if patch.AssigneeID != nil {
		if _, err := tx.Exec(ctx, `UPDATE findings SET assignee_id = $1, updated_at = now() WHERE id = $2 AND organization_id = $3`, *patch.AssigneeID, findingID, orgID); err != nil {
			return assessment.Finding{}, err
		}
	}
	if patch.Comment != nil {
		if _, err := tx.Exec(ctx, `UPDATE findings SET comment = $1, updated_at = now() WHERE id = $2 AND organization_id = $3`, *patch.Comment, findingID, orgID); err != nil {
			return assessment.Finding{}, err
		}
	}
	if patch.DueDate != nil {
		if _, err := tx.Exec(ctx, `UPDATE findings SET due_date = $1, updated_at = now() WHERE id = $2 AND organization_id = $3`, *patch.DueDate, findingID, orgID); err != nil {
			return assessment.Finding{}, err
		}
	}
	next := previous
	if patch.State != nil {
		next = string(*patch.State)
	}
	comment := ""
	if patch.Comment != nil {
		comment = *patch.Comment
	}
	var assignee any
	if patch.AssigneeID != nil && *patch.AssigneeID != "" {
		assignee = *patch.AssigneeID
	}
	if _, err := tx.Exec(ctx, `INSERT INTO finding_dispositions(organization_id,assessment_run_id,finding_id,previous_state,state,actor_id,actor_name,assignee_id,comment) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, orgID, runID, findingID, previous, next, patch.ActorID, patch.ActorName, assignee, comment); err != nil {
		return assessment.Finding{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return assessment.Finding{}, err
	}
	return s.GetFinding(ctx, orgID, findingID)
}

func (s *Store) ClaimNextRun(ctx context.Context) (assessment.Run, error) {
	lease := s.assessmentLease
	if lease <= 0 {
		lease = defaultAssessmentLease
	}
	// 用数据库时间计算窗口，避免应用与数据库时钟偏差导致误判。
	leaseInterval := fmt.Sprintf("%d seconds", int64(lease/time.Second))
	// 仅 static_running / ai_running 参与快速阶段恢复；sandbox_running 的租约由
	// sandbox_tasks 自己管理，避免快速 Worker 重复领取沙箱执行中的 run。
	if _, err := s.pool.Exec(ctx, `UPDATE assessment_runs SET state='failed',completed_at=now(),execution_details='{"error":"attempts_exhausted"}'::jsonb WHERE state IN ('static_running','ai_running') AND claimed_at < now()-$1::interval AND attempt>=3`, leaseInterval); err != nil {
		return assessment.Run{}, err
	}

	r, err := scanRun(s.pool.QueryRow(ctx, `
UPDATE assessment_runs SET state = 'static_running', claimed_at=now(), attempt=attempt+1
WHERE id = (
  SELECT id FROM assessment_runs
  WHERE (state = 'queued' OR (state IN ('static_running','ai_running') AND claimed_at < now()-$1::interval)) AND attempt < 3
  ORDER BY created_at ASC
  LIMIT 1
  FOR UPDATE SKIP LOCKED
)
RETURNING id, organization_id, asset_version_id, request_hash, state, detectors, provider, model, created_at, completed_at, attempt, execution_details,request_config,origin,policy_revision`, leaseInterval))
	if errors.Is(err, pgx.ErrNoRows) {
		return assessment.Run{}, assessment.ErrNotFound
	}
	return r, err
}

func (s *Store) AssetVersionRef(ctx context.Context, orgID, assetVersionID string) (string, string, int64, error) {
	var assetID, contentHash string
	var byteSize int64
	err := s.pool.QueryRow(ctx, `
SELECT asset_id, content_hash, byte_size FROM asset_versions
WHERE organization_id = $1 AND id = $2`, orgID, assetVersionID).Scan(&assetID, &contentHash, &byteSize)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", 0, assessment.ErrNotFound
	}
	return assetID, contentHash, byteSize, err
}

func (s *Store) SkillArchiveByHash(ctx context.Context, orgID, contentHash string) ([]byte, error) {
	var archive []byte
	err := s.pool.QueryRow(ctx, `
SELECT archive FROM skill_contents WHERE organization_id = $1 AND sha256 = $2`, orgID, contentHash).Scan(&archive)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, assessment.ErrNotFound
	}
	return archive, err
}

func (s *Store) InsertFindings(ctx context.Context, runID string, findings []assessment.Finding) error {
	if len(findings) == 0 {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, f := range findings {
		trace, err := findingTraceJSON(f.Trace)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
INSERT INTO findings
  (organization_id, assessment_run_id, asset_id, asset_version_id, content_hash, category, severity, confidence,
   detector, detector_version, file, line, rule_id, quote, column_start, column_end, context, evidence_redacted,
   evidence_hash, trigger, impact, recommendation, state, trace)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24)`,
			f.OrganizationID, runID, f.AssetID, f.AssetVersionID, f.ContentHash, f.Category, string(f.Severity), f.Confidence,
			f.Detector, f.DetectorVersion, f.File, f.Line, f.RuleID, f.Quote, f.ColumnStart, f.ColumnEnd, f.Context, f.EvidenceRedacted,
			f.EvidenceHash, f.Trigger, f.Impact, f.Recommendation, string(f.State), trace)
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// findingTraceJSON 序列化 trace；无 trace 的 finding 存空对象，避免写入 null。
func findingTraceJSON(trace assessment.FindingTrace) ([]byte, error) {
	if trace.ContentHash == "" && len(trace.Nodes) == 0 && len(trace.Edges) == 0 {
		return []byte("{}"), nil
	}
	return json.Marshal(trace)
}

// GetFindingTrace 在组织范围内读取 finding 的图数据。AST 数据流优先；没有
// AST 数据流或存储的 trace 已过期时，用 finding 的证据字段合成判定链路。
// 两种情况都绑定 finding 的内容哈希，不返回旧版本或跨组织的图。
func (s *Store) GetFindingTrace(ctx context.Context, orgID, findingID string) (assessment.FindingTrace, error) {
	var f assessment.Finding
	var contentHash string
	var raw []byte
	err := s.pool.QueryRow(ctx, `
SELECT content_hash, trace, category, severity, detector, file, line, column_start,
       quote, rule_id, trigger, context
FROM findings WHERE organization_id = $1 AND id = $2`, orgID, findingID).Scan(
		&contentHash, &raw, &f.Category, &f.Severity, &f.Detector, &f.File, &f.Line,
		&f.ColumnStart, &f.Quote, &f.RuleID, &f.Trigger, &f.Context)
	if errors.Is(err, pgx.ErrNoRows) {
		return assessment.FindingTrace{}, assessment.ErrNotFound
	}
	if err != nil {
		return assessment.FindingTrace{}, err
	}
	var trace assessment.FindingTrace
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &trace)
	}
	if trace.ContentHash != "" && trace.ContentHash != contentHash {
		// trace 必须绑定 finding 的精确内容版本；不匹配时丢弃旧图再按证据重建。
		trace = assessment.FindingTrace{}
	}
	if trace.Origin == "" && len(trace.Nodes) > 0 {
		// 旧数据没有 origin 字段，其非空图只能来自 AST 分析。
		trace.Origin = assessment.TraceOriginAST
	}
	if len(trace.Nodes) == 0 {
		f.ContentHash = contentHash
		trace = assessment.SynthesizeEvidenceTrace(f, contentHash)
	}
	trace.ContentHash = contentHash
	if trace.Nodes == nil {
		trace.Nodes = []assessment.TraceNode{}
	}
	if trace.Edges == nil {
		trace.Edges = []assessment.TraceEdge{}
	}
	return trace, nil
}

func (s *Store) UpdateRunState(ctx context.Context, runID string, state assessment.RunState) error {
	_, err := s.pool.Exec(ctx, `
UPDATE assessment_runs
SET state = $1,
    completed_at = CASE WHEN $1 IN ('completed','partial','inconclusive','failed','cancelled') THEN now() ELSE completed_at END
WHERE id = $2`, string(state), runID)
	return err
}

// ListRuns returns assessment runs newest-first with cursor pagination.
func (s *Store) ListRuns(ctx context.Context, orgID, cursor string, limit int) ([]assessment.Run, string, error) {
	if limit <= 0 {
		limit = 50
	}
	args := []any{orgID}
	q := `SELECT id, organization_id, asset_version_id, request_hash, state, detectors, provider, model, created_at, completed_at, attempt, execution_details,request_config,origin,policy_revision
FROM assessment_runs WHERE organization_id = $1`
	if cursor != "" {
		args = append(args, cursor)
		q += fmt.Sprintf(` AND id < $%d`, len(args))
	}
	args = append(args, limit+1)
	q += fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT $%d`, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []assessment.Run
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, run)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = out[limit-1].ID
	}
	return out, next, nil
}
