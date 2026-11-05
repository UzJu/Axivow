package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/memory"
)

// summaryVersionSelect 是版本读取的共享列清单。versions 只保存成功摘要，
// 失败/预算跳过只记录在 jobs，避免部分摘要进入证据链。
const summaryVersionSelect = `
SELECT version, kind, summary, claims, coverage, from_sequence, to_sequence,
       source_hash, model_profile, model_name, prompt_version, created_at
FROM runtime_session_memory_versions
WHERE organization_id = $1 AND session_id = $2 AND status = 'succeeded'`

// summaryQuerier 同时适配 pgxpool.Pool 与 pgx.Tx。
type summaryQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// summaryVersionID 为复合主键生成稳定的对外版本标识。
func summaryVersionID(sessionID string, version int) string {
	return sessionID + "#v" + strconv.Itoa(version)
}

func scanSummaryVersion(sessionID string, row interface{ Scan(...any) error }) (memory.SummarySnapshot, bool, error) {
	var (
		version                                            int
		kind, summary                                      string
		claimsRaw, coverageRaw                             []byte
		fromSequence, toSequence                           int64
		sourceHash, modelProfile, modelName, promptVersion string
		createdAt                                          time.Time
	)
	err := row.Scan(&version, &kind, &summary, &claimsRaw, &coverageRaw,
		&fromSequence, &toSequence, &sourceHash, &modelProfile, &modelName,
		&promptVersion, &createdAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return memory.SummarySnapshot{}, false, nil
	}
	if err != nil {
		return memory.SummarySnapshot{}, false, err
	}
	claims := make([]memory.SummaryClaim, 0)
	if len(claimsRaw) > 0 {
		if err := json.Unmarshal(claimsRaw, &claims); err != nil {
			claims = make([]memory.SummaryClaim, 0)
		}
	}
	if claims == nil {
		claims = make([]memory.SummaryClaim, 0)
	}
	return memory.SummarySnapshot{
		Available:       true,
		VersionID:       summaryVersionID(sessionID, version),
		Version:         version,
		Kind:            kind,
		Summary:         summary,
		Claims:          claims,
		FromSequence:    fromSequence,
		ToSequence:      toSequence,
		SourceHash:      sourceHash,
		ModelProfile:    modelProfile,
		ModelName:       modelName,
		PromptVersion:   promptVersion,
		DegradedReasons: memory.SummaryCoverageDegradedReasons(coverageRaw),
		CreatedAt:       createdAt,
	}, true, nil
}

// SessionMemoryVersions returns successful summary versions newest first.
// beforeVersion is exclusive (0 starts at the latest); nextBefore is 0 when no
// older page exists.
func (s *Store) SessionMemoryVersions(ctx context.Context, orgID, sessionID string, limit, beforeVersion int) ([]memory.SummarySnapshot, int, error) {
	settings, err := s.GetJudgmentSettings(ctx, orgID)
	if err != nil {
		return nil, 0, err
	}
	if !settings.SessionMemory.Enabled {
		return nil, 0, memory.ErrDisabled
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	var exists int
	if err := s.pool.QueryRow(ctx, `
SELECT 1 FROM agent_sessions WHERE organization_id = $1 AND id = $2`, orgID, sessionID).Scan(&exists); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, 0, runtime.ErrNotFound
		}
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, summaryVersionSelect+`
  AND ($3 = 0 OR version < $3)
ORDER BY version DESC LIMIT $4`, orgID, sessionID, beforeVersion, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := make([]memory.SummarySnapshot, 0, limit)
	for rows.Next() {
		item, ok, err := scanSummaryVersion(sessionID, rows)
		if err != nil {
			return nil, 0, err
		}
		if ok {
			items = append(items, item)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	next := 0
	if len(items) == limit {
		next = items[len(items)-1].Version
	}
	return items, next, nil
}

// EnqueueSessionMemoryRebuild submits a manual summary target for the current
// end of the session. It returns target=0 when the session has no projected
// source events; no model call is made here.
func (s *Store) EnqueueSessionMemoryRebuild(ctx context.Context, orgID, sessionID string) (int64, error) {
	settings, err := s.GetJudgmentSettings(ctx, orgID)
	if err != nil {
		return 0, err
	}
	if !settings.SessionMemory.Enabled || !settings.SessionMemory.Summary.Enabled ||
		!strings.EqualFold(settings.DataPolicy, "redacted_excerpt") {
		return 0, memory.ErrDisabled
	}
	var target int64
	var observed *time.Time
	err = s.pool.QueryRow(ctx, `
SELECT COALESCE(MAX(sequence), 0), MAX(observed_at)
FROM runtime_events
WHERE organization_id = $1 AND session_id = $2`, orgID, sessionID).Scan(&target, &observed)
	if err != nil {
		return 0, err
	}
	if target <= 0 {
		return 0, nil
	}
	if err := s.EnqueueSummaryJob(ctx, orgID, sessionID, "manual", target, observed); err != nil {
		return 0, err
	}
	return target, nil
}

// SessionMemorySummary 返回最新的成功摘要版本。启用但尚无成功版本时返回
// Available=false，不伪造空摘要；会话不存在或跨组织时返回 runtime.ErrNotFound。
func (s *Store) SessionMemorySummary(ctx context.Context, orgID, sessionID string) (memory.SummarySnapshot, error) {
	settings, err := s.GetJudgmentSettings(ctx, orgID)
	if err != nil {
		return memory.SummarySnapshot{}, err
	}
	if !settings.SessionMemory.Enabled {
		return memory.SummarySnapshot{}, memory.ErrDisabled
	}
	var exists int
	err = s.pool.QueryRow(ctx, `
SELECT 1 FROM agent_sessions WHERE organization_id = $1 AND id = $2`, orgID, sessionID).Scan(&exists)
	if errors.Is(err, pgx.ErrNoRows) {
		return memory.SummarySnapshot{}, runtime.ErrNotFound
	}
	if err != nil {
		return memory.SummarySnapshot{}, err
	}
	snapshot, ok, err := scanSummaryVersion(sessionID, s.pool.QueryRow(ctx,
		summaryVersionSelect+` ORDER BY version DESC LIMIT 1`, orgID, sessionID))
	if err != nil {
		return memory.SummarySnapshot{}, err
	}
	if !ok {
		return memory.SummarySnapshot{Available: false}, nil
	}
	return snapshot, nil
}

// SummaryVersionBySourceHash 查询同一输入是否已有成功版本，用于避免重复调用
// 模型。查询按 org/session 作用域。
func (s *Store) SummaryVersionBySourceHash(ctx context.Context, orgID, sessionID, kind string, toSequence int64, promptVersion, sourceHash string) (memory.SummarySnapshot, bool, error) {
	return scanSummaryVersion(sessionID, s.pool.QueryRow(ctx,
		summaryVersionSelect+` AND kind = $3 AND to_sequence = $4
  AND prompt_version = $5 AND source_hash = $6
ORDER BY version DESC LIMIT 1`,
		orgID, sessionID, kind, toSequence, promptVersion, sourceHash))
}

// SaveSummaryVersion 在单个事务内追加一个成功摘要版本并推进水位。版本只追加；
// 同一 source_hash 已存在时直接返回既有版本。待保存分段未超过当前水位时返回
// memory.ErrSummaryStale，调用方不得回退或重写历史版本。
func (s *Store) SaveSummaryVersion(ctx context.Context, version memory.SummaryVersion) (memory.SummarySnapshot, error) {
	settings, err := s.GetJudgmentSettings(ctx, version.OrganizationID)
	if err != nil {
		return memory.SummarySnapshot{}, err
	}
	if !settings.SessionMemory.Enabled {
		return memory.SummarySnapshot{}, memory.ErrDisabled
	}
	if version.Kind == "" {
		version.Kind = memory.SummaryKindSegment
	}
	if version.CreatedAt.IsZero() {
		version.CreatedAt = time.Now().UTC()
	}
	claims := version.Claims
	if claims == nil {
		claims = make([]memory.SummaryClaim, 0)
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		return memory.SummarySnapshot{}, err
	}
	coverage := version.Coverage
	if len(coverage) == 0 {
		coverage = json.RawMessage(`{}`)
	}
	if !json.Valid(coverage) {
		return memory.SummarySnapshot{}, errors.New("summary coverage invalid")
	}
	var fromObservedAt, toObservedAt any
	if !version.FromObservedAt.IsZero() {
		fromObservedAt = version.FromObservedAt.UTC()
	}
	if !version.ToObservedAt.IsZero() {
		toObservedAt = version.ToObservedAt.UTC()
	}

	byHash := func(q summaryQuerier) (memory.SummarySnapshot, bool, error) {
		return scanSummaryVersion(version.SessionID, q.QueryRow(ctx,
			summaryVersionSelect+` AND kind = $3 AND to_sequence = $4
  AND prompt_version = $5 AND source_hash = $6
ORDER BY version DESC LIMIT 1`,
			version.OrganizationID, version.SessionID, version.Kind,
			version.ToSequence, version.PromptVersion, version.SourceHash))
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return memory.SummarySnapshot{}, err
	}
	defer tx.Rollback(ctx)

	var currentVersion int
	var currentThrough int64
	err = tx.QueryRow(ctx, `
SELECT summary_version, summary_through_sequence
FROM runtime_session_memory
WHERE organization_id = $1 AND session_id = $2
FOR UPDATE`, version.OrganizationID, version.SessionID).Scan(&currentVersion, &currentThrough)
	if errors.Is(err, pgx.ErrNoRows) {
		return memory.SummarySnapshot{}, memory.ErrSummaryStateMissing
	}
	if err != nil {
		return memory.SummarySnapshot{}, err
	}
	if existing, ok, err := byHash(tx); err != nil {
		return memory.SummarySnapshot{}, err
	} else if ok {
		if err := tx.Commit(ctx); err != nil {
			return memory.SummarySnapshot{}, err
		}
		return existing, nil
	}
	if version.ToSequence <= currentThrough {
		return memory.SummarySnapshot{}, memory.ErrSummaryStale
	}

	nextVersion := currentVersion + 1
	tag, err := tx.Exec(ctx, `
INSERT INTO runtime_session_memory_versions
  (organization_id, session_id, version, kind, from_sequence, to_sequence,
   from_observed_at, to_observed_at, source_hash, summary, claims, coverage,
   model_profile, model_name, prompt_version, status, input_tokens, output_tokens, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11::jsonb, $12::jsonb,
        $13, $14, $15, 'succeeded', $16, $17, $18)
ON CONFLICT DO NOTHING`,
		version.OrganizationID, version.SessionID, nextVersion, version.Kind,
		version.FromSequence, version.ToSequence, fromObservedAt, toObservedAt,
		version.SourceHash, version.Summary, string(claimsJSON), string(coverage),
		version.ModelProfile, version.ModelName, version.PromptVersion,
		version.InputTokens, version.OutputTokens, version.CreatedAt)
	if err != nil {
		return memory.SummarySnapshot{}, err
	}
	if tag.RowsAffected() == 0 {
		// 并发的相同 source_hash 已落库；返回既有版本，不推进第二次。
		existing, ok, err := byHash(tx)
		if err != nil {
			return memory.SummarySnapshot{}, err
		}
		if !ok {
			return memory.SummarySnapshot{}, errors.New("summary version conflict without existing row")
		}
		if err := tx.Commit(ctx); err != nil {
			return memory.SummarySnapshot{}, err
		}
		return existing, nil
	}
	if _, err := tx.Exec(ctx, `
UPDATE runtime_session_memory
SET summary_through_sequence = $3,
    summary_through_observed_at = $4,
    summary_version = $5,
    summary_updated_at = now()
WHERE organization_id = $1 AND session_id = $2`,
		version.OrganizationID, version.SessionID, version.ToSequence,
		toObservedAt, nextVersion); err != nil {
		return memory.SummarySnapshot{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return memory.SummarySnapshot{}, err
	}
	return memory.SummarySnapshot{
		Available:       true,
		VersionID:       summaryVersionID(version.SessionID, nextVersion),
		Version:         nextVersion,
		Kind:            version.Kind,
		Summary:         version.Summary,
		Claims:          append([]memory.SummaryClaim(nil), version.Claims...),
		FromSequence:    version.FromSequence,
		ToSequence:      version.ToSequence,
		SourceHash:      version.SourceHash,
		ModelProfile:    version.ModelProfile,
		ModelName:       version.ModelName,
		PromptVersion:   version.PromptVersion,
		DegradedReasons: memory.SummaryCoverageDegradedReasons(coverage),
		CreatedAt:       version.CreatedAt,
	}, nil
}

// EnqueueIdleSummaryJobs queues a summary target for sessions whose projected
// events have been idle beyond their organization timeout and whose latest
// projection is not covered by the summary watermark. It is safe to call from
// multiple Workers: the active-job unique index makes enqueueing idempotent.
func (s *Store) EnqueueIdleSummaryJobs(ctx context.Context, limit int) (int, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `
WITH candidates AS (
  SELECT m.organization_id, m.session_id,
         max(p.sequence) AS target_sequence,
         max(p.observed_at) AS target_observed_at
  FROM runtime_session_memory m
  JOIN runtime_judgment_settings s ON s.organization_id = m.organization_id
  JOIN runtime_session_memory_events p
    ON p.organization_id = m.organization_id AND p.session_id = m.session_id
  WHERE s.session_memory_enabled
    AND s.summary_enabled
    AND s.data_policy = 'redacted_excerpt'
    AND m.last_observed_at IS NOT NULL
    AND m.last_observed_at < now() - (s.summary_idle_timeout_seconds * interval '1 second')
    AND NOT EXISTS (
      SELECT 1 FROM runtime_session_memory_jobs j
      WHERE j.organization_id = m.organization_id AND j.session_id = m.session_id
        AND j.status IN ('pending', 'running')
    )
  GROUP BY m.organization_id, m.session_id, m.summary_through_sequence
  HAVING max(p.sequence) > m.summary_through_sequence
  ORDER BY max(p.observed_at) ASC
  LIMIT $1
)
INSERT INTO runtime_session_memory_jobs
  (organization_id, session_id, trigger, target_sequence, target_observed_at)
SELECT organization_id, session_id, 'idle', target_sequence, target_observed_at
FROM candidates
ON CONFLICT (organization_id, session_id) WHERE status IN ('pending', 'running') DO NOTHING
RETURNING id`, limit)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	return count, nil
}

// ClaimSummaryJob 领取一条 pending 任务（或租约过期的 running 任务），
// 使用 FOR UPDATE SKIP LOCKED 支持多 Worker，并返回会话当前摘要水位。
func (s *Store) ClaimSummaryJob(ctx context.Context, workerID string) (memory.SummaryJob, error) {
	var job memory.SummaryJob
	err := s.pool.QueryRow(ctx, `
WITH candidate AS (
  SELECT id FROM runtime_session_memory_jobs
  WHERE (status = 'pending' AND available_at <= now())
     OR (status = 'running' AND (locked_at IS NULL OR locked_at < now() - interval '10 minutes'))
  ORDER BY available_at, created_at
  FOR UPDATE SKIP LOCKED
  LIMIT 1
)
UPDATE runtime_session_memory_jobs j
SET status = 'running',
    attempt = j.attempt + 1,
    locked_by = $1,
    locked_at = now(),
    updated_at = now()
FROM candidate c
WHERE j.id = c.id
RETURNING j.id, j.organization_id, j.session_id, j.trigger,
          j.target_sequence, j.target_observed_at, j.attempt,
          COALESCE((SELECT m.summary_through_sequence
                    FROM runtime_session_memory m
                    WHERE m.organization_id = j.organization_id
                      AND m.session_id = j.session_id), 0)`,
		workerID).Scan(&job.ID, &job.OrganizationID, &job.SessionID, &job.Trigger,
		&job.TargetSequence, &job.TargetObservedAt, &job.Attempt, &job.AfterSequence)
	if errors.Is(err, pgx.ErrNoRows) {
		return memory.SummaryJob{}, memory.ErrNoSummaryJob
	}
	if err != nil {
		return memory.SummaryJob{}, err
	}
	return job, nil
}

// CompleteSummaryJob 把 running 任务标记为 succeeded。水位推进由
// SaveSummaryVersion 在同一事务内完成，这里不重复推进。
func (s *Store) CompleteSummaryJob(ctx context.Context, orgID, jobID string) error {
	_, err := s.pool.Exec(ctx, `
UPDATE runtime_session_memory_jobs
SET status = 'succeeded', last_error = '', locked_by = '', locked_at = NULL, updated_at = now()
WHERE organization_id = $1 AND id = $2 AND status = 'running'`, orgID, jobID)
	return err
}

// FailSummaryJob 记录一次失败。retryAt 非零时回到 pending 并按退避时间重试；
// retryAt 为零表示达到重试上限，任务进入 degraded 并在记忆状态行声明摘要层
// 降级（不阻断事件摄入或研判）。
func (s *Store) FailSummaryJob(ctx context.Context, orgID, jobID, code string, retryAt time.Time) error {
	if !retryAt.IsZero() {
		_, err := s.pool.Exec(ctx, `
UPDATE runtime_session_memory_jobs
SET status = 'pending', available_at = $3, last_error = $4,
    locked_by = '', locked_at = NULL, updated_at = now()
WHERE organization_id = $1 AND id = $2 AND status = 'running'`,
			orgID, jobID, retryAt.UTC(), code)
		return err
	}
	_, err := s.pool.Exec(ctx, `
WITH degraded_job AS (
  UPDATE runtime_session_memory_jobs
  SET status = 'degraded', last_error = $3, locked_by = '', locked_at = NULL, updated_at = now()
  WHERE organization_id = $1 AND id = $2 AND status = 'running'
  RETURNING session_id
)
UPDATE runtime_session_memory m
SET degraded_reasons = CASE
      WHEN m.degraded_reasons @> '["summary_degraded"]'::jsonb
        THEN m.degraded_reasons
      ELSE m.degraded_reasons || '["summary_degraded"]'::jsonb
    END,
    last_error_code = 'summary_degraded',
    updated_at = now()
FROM degraded_job
WHERE m.organization_id = $1 AND m.session_id = degraded_job.session_id`,
		orgID, jobID, code)
	return err
}

// SkipSummaryJob 标记预算超限跳过；不推进摘要水位，后续新任务仍可重试。
func (s *Store) SkipSummaryJob(ctx context.Context, orgID, jobID, code string) error {
	_, err := s.pool.Exec(ctx, `
UPDATE runtime_session_memory_jobs
SET status = 'skipped_budget', last_error = $3, locked_by = '', locked_at = NULL, updated_at = now()
WHERE organization_id = $1 AND id = $2 AND status = 'running'`, orgID, jobID, code)
	return err
}

// EnqueueSummaryJob 创建（或合并）一条摘要任务。每会话最多一个 pending/running
// 任务；已结束任务不阻塞新任务。它供摄入集成与测试使用。
func (s *Store) EnqueueSummaryJob(ctx context.Context, orgID, sessionID, trigger string, targetSequence int64, targetObservedAt *time.Time) error {
	if trigger == "" {
		trigger = memory.SummaryKindSegment
	}
	var observed any
	if targetObservedAt != nil {
		observed = targetObservedAt.UTC()
	}
	_, err := s.pool.Exec(ctx, `
INSERT INTO runtime_session_memory_jobs
  (organization_id, session_id, trigger, target_sequence, target_observed_at)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (organization_id, session_id) WHERE status IN ('pending', 'running') DO NOTHING`,
		orgID, sessionID, trigger, targetSequence, observed)
	return err
}

// EnqueueSummaryJobTx is the transaction-scoped variant used by ingestion.
// The memory state row must be written in the same transaction first because
// the job carries a composite foreign key to it.
func (s *Store) EnqueueSummaryJobTx(ctx context.Context, tx pgx.Tx, orgID, sessionID, trigger string, targetSequence int64, targetObservedAt *time.Time) error {
	if trigger == "" {
		trigger = memory.SummaryKindSegment
	}
	var observed any
	if targetObservedAt != nil {
		observed = targetObservedAt.UTC()
	}
	_, err := tx.Exec(ctx, `
INSERT INTO runtime_session_memory_jobs
  (organization_id, session_id, trigger, target_sequence, target_observed_at)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (organization_id, session_id) WHERE status IN ('pending', 'running') DO NOTHING`,
		orgID, sessionID, trigger, targetSequence, observed)
	return err
}

// SummaryCallCount 返回会话已实际领取（即已调用模型）的摘要次数总和，
// 用于 max_calls_per_session 预算。
func (s *Store) SummaryCallCount(ctx context.Context, orgID, sessionID string) (int, error) {
	var count int
	err := s.pool.QueryRow(ctx, `
SELECT COALESCE(SUM(attempt), 0)::int
FROM runtime_session_memory_jobs
WHERE organization_id = $1 AND session_id = $2`, orgID, sessionID).Scan(&count)
	return count, err
}

// SummarySegment 读取 summary_through_sequence 之后、目标水位之前的有界投影
// 并构建摘要分段。它不读取 native payload，不读取 TargetSequence 之后的事件；
// 同一会话使用事务级 advisory lock 串行化分段读取与水位判断。
func (s *Store) SummarySegment(ctx context.Context, orgID, sessionID string, afterSequence, throughSequence int64, maxEvents, maxBytes int) (memory.Segment, bool, error) {
	if throughSequence <= 0 {
		throughSequence = math.MaxInt64
	}
	limit := maxEvents
	if limit <= 0 {
		limit = memory.DefaultSummarySegmentEvents
	}
	if limit > memory.MaxSummarySegmentEvents {
		limit = memory.MaxSummarySegmentEvents
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return memory.Segment{}, false, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`,
		"axivow:session-summary:"+orgID+":"+sessionID); err != nil {
		return memory.Segment{}, false, fmt.Errorf("锁定会话摘要分段: %w", err)
	}
	rows, err := tx.Query(ctx, `
SELECT event_id, observed_at, sequence, event_kind, tool_name, path_dir,
       url_host, command_digest, excerpt, coverage
FROM runtime_session_memory_events
WHERE organization_id = $1 AND session_id = $2
  AND sequence > $3 AND sequence <= $4
ORDER BY sequence ASC, observed_at ASC, event_id ASC
LIMIT $5`, orgID, sessionID, afterSequence, throughSequence, limit)
	if err != nil {
		return memory.Segment{}, false, err
	}
	defer rows.Close()
	projections := make([]memory.Projection, 0, limit)
	for rows.Next() {
		var projection memory.Projection
		var coverage []byte
		if err := rows.Scan(&projection.EventID, &projection.ObservedAt, &projection.Sequence,
			&projection.EventKind, &projection.ToolName, &projection.PathDir,
			&projection.URLHost, &projection.CommandDigest, &projection.Excerpt, &coverage); err != nil {
			return memory.Segment{}, false, err
		}
		if len(coverage) > 0 {
			projection.Coverage = append(json.RawMessage(nil), coverage...)
		}
		projections = append(projections, projection)
	}
	if err := rows.Err(); err != nil {
		return memory.Segment{}, false, err
	}
	segment, ok, err := memory.BuildSegment(projections, memory.SegmentOptions{
		MaxEvents: maxEvents,
		MaxBytes:  maxBytes,
	})
	if err != nil {
		return memory.Segment{}, false, err
	}
	return segment, ok, nil
}
