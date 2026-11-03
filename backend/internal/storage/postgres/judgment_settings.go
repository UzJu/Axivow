package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

func (s *Store) GetJudgmentSettings(ctx context.Context, orgID string) (judgment.Settings, error) {
	item := judgment.DefaultSettings()
	var events []string
	err := s.pool.QueryRow(ctx, `
SELECT enabled, async_enabled, events, timeout_ms, min_confidence, failure_mode,
       risk_block_threshold, canary_percent, shadow, updated_at
FROM runtime_judgment_settings WHERE organization_id = $1`, orgID).Scan(
		&item.Enabled, &item.AsyncEnabled, &events, &item.TimeoutMS, &item.MinConfidence, &item.FailureMode,
		&item.RiskBlockThreshold, &item.CanaryPercent, &item.Shadow, &item.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return judgment.DefaultSettings(), nil
	}
	if err != nil {
		return judgment.Settings{}, err
	}
	if events != nil {
		item.Events = events
	}
	return item, nil
}

func (s *Store) SaveJudgmentSettings(ctx context.Context, orgID string, item judgment.Settings) (judgment.Settings, error) {
	if item.Events == nil {
		item.Events = []string{}
	}
	err := s.pool.QueryRow(ctx, `
INSERT INTO runtime_judgment_settings
  (organization_id, enabled, async_enabled, events, timeout_ms, min_confidence, failure_mode,
   risk_block_threshold, canary_percent, shadow, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, now())
ON CONFLICT (organization_id) DO UPDATE SET
  enabled = EXCLUDED.enabled, async_enabled = EXCLUDED.async_enabled,
  events = EXCLUDED.events, timeout_ms = EXCLUDED.timeout_ms,
  min_confidence = EXCLUDED.min_confidence, failure_mode = EXCLUDED.failure_mode,
  risk_block_threshold = EXCLUDED.risk_block_threshold, canary_percent = EXCLUDED.canary_percent,
  shadow = EXCLUDED.shadow, updated_at = now()
RETURNING enabled, async_enabled, events, timeout_ms, min_confidence, failure_mode,
          risk_block_threshold, canary_percent, shadow, updated_at`,
		orgID, item.Enabled, item.AsyncEnabled, item.Events, item.TimeoutMS, item.MinConfidence, item.FailureMode,
		item.RiskBlockThreshold, item.CanaryPercent, item.Shadow,
	).Scan(&item.Enabled, &item.AsyncEnabled, &item.Events, &item.TimeoutMS, &item.MinConfidence, &item.FailureMode,
		&item.RiskBlockThreshold, &item.CanaryPercent, &item.Shadow, &item.UpdatedAt)
	return item, err
}
