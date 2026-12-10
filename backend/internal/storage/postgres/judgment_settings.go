package postgres

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

// judgmentSettingsQuerier is implemented by both the pool and a transaction so
// ingestion can read the same organization settings without a second
// connection or a partial view of the batch.
type judgmentSettingsQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func (s *Store) defaultJudgmentSettings() judgment.Settings {
	item := judgment.DefaultSettings()
	if s.judgmentProfileID != "" {
		item.ProfileID = s.judgmentProfileID
	}
	if s.judgmentDataPolicy != "" {
		item.DataPolicy = s.judgmentDataPolicy
	}
	if s.judgmentMaxEvents > 0 {
		item.MaxEvents = s.judgmentMaxEvents
	}
	if s.judgmentMaxInputTokens > 0 {
		item.MaxInputTokens = s.judgmentMaxInputTokens
	}
	item.SessionMemory.Enabled = s.sessionMemoryEnabled
	if s.sessionMemoryDataPolicy != "" {
		item.DataPolicy = s.sessionMemoryDataPolicy
	}
	item.SessionMemory.Summary.Enabled = s.sessionSummaryEnabled
	if s.summaryProfileID != "" {
		item.SessionMemory.Summary.ProfileID = s.summaryProfileID
	}
	if s.summarySegmentEvents > 0 {
		item.SessionMemory.Summary.SegmentEvents = s.summarySegmentEvents
	}
	if s.summarySegmentBytes > 0 {
		item.SessionMemory.Summary.SegmentBytes = s.summarySegmentBytes
	}
	if s.summaryMaxCalls > 0 {
		item.SessionMemory.Summary.MaxCallsPerSession = s.summaryMaxCalls
	}
	if s.summaryMaxInputTokens > 0 {
		item.SessionMemory.Summary.MaxInputTokens = s.summaryMaxInputTokens
	}
	if s.summaryIdleTimeout > 0 {
		item.SessionMemory.Summary.IdleTimeoutSeconds = s.summaryIdleTimeout
	}
	return item
}

func (s *Store) GetJudgmentSettings(ctx context.Context, orgID string) (judgment.Settings, error) {
	return s.judgmentSettings(ctx, s.pool, orgID)
}

func (s *Store) judgmentSettingsTx(ctx context.Context, tx pgx.Tx, orgID string) (judgment.Settings, error) {
	return s.judgmentSettings(ctx, tx, orgID)
}

func (s *Store) judgmentSettings(ctx context.Context, q judgmentSettingsQuerier, orgID string) (judgment.Settings, error) {
	item := s.defaultJudgmentSettings()
	var events []string
	var sourcesJSON []byte
	var planJSON []byte
	var productPlansJSON []byte
	err := q.QueryRow(ctx, `
SELECT enabled, async_enabled, shadow_enabled, settings_version, events, timeout_ms, min_confidence, failure_mode,
       risk_block_threshold, canary_percent, shadow, profile_id, data_policy,
       context_profile, content_sources, semantic_detection_enabled, detection_plan,
       detection_product_plans,
       max_events, max_input_tokens,
       session_memory_enabled, session_memory_recent_window_events,
       session_memory_relevance_limit, session_memory_max_input_tokens,
       summary_enabled, summary_profile_id, summary_segment_events,
       summary_segment_bytes, summary_max_calls_per_session,
       summary_max_input_tokens, summary_idle_timeout_seconds, updated_at, sync_profile_id
FROM runtime_judgment_settings WHERE organization_id = $1`, orgID).Scan(
		&item.Enabled, &item.AsyncEnabled, &item.ShadowEnabled, &item.SettingsVersion, &events, &item.TimeoutMS, &item.MinConfidence, &item.FailureMode,
		&item.RiskBlockThreshold, &item.CanaryPercent, &item.Shadow, &item.ProfileID, &item.DataPolicy,
		&item.ContextProfile, &sourcesJSON, &item.SemanticDetectionEnabled, &planJSON, &productPlansJSON,
		&item.MaxEvents, &item.MaxInputTokens,
		&item.SessionMemory.Enabled, &item.SessionMemory.RecentWindowEvents,
		&item.SessionMemory.RelevanceLimit, &item.SessionMemory.MaxInputTokens,
		&item.SessionMemory.Summary.Enabled, &item.SessionMemory.Summary.ProfileID,
		&item.SessionMemory.Summary.SegmentEvents, &item.SessionMemory.Summary.SegmentBytes,
		&item.SessionMemory.Summary.MaxCallsPerSession, &item.SessionMemory.Summary.MaxInputTokens,
		&item.SessionMemory.Summary.IdleTimeoutSeconds, &item.UpdatedAt, &item.SyncProfileID)
	if errors.Is(err, pgx.ErrNoRows) {
		return s.defaultJudgmentSettings(), nil
	}
	if err != nil {
		return judgment.Settings{}, err
	}
	if events != nil {
		item.Events = events
	}
	if len(sourcesJSON) > 0 {
		if err := json.Unmarshal(sourcesJSON, &item.ContentSources); err != nil {
			return judgment.Settings{}, err
		}
	}
	if item.ContextProfile == "" {
		item.ContextProfile = "balanced"
	}
	if item.ContentSources == (judgment.ContentSources{}) {
		item.ContentSources = judgment.DefaultContentSources()
	}
	if len(planJSON) > 0 {
		if err := json.Unmarshal(planJSON, &item.DetectionPlan); err != nil {
			return judgment.Settings{}, err
		}
	}
	if item.DetectionPlan.Mode == "" {
		item.DetectionPlan = detection.DefaultPlan()
	}
	if item.DetectionPlan.CounterfactualMaxFlows == 0 {
		item.DetectionPlan.CounterfactualMaxFlows = detection.DefaultPlan().CounterfactualMaxFlows
	}
	if item.DetectionPlan.MaxModelCallsPerTurn == 0 {
		item.DetectionPlan.MaxModelCallsPerTurn = detection.DefaultPlan().MaxModelCallsPerTurn
	}
	item.DetectionProductPlans = map[string]detection.Plan{}
	if len(productPlansJSON) > 0 {
		var plans map[string]detection.Plan
		// Strict per-plan decode: detection.Plan.UnmarshalJSON rejects unknown
		// fields and validates bounds, so a corrupt row fails instead of being
		// silently treated as an empty override.
		if err := json.Unmarshal(productPlansJSON, &plans); err != nil {
			return judgment.Settings{}, err
		}
		item.DetectionProductPlans = normalizeProductPlanKeys(plans)
	}
	return item, nil
}

// normalizeProductPlanKeys trims and lowercases persisted product keys so
// lookups use one spelling. Overrides are complete snapshots and are never
// merged with the base plan.
func normalizeProductPlanKeys(plans map[string]detection.Plan) map[string]detection.Plan {
	out := make(map[string]detection.Plan, len(plans))
	for key, plan := range plans {
		out[detection.NormalizeAgentProduct(key)] = plan
	}
	return out
}

func (s *Store) SaveJudgmentSettings(ctx context.Context, orgID string, item judgment.Settings) (judgment.Settings, error) {
	if item.Events == nil {
		item.Events = []string{}
	}
	sourcesJSON, err := json.Marshal(item.ContentSources)
	if err != nil {
		return judgment.Settings{}, err
	}
	if item.DetectionPlan.Mode == "" {
		item.DetectionPlan = detection.DefaultPlan()
	}
	if item.DetectionPlan.CounterfactualMaxFlows == 0 {
		item.DetectionPlan.CounterfactualMaxFlows = detection.DefaultPlan().CounterfactualMaxFlows
	}
	if item.DetectionPlan.MaxModelCallsPerTurn == 0 {
		item.DetectionPlan.MaxModelCallsPerTurn = detection.DefaultPlan().MaxModelCallsPerTurn
	}
	planJSON, err := json.Marshal(item.DetectionPlan)
	if err != nil {
		return judgment.Settings{}, err
	}
	// Nil means "no overrides"; persist an explicit empty object so readers
	// never have to distinguish NULL from empty.
	productPlans := item.DetectionProductPlans
	if productPlans == nil {
		productPlans = map[string]detection.Plan{}
	}
	productPlansJSON, err := json.Marshal(normalizeProductPlanKeys(productPlans))
	if err != nil {
		return judgment.Settings{}, err
	}
	err = s.pool.QueryRow(ctx, `
INSERT INTO runtime_judgment_settings
  (organization_id, enabled, async_enabled, shadow_enabled, settings_version, events, timeout_ms, min_confidence, failure_mode,
   risk_block_threshold, canary_percent, shadow, profile_id, data_policy,
   max_events, max_input_tokens,
   session_memory_enabled, session_memory_recent_window_events,
   session_memory_relevance_limit, session_memory_max_input_tokens,
   summary_enabled, summary_profile_id, summary_segment_events,
   summary_segment_bytes, summary_max_calls_per_session,
   summary_max_input_tokens, summary_idle_timeout_seconds, updated_at,
   context_profile, content_sources, semantic_detection_enabled, detection_plan,
   detection_product_plans, sync_profile_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14,
        $15, $16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26, $27,
        now(), $28, $29, $30, $31, $32, $33)
ON CONFLICT (organization_id) DO UPDATE SET
  enabled = EXCLUDED.enabled, async_enabled = EXCLUDED.async_enabled,
  shadow_enabled = EXCLUDED.shadow_enabled,
  settings_version = runtime_judgment_settings.settings_version + 1,
  events = EXCLUDED.events, timeout_ms = EXCLUDED.timeout_ms,
  min_confidence = EXCLUDED.min_confidence, failure_mode = EXCLUDED.failure_mode,
  risk_block_threshold = EXCLUDED.risk_block_threshold, canary_percent = EXCLUDED.canary_percent,
  shadow = EXCLUDED.shadow, profile_id = EXCLUDED.profile_id,
  data_policy = EXCLUDED.data_policy, max_events = EXCLUDED.max_events,
  max_input_tokens = EXCLUDED.max_input_tokens,
  session_memory_enabled = EXCLUDED.session_memory_enabled,
  session_memory_recent_window_events = EXCLUDED.session_memory_recent_window_events,
  session_memory_relevance_limit = EXCLUDED.session_memory_relevance_limit,
  session_memory_max_input_tokens = EXCLUDED.session_memory_max_input_tokens,
  summary_enabled = EXCLUDED.summary_enabled,
  summary_profile_id = EXCLUDED.summary_profile_id,
  summary_segment_events = EXCLUDED.summary_segment_events,
  summary_segment_bytes = EXCLUDED.summary_segment_bytes,
  summary_max_calls_per_session = EXCLUDED.summary_max_calls_per_session,
  summary_max_input_tokens = EXCLUDED.summary_max_input_tokens,
  summary_idle_timeout_seconds = EXCLUDED.summary_idle_timeout_seconds,
  context_profile = EXCLUDED.context_profile,
  content_sources = EXCLUDED.content_sources,
  semantic_detection_enabled = EXCLUDED.semantic_detection_enabled,
  detection_plan = EXCLUDED.detection_plan,
  detection_product_plans = EXCLUDED.detection_product_plans,
  sync_profile_id = EXCLUDED.sync_profile_id,
  updated_at = now()
WHERE $34 = 0 OR runtime_judgment_settings.settings_version = $34
RETURNING enabled, async_enabled, shadow_enabled, settings_version, events, timeout_ms, min_confidence, failure_mode,
          risk_block_threshold, canary_percent, shadow, profile_id, data_policy,
          context_profile, content_sources, semantic_detection_enabled, detection_plan,
          detection_product_plans,
          max_events, max_input_tokens,
          session_memory_enabled, session_memory_recent_window_events,
          session_memory_relevance_limit, session_memory_max_input_tokens,
          summary_enabled, summary_profile_id, summary_segment_events,
          summary_segment_bytes, summary_max_calls_per_session,
          summary_max_input_tokens, summary_idle_timeout_seconds, updated_at, sync_profile_id`,
		orgID, item.Enabled, item.AsyncEnabled, item.ShadowEnabled, item.SettingsVersion, item.Events, item.TimeoutMS, item.MinConfidence, item.FailureMode,
		item.RiskBlockThreshold, item.CanaryPercent, item.Shadow, item.ProfileID, item.DataPolicy,
		item.MaxEvents, item.MaxInputTokens,
		item.SessionMemory.Enabled, item.SessionMemory.RecentWindowEvents,
		item.SessionMemory.RelevanceLimit, item.SessionMemory.MaxInputTokens,
		item.SessionMemory.Summary.Enabled, item.SessionMemory.Summary.ProfileID,
		item.SessionMemory.Summary.SegmentEvents, item.SessionMemory.Summary.SegmentBytes,
		item.SessionMemory.Summary.MaxCallsPerSession, item.SessionMemory.Summary.MaxInputTokens,
		item.SessionMemory.Summary.IdleTimeoutSeconds,
		item.ContextProfile, sourcesJSON, item.SemanticDetectionEnabled, planJSON,
		productPlansJSON, item.SyncProfileID, item.SettingsVersion,
	).Scan(
		&item.Enabled, &item.AsyncEnabled, &item.ShadowEnabled, &item.SettingsVersion, &item.Events, &item.TimeoutMS, &item.MinConfidence, &item.FailureMode,
		&item.RiskBlockThreshold, &item.CanaryPercent, &item.Shadow, &item.ProfileID, &item.DataPolicy,
		&item.ContextProfile, &sourcesJSON, &item.SemanticDetectionEnabled, &planJSON, &productPlansJSON,
		&item.MaxEvents, &item.MaxInputTokens,
		&item.SessionMemory.Enabled, &item.SessionMemory.RecentWindowEvents,
		&item.SessionMemory.RelevanceLimit, &item.SessionMemory.MaxInputTokens,
		&item.SessionMemory.Summary.Enabled, &item.SessionMemory.Summary.ProfileID,
		&item.SessionMemory.Summary.SegmentEvents, &item.SessionMemory.Summary.SegmentBytes,
		&item.SessionMemory.Summary.MaxCallsPerSession, &item.SessionMemory.Summary.MaxInputTokens,
		&item.SessionMemory.Summary.IdleTimeoutSeconds, &item.UpdatedAt, &item.SyncProfileID)
	if err != nil {
		// A stale settings_version makes the conditional DO UPDATE match no row.
		// The insert path always returns a row, so ErrNoRows is a version
		// conflict, not a missing record.
		if errors.Is(err, pgx.ErrNoRows) {
			return judgment.Settings{}, judgment.ErrSettingsVersionConflict
		}
		return judgment.Settings{}, err
	}
	item.DetectionProductPlans = map[string]detection.Plan{}
	if len(productPlansJSON) > 0 {
		var plans map[string]detection.Plan
		if err := json.Unmarshal(productPlansJSON, &plans); err != nil {
			return judgment.Settings{}, err
		}
		item.DetectionProductPlans = normalizeProductPlanKeys(plans)
	}
	return item, nil
}
