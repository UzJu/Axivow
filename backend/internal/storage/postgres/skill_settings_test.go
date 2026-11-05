package postgres

import (
	"context"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

func TestSkillAssessmentSettingsDefaultsAndSave(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	org := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, org, "settings-smoke", "admin")

	got, err := store.GetSkillAssessmentSettings(ctx, org)
	if err != nil {
		t.Fatalf("初始读取设置: %v", err)
	}
	if got.Source != "yaml" || !got.AutoEnabled || got.SandboxEnabled || got.SandboxTrigger != "all" || got.SandboxMinSeverity != assessment.SeverityMedium {
		t.Fatalf("部署默认值不符: %+v", got)
	}

	saved, err := store.SaveSkillAssessmentSettings(ctx, org, assessment.SkillAssessmentSettings{
		AutoEnabled:        false,
		SandboxEnabled:     true,
		SandboxTrigger:     "risk_findings",
		SandboxMinSeverity: assessment.SeverityHigh,
	}, "user-1")
	if err != nil {
		t.Fatalf("保存设置: %v", err)
	}
	if saved.Source != "organization" || saved.AutoEnabled || !saved.SandboxEnabled ||
		saved.SandboxTrigger != "risk_findings" || saved.SandboxMinSeverity != assessment.SeverityHigh {
		t.Fatalf("保存后回读不符: %+v", saved)
	}

	reloaded, err := store.GetSkillAssessmentSettings(ctx, org)
	if err != nil {
		t.Fatalf("再次读取设置: %v", err)
	}
	if reloaded.Source != "organization" || reloaded.AutoEnabled || !reloaded.SandboxEnabled ||
		reloaded.SandboxTrigger != "risk_findings" || reloaded.SandboxMinSeverity != assessment.SeverityHigh {
		t.Fatalf("持久化设置不符: %+v", reloaded)
	}
}
