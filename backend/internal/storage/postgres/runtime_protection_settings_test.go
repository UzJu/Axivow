package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

// A fresh organization has no runtime_judgment_settings row, but GET already
// serves DefaultSettings with settings_version=1. The first save echoes that
// version and must succeed instead of answering 409 forever; once the row
// exists, stale versions conflict.
func TestSaveProtectionSettingsFirstSaveFromDefaultVersion(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000143"
	bootstrapOrg(ctx, t, store, orgID, "org-protection-first", "admin")

	before, err := store.GetJudgmentSettings(ctx, orgID)
	if err != nil {
		t.Fatal(err)
	}
	if before.SettingsVersion != judgment.DefaultSettings().SettingsVersion {
		t.Fatalf("无行时 GET 必须返回默认版本，got %d", before.SettingsVersion)
	}

	blocking := true
	saved, err := store.SaveProtectionSettings(ctx, orgID, true, false, &blocking, before.SettingsVersion)
	if err != nil {
		t.Fatalf("首次保存不得冲突: %v", err)
	}
	if !saved.Enabled || saved.Shadow || saved.DetectionPlan.Mode != "primary" || !saved.SemanticDetectionEnabled {
		t.Fatalf("开启拦截的字段组合不正确: %+v", saved)
	}
	if saved.SettingsVersion == 0 {
		t.Fatal("首次保存后版本号必须可用于后续乐观校验")
	}

	if _, err := store.SaveProtectionSettings(ctx, orgID, true, false, &blocking, 999); !errors.Is(err, judgment.ErrSettingsVersionConflict) {
		t.Fatalf("过期版本必须冲突, got %v", err)
	}
}
