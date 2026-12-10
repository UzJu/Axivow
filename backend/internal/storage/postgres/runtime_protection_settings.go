package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

// SaveProtectionSettings writes the customer-facing switches. When
// blockingEnabled is non-nil it also applies the synchronous blocking
// combination atomically: on enables sync judgment, disables its shadow,
// switches the detection plan to primary and enables semantic detection; off
// disables sync judgment and restores its shadow. Every other legacy field
// (content policy, model profile, event list, budgets) is preserved.
func (s *Store) SaveProtectionSettings(ctx context.Context, orgID string, asyncEnabled, shadowEnabled bool, blockingEnabled *bool, expectedVersion int64) (judgment.Settings, error) {
	row := s.pool.QueryRow(ctx, `
UPDATE runtime_judgment_settings
SET async_enabled = $2, shadow_enabled = $3,
    enabled = CASE WHEN $4::boolean IS NULL THEN enabled ELSE $4::boolean END,
    shadow = CASE WHEN $4::boolean IS NULL THEN shadow ELSE NOT $4::boolean END,
    semantic_detection_enabled =
        CASE WHEN $4::boolean THEN true ELSE semantic_detection_enabled END,
    detection_plan = CASE WHEN $4::boolean
        THEN jsonb_set(COALESCE(detection_plan, '{}'::jsonb), '{mode}', '"primary"'::jsonb)
        ELSE detection_plan END,
    settings_version = settings_version + 1, updated_at = now()
WHERE organization_id = $1 AND ($5 = 0 OR settings_version = $5)
RETURNING settings_version`, orgID, asyncEnabled, shadowEnabled, blockingEnabled, expectedVersion)
	var version int64
	err := row.Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		// No row yet: GET serves DefaultSettings, whose version is 1. A client
		// echoing that version is not stale; any other non-zero expectation is.
		defaults := s.defaultJudgmentSettings()
		if expectedVersion > 0 && expectedVersion != defaults.SettingsVersion {
			return judgment.Settings{}, judgment.ErrSettingsVersionConflict
		}
		item := defaults
		item.AsyncEnabled = asyncEnabled
		item.ShadowEnabled = shadowEnabled
		applyProtectionBlocking(&item, blockingEnabled)
		// Keep the version the client just saw so the next save can fence
		// against it; SaveJudgmentSettings inserts this value.
		item.SettingsVersion = defaults.SettingsVersion
		saved, saveErr := s.SaveJudgmentSettings(ctx, orgID, item)
		if saveErr != nil {
			return judgment.Settings{}, saveErr
		}
		return saved, nil
	}
	if err != nil {
		return judgment.Settings{}, err
	}
	item, err := s.GetJudgmentSettings(ctx, orgID)
	if err != nil {
		return judgment.Settings{}, err
	}
	item.SettingsVersion = version
	return item, nil
}

// applyProtectionBlocking mirrors the SQL mapping for the insert path.
func applyProtectionBlocking(item *judgment.Settings, blockingEnabled *bool) {
	if blockingEnabled == nil {
		return
	}
	item.Enabled = *blockingEnabled
	item.Shadow = !*blockingEnabled
	if *blockingEnabled {
		item.SemanticDetectionEnabled = true
		item.DetectionPlan.Mode = "primary"
	}
}
