package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// detectionRolloutColumns is shared by every rollout query so the scan order
// stays in sync with scanDetectionRollout.
const detectionRolloutColumns = `id, organization_id, experiment_id, scope_kind, scope_value, arm,
  percentage, operating_point, plan_overrides, alert_projection, enabled, effective_from,
  effective_to, created_by, created_at`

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

// GetEffectiveRollout returns the newest enabled rollout for one exact scope
// that is effective at now. Organization rows match regardless of scope_value;
// every other scope kind requires an exact scope_value match. The bool is
// false when no rollout applies, which callers must treat as the default
// primary behavior (never as "safe").
//
// Callers that need the full scope hierarchy (organization > agent_product >
// surface > endpoint > device_group > session_bucket) should use
// ResolveEffectiveRollout.
func (s *Store) GetEffectiveRollout(ctx context.Context, orgID, experimentID, scopeKind, scopeValue string, now time.Time) (detection.Rollout, bool, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	row := s.pool.QueryRow(ctx, `
SELECT `+detectionRolloutColumns+`
FROM runtime_detection_rollouts
WHERE organization_id=$1 AND experiment_id=$2 AND enabled
  AND effective_from <= $5
  AND (effective_to IS NULL OR effective_to > $5)
  AND (
    ($3='organization' AND scope_kind='organization')
    OR ($3<>'organization' AND scope_kind=$3 AND scope_value=$4)
  )
ORDER BY `+rolloutScopePrioritySQL+`, effective_from DESC, created_at DESC
LIMIT 1`,
		orgID, experimentID, scopeKind, scopeValue, now)
	rollout, err := scanDetectionRollout(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return detection.Rollout{}, false, nil
	}
	if err != nil {
		return detection.Rollout{}, false, err
	}
	return rollout, true, nil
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
// device_group > session_bucket). Within a tier the newest effective_from wins.
// Only enabled rollouts whose window contains now are considered.
func (s *Store) ResolveEffectiveRollout(ctx context.Context, orgID, experimentID string, scope RolloutScope, now time.Time) (detection.Rollout, bool, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	row := s.pool.QueryRow(ctx, `
SELECT `+detectionRolloutColumns+`
FROM runtime_detection_rollouts
WHERE organization_id=$1 AND experiment_id=$2 AND enabled
  AND effective_from <= $3
  AND (effective_to IS NULL OR effective_to > $3)
  AND (
    scope_kind='organization'
    OR (scope_kind='agent_product'  AND $4 <> '' AND scope_value=$4)
    OR (scope_kind='surface'        AND $5 <> '' AND scope_value=$5)
    OR (scope_kind='endpoint'       AND $6 <> '' AND scope_value=$6)
    OR (scope_kind='device_group'   AND $7 <> '' AND scope_value=$7)
    OR (scope_kind='session_bucket' AND $8 <> '' AND scope_value=$8)
  )
ORDER BY `+rolloutScopePrioritySQL+`, effective_from DESC, created_at DESC
LIMIT 1`,
		orgID, experimentID, now,
		scope.AgentProduct, scope.Surface, scope.EndpointID, scope.DeviceGroup, scope.SessionBucket)
	rollout, err := scanDetectionRollout(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return detection.Rollout{}, false, nil
	}
	if err != nil {
		return detection.Rollout{}, false, err
	}
	return rollout, true, nil
}

// UpsertDetectionRollout creates or replaces the rollout identified by
// (organization, experiment_id, scope_kind, scope_value). Uniqueness is
// enforced by the table constraint, so an experiment never accumulates two
// rows for the same scope.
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
	row := s.pool.QueryRow(ctx, `
INSERT INTO runtime_detection_rollouts
  (organization_id, experiment_id, scope_kind, scope_value, arm, percentage, operating_point,
   plan_overrides, alert_projection, enabled, effective_from, effective_to, created_by)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
ON CONFLICT (organization_id, experiment_id, scope_kind, scope_value) DO UPDATE SET
  arm=EXCLUDED.arm,
  percentage=EXCLUDED.percentage,
  operating_point=EXCLUDED.operating_point,
  plan_overrides=EXCLUDED.plan_overrides,
  alert_projection=EXCLUDED.alert_projection,
  enabled=EXCLUDED.enabled,
  effective_from=EXCLUDED.effective_from,
  effective_to=EXCLUDED.effective_to
RETURNING `+detectionRolloutColumns,
		orgID, rollout.ExperimentID, string(rollout.ScopeKind), rollout.ScopeValue, string(rollout.Arm),
		rollout.Percentage, rollout.OperatingPoint, raw, string(projection), rollout.Enabled,
		effectiveFrom, rollout.EffectiveTo, rollout.CreatedBy)
	return scanDetectionRollout(row)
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
		&scopeKind, &rollout.ScopeValue, &arm, &rollout.Percentage, &rollout.OperatingPoint,
		&overrides, &projection, &rollout.Enabled, &rollout.EffectiveFrom, &effectiveTo,
		&rollout.CreatedBy, &rollout.CreatedAt); err != nil {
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
