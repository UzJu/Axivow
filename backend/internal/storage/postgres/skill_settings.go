package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

// ConfigureSkillAssessmentDefaults 设置组织未保存设置时使用的部署默认值。
// 必须在开始服务请求前调用。
func (s *Store) ConfigureSkillAssessmentDefaults(item assessment.SkillAssessmentSettings) {
	s.skillAssessmentDefaults = item
}

// GetSkillAssessmentSettings 读取组织设置；没有保存行时返回部署默认值，
// 并标记 Source=yaml，避免把默认值当成组织已确认的配置。
func (s *Store) GetSkillAssessmentSettings(ctx context.Context, orgID string) (assessment.SkillAssessmentSettings, error) {
	item := s.skillAssessmentDefaults
	var trigger, severity string
	var updatedAt time.Time
	err := s.pool.QueryRow(ctx, `
SELECT auto_enabled, sandbox_enabled, sandbox_trigger, sandbox_min_severity, updated_at
FROM skill_assessment_settings WHERE organization_id=$1`, orgID).
		Scan(&item.AutoEnabled, &item.SandboxEnabled, &trigger, &severity, &updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return item, nil
	}
	if err != nil {
		return item, err
	}
	item.SandboxTrigger, item.SandboxMinSeverity = trigger, assessment.Severity(severity)
	item.Source, item.UpdatedAt = "organization", updatedAt
	return item, nil
}

// SaveSkillAssessmentSettings 以 upsert 保存组织设置并回读实际持久化结果。
func (s *Store) SaveSkillAssessmentSettings(ctx context.Context, orgID string, item assessment.SkillAssessmentSettings, actorID string) (assessment.SkillAssessmentSettings, error) {
	_, err := s.pool.Exec(ctx, `
INSERT INTO skill_assessment_settings
  (organization_id, auto_enabled, sandbox_enabled, sandbox_trigger, sandbox_min_severity, updated_by, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,now())
ON CONFLICT (organization_id) DO UPDATE SET
  auto_enabled=EXCLUDED.auto_enabled, sandbox_enabled=EXCLUDED.sandbox_enabled,
  sandbox_trigger=EXCLUDED.sandbox_trigger, sandbox_min_severity=EXCLUDED.sandbox_min_severity,
  updated_by=EXCLUDED.updated_by, updated_at=now()`,
		orgID, item.AutoEnabled, item.SandboxEnabled, item.SandboxTrigger, string(item.SandboxMinSeverity), actorID)
	if err != nil {
		return assessment.SkillAssessmentSettings{}, err
	}
	return s.GetSkillAssessmentSettings(ctx, orgID)
}
