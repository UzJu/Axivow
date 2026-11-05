package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/audit"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// detectionRolloutColumns is shared by every rollout query so the scan order
// stays in sync with scanDetectionRollout.
const detectionRolloutColumns = `id, organization_id, experiment_id, scope_kind, scope_value, arm,
  bucket_start, bucket_end, percentage, operating_point, plan_overrides, alert_projection, enabled,
  effective_from, effective_to, created_by, created_at`

// detectionRolloutAuditVersion tags the ledger entry for rollout upserts.
const detectionRolloutAuditVersion = "runtime-rollout-1"

// rolloutScopePrioritySQL orders scope kinds by precedence:
// organization > agent_product > surface > endpoint > device_group > session_bucket.
const rolloutScopePrioritySQL = `CASE scope_kind
  WHEN 'organization' THEN 0
  WHEN 'agent_product' THEN 1
  WHEN 'surface' THEN 2
  WHEN 'endpoint' THEN 3
  WHEN 'device_group' THEN 4
  WHEN 'session_bucket' THEN 5
  ELSE 6 END`

// ListDetectionRollouts lists the organization's rollouts, optionally for one
// experiment. Rows are ordered by experiment, scope precedence and newest
// effective_from so a caller can inspect the configured experiment without
// resolving a session.
func (s *Store) ListDetectionRollouts(ctx context.Context, orgID, experimentID string) ([]detection.Rollout, error) {
	rows, err := s.pool.Query(ctx, `
SELECT `+detectionRolloutColumns+`
FROM runtime_detection_rollouts
WHERE organization_id=$1 AND ($2='' OR experiment_id=$2)
ORDER BY experiment_id ASC, `+rolloutScopePrioritySQL+`, effective_from DESC, created_at DESC`,
		orgID, experimentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []detection.Rollout{}
	for rows.Next() {
		rollout, err := scanDetectionRollout(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rollout)
	}
	return out, rows.Err()
}

// GetEffectiveRollout returns the single enabled rollout for one exact scope
// that is effective at now. Organization rows match regardless of scope_value;
// every other scope kind requires an exact scope_value match. The bool is
// false when no rollout applies, which callers must treat as the default
// primary behavior (never as "safe").
//
// An exact scope may now contain one row per arm. Because this helper has no
// session bucket it cannot choose between arms; more than one matching row is
// reported as detection.ErrRolloutAmbiguousBucket. Callers that resolve a
// session must use ResolveEffectiveRollout instead.
func (s *Store) GetEffectiveRollout(ctx context.Context, orgID, experimentID, scopeKind, scopeValue string, now time.Time) (detection.Rollout, bool, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	rows, err := s.pool.Query(ctx, `
SELECT `+detectionRolloutColumns+`
FROM runtime_detection_rollouts
WHERE organization_id=$1 AND experiment_id=$2 AND enabled
  AND effective_from <= $5
  AND (effective_to IS NULL OR effective_to > $5)
  AND (
    ($3='organization' AND scope_kind='organization')
    OR ($3<>'organization' AND scope_kind=$3 AND scope_value=$4)
  )
ORDER BY `+rolloutScopePrioritySQL+`, effective_from DESC, created_at DESC`,
		orgID, experimentID, scopeKind, scopeValue, now)
	if err != nil {
		return detection.Rollout{}, false, err
	}
	defer rows.Close()
	found := []detection.Rollout{}
	for rows.Next() {
		rollout, err := scanDetectionRollout(rows)
		if err != nil {
			return detection.Rollout{}, false, err
		}
		found = append(found, rollout)
	}
	if err := rows.Err(); err != nil {
		return detection.Rollout{}, false, err
	}
	switch len(found) {
	case 0:
		return detection.Rollout{}, false, nil
	case 1:
		return found[0], true, nil
	default:
		return detection.Rollout{}, false, fmt.Errorf(
			"%w: exact scope experiment=%s scope=%s/%s has %d arms; resolve with a session bucket",
			detection.ErrRolloutAmbiguousBucket, experimentID, scopeKind, scopeValue, len(found))
	}
}

// ListActiveExperiments returns the experiment ids that have at least one
// enabled rollout effective at now. Experiments are ordered by their newest
// effective_from DESC, then experiment_id ASC, so callers can deterministically
// pick the first experiment that resolves a rollout for a session.
func (s *Store) ListActiveExperiments(ctx context.Context, orgID string, now time.Time) ([]string, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	rows, err := s.pool.Query(ctx, `
SELECT experiment_id
FROM runtime_detection_rollouts
WHERE organization_id=$1 AND enabled
  AND effective_from <= $2
  AND (effective_to IS NULL OR effective_to > $2)
GROUP BY experiment_id
ORDER BY MAX(effective_from) DESC, experiment_id ASC`, orgID, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var experimentID string
		if err := rows.Scan(&experimentID); err != nil {
			return nil, err
		}
		out = append(out, experimentID)
	}
	return out, rows.Err()
}

// RolloutScope is the session/endpoint context used to resolve a rollout
// across scope kinds. It is an alias of the detection type so the judgment
// layer can call the resolver without importing storage. Empty values never
// match a scoped row.
type RolloutScope = detection.RolloutScope

// ResolveEffectiveRollout resolves one experiment across every scope kind in
// precedence order (organization > agent_product > surface > endpoint >
// device_group > session_bucket). Within the winning tier the session's stable
// bucket selects the arm whose [bucket_start, bucket_end] contains it; a bucket
// covered by more than one row in that tier is an explicit ambiguity error, not
// a silent "newest wins". Only enabled rollouts whose window contains now are
// considered.
//
// The stable bucket is carried in scope.SessionBucket. The judgment layer
// computes it with detection.StableBucket(orgID, nativeSessionID, experimentID)
// before calling, because the bucket depends on the experiment id.
func (s *Store) ResolveEffectiveRollout(ctx context.Context, orgID, experimentID string, scope RolloutScope, now time.Time) (detection.Rollout, bool, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	bucket, err := rolloutResolutionBucket(scope.SessionBucket)
	if err != nil {
		return detection.Rollout{}, false, err
	}
	rows, err := s.pool.Query(ctx, `
SELECT `+detectionRolloutColumns+`
FROM runtime_detection_rollouts
WHERE organization_id=$1 AND experiment_id=$2 AND enabled
  AND effective_from <= $3
  AND (effective_to IS NULL OR effective_to > $3)
  AND bucket_start <= $9 AND bucket_end >= $9
  AND (
    scope_kind='organization'
    OR (scope_kind='agent_product'  AND $4 <> '' AND scope_value=$4)
    OR (scope_kind='surface'        AND $5 <> '' AND scope_value=$5)
    OR (scope_kind='endpoint'       AND $6 <> '' AND scope_value=$6)
    OR (scope_kind='device_group'   AND $7 <> '' AND scope_value=$7)
    OR (scope_kind='session_bucket' AND $8 <> '' AND scope_value=$8)
  )
ORDER BY `+rolloutScopePrioritySQL+`, effective_from DESC, created_at DESC`,
		orgID, experimentID, now,
		scope.AgentProduct, scope.Surface, scope.EndpointID, scope.DeviceGroup, scope.SessionBucket, bucket)
	if err != nil {
		return detection.Rollout{}, false, err
	}
	defer rows.Close()
	candidates := []detection.Rollout{}
	for rows.Next() {
		rollout, err := scanDetectionRollout(rows)
		if err != nil {
			return detection.Rollout{}, false, err
		}
		candidates = append(candidates, rollout)
	}
	if err := rows.Err(); err != nil {
		return detection.Rollout{}, false, err
	}
	return detection.SelectBucketRollout(candidates, bucket)
}

// rolloutResolutionBucket parses the stable 0-99 bucket carried in
// RolloutScope.SessionBucket. A missing or malformed bucket is an explicit
// error; callers must fall back to the default primary behavior rather than
// guess an arm.
func rolloutResolutionBucket(raw string) (int, error) {
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || value < 0 || value > 99 {
		return 0, fmt.Errorf("%w: %q", detection.ErrRolloutSessionBucketInvalid, raw)
	}
	return value, nil
}

// UpsertDetectionRollout creates or replaces the rollout identified by
// (organization, experiment_id, scope_kind, scope_value, arm). Multiple arms
// may coexist in one experiment/scope as long as their bucket ranges do not
// overlap; an overlap is rejected with detection.ErrRolloutBucketOverlap
// instead of silently overwriting another arm. The business write and its
// audit_events hash-chain entry commit in the same transaction, so a failed
// audit write rolls the rollout change back.
func (s *Store) UpsertDetectionRollout(ctx context.Context, orgID string, rollout detection.Rollout) (detection.Rollout, error) {
	if err := rollout.Validate(); err != nil {
		return detection.Rollout{}, err
	}
	overrides := rollout.PlanOverrides
	if overrides == nil {
		overrides = map[string]any{}
	}
	raw, err := json.Marshal(overrides)
	if err != nil {
		return detection.Rollout{}, fmt.Errorf("编码 plan_overrides: %w", err)
	}
	effectiveFrom := rollout.EffectiveFrom
	if effectiveFrom.IsZero() {
		effectiveFrom = time.Now().UTC()
	}
	projection := rollout.AlertProjection
	if projection == "" {
		projection = detection.AlertProjectionOn
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return detection.Rollout{}, fmt.Errorf("开始灰度配置事务: %w", err)
	}
	defer tx.Rollback(ctx)

	// Serialize writers for one experiment/scope so the overlap check and the
	// upsert see a consistent row set even under concurrent requests.
	if err := lockDetectionRolloutScope(ctx, tx, orgID, rollout); err != nil {
		return detection.Rollout{}, err
	}
	if err := checkDetectionRolloutBucketOverlap(ctx, tx, orgID, rollout); err != nil {
		return detection.Rollout{}, err
	}

	row := tx.QueryRow(ctx, `
INSERT INTO runtime_detection_rollouts
  (organization_id, experiment_id, scope_kind, scope_value, arm, bucket_start, bucket_end,
   percentage, operating_point, plan_overrides, alert_projection, enabled, effective_from,
   effective_to, created_by)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
ON CONFLICT (organization_id, experiment_id, scope_kind, scope_value, arm) DO UPDATE SET
  bucket_start=EXCLUDED.bucket_start,
  bucket_end=EXCLUDED.bucket_end,
  percentage=EXCLUDED.percentage,
  operating_point=EXCLUDED.operating_point,
  plan_overrides=EXCLUDED.plan_overrides,
  alert_projection=EXCLUDED.alert_projection,
  enabled=EXCLUDED.enabled,
  effective_from=EXCLUDED.effective_from,
  effective_to=EXCLUDED.effective_to
RETURNING `+detectionRolloutColumns,
		orgID, rollout.ExperimentID, string(rollout.ScopeKind), rollout.ScopeValue, string(rollout.Arm),
		rollout.BucketStart, rollout.BucketEnd,
		rollout.Percentage, rollout.OperatingPoint, raw, string(projection), rollout.Enabled,
		effectiveFrom, rollout.EffectiveTo, rollout.CreatedBy)
	saved, err := scanDetectionRollout(row)
	if err != nil {
		return detection.Rollout{}, err
	}
	if err := s.appendDetectionRolloutAuditTx(ctx, tx, orgID, saved); err != nil {
		return detection.Rollout{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return detection.Rollout{}, fmt.Errorf("提交灰度配置事务: %w", err)
	}
	return saved, nil
}

// lockDetectionRolloutScope takes a transaction-scoped advisory lock keyed by
// the experiment/scope tuple. It serializes overlap checks and upserts without
// requiring an exclusion constraint extension.
func lockDetectionRolloutScope(ctx context.Context, tx pgx.Tx, orgID string, rollout detection.Rollout) error {
	scopeValue := rollout.ScopeValue
	if rollout.ScopeKind == detection.ScopeOrganization {
		// Organization rows match every session in the organization, so they
		// share one logical scope regardless of the stored scope_value.
		scopeValue = ""
	}
	// PostgreSQL text cannot contain NUL bytes, so hash the tuple before using
	// it as an advisory-lock key. The separator is internal to the hash input,
	// never sent to PostgreSQL.
	sum := sha256.Sum256([]byte(orgID + "\x1f" + rollout.ExperimentID + "\x1f" +
		string(rollout.ScopeKind) + "\x1f" + scopeValue))
	key := hex.EncodeToString(sum[:])
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, key); err != nil {
		return fmt.Errorf("锁定灰度配置作用域: %w", err)
	}
	return nil
}

// checkDetectionRolloutBucketOverlap rejects a row whose bucket range
// intersects another arm in the same experiment/scope. The row being updated
// (same arm) is excluded because it is the upsert target, not a second arm.
// Organization scope ignores scope_value, matching the resolver semantics.
func checkDetectionRolloutBucketOverlap(ctx context.Context, tx pgx.Tx, orgID string, rollout detection.Rollout) error {
	var otherArm string
	var otherStart, otherEnd int
	err := tx.QueryRow(ctx, `
SELECT arm, bucket_start, bucket_end
FROM runtime_detection_rollouts
WHERE organization_id=$1 AND experiment_id=$2
  AND (
    ($3='organization' AND scope_kind='organization')
    OR ($3<>'organization' AND scope_kind=$3 AND scope_value=$4)
  )
  AND arm <> $5
  AND bucket_start <= $6 AND bucket_end >= $7
ORDER BY bucket_start ASC, arm ASC
LIMIT 1`,
		orgID, rollout.ExperimentID, string(rollout.ScopeKind), rollout.ScopeValue,
		string(rollout.Arm), rollout.BucketEnd, rollout.BucketStart).Scan(&otherArm, &otherStart, &otherEnd)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("检查灰度分桶重叠: %w", err)
	}
	return fmt.Errorf("%w: arm %s [%d,%d] 与已有 arm %s [%d,%d] 在 experiment=%s scope=%s/%s 重叠",
		detection.ErrRolloutBucketOverlap, rollout.Arm, rollout.BucketStart, rollout.BucketEnd,
		otherArm, otherStart, otherEnd, rollout.ExperimentID, rollout.ScopeKind, rollout.ScopeValue)
}

// appendDetectionRolloutAuditTx appends the rollout upsert to the organization
// hash chain using the caller's transaction. An audit failure aborts the
// business transaction (fail-closed).
func (s *Store) appendDetectionRolloutAuditTx(ctx context.Context, tx pgx.Tx, orgID string, rollout detection.Rollout) error {
	entry := audit.Entry{
		Source:        audit.SourceHTTP,
		ActorType:     "user",
		ActorID:       rollout.CreatedBy,
		Action:        "runtime.rollout.upsert",
		ActionVersion: detectionRolloutAuditVersion,
		TargetType:    "detection_rollout",
		TargetID:      rollout.ID,
		Outcome:       audit.OutcomeSuccess,
		Payload: map[string]any{
			"experiment_id":    rollout.ExperimentID,
			"arm":              string(rollout.Arm),
			"scope_kind":       string(rollout.ScopeKind),
			"scope_value":      rollout.ScopeValue,
			"bucket_start":     rollout.BucketStart,
			"bucket_end":       rollout.BucketEnd,
			"percentage":       rollout.Percentage,
			"alert_projection": string(rollout.AlertProjection),
		},
	}
	if strings.TrimSpace(entry.ActorID) == "" {
		entry.Source = audit.SourceSystem
		entry.ActorType = "system"
	}
	if _, err := s.AppendAuditEventTx(ctx, tx, orgID, entry); err != nil {
		return fmt.Errorf("写入灰度配置审计: %w", err)
	}
	return nil
}

type rolloutScanner interface {
	Scan(dest ...any) error
}

func scanDetectionRollout(row rolloutScanner) (detection.Rollout, error) {
	var rollout detection.Rollout
	var scopeKind, arm, projection string
	var overrides []byte
	var effectiveTo *time.Time
	if err := row.Scan(&rollout.ID, &rollout.OrganizationID, &rollout.ExperimentID,
		&scopeKind, &rollout.ScopeValue, &arm, &rollout.BucketStart, &rollout.BucketEnd,
		&rollout.Percentage, &rollout.OperatingPoint, &overrides, &projection, &rollout.Enabled,
		&rollout.EffectiveFrom, &effectiveTo, &rollout.CreatedBy, &rollout.CreatedAt); err != nil {
		return detection.Rollout{}, err
	}
	rollout.ScopeKind = detection.ScopeKind(scopeKind)
	rollout.Arm = detection.Arm(arm)
	rollout.AlertProjection = detection.AlertProjection(projection)
	rollout.EffectiveTo = effectiveTo
	if len(overrides) > 0 {
		if err := json.Unmarshal(overrides, &rollout.PlanOverrides); err != nil {
			return detection.Rollout{}, fmt.Errorf("解析 plan_overrides: %w", err)
		}
	}
	if rollout.PlanOverrides == nil {
		rollout.PlanOverrides = map[string]any{}
	}
	return rollout, nil
}
