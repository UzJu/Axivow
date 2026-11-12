package postgres

import (
	"context"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

func TestJudgmentSettingsRoundTripIncludesMemoryControls(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000d1"
	bootstrapOrg(ctx, t, store, orgID, "org-settings-roundtrip", "admin")

	want := judgment.DefaultSettings()
	want.AsyncEnabled = true
	want.ProfileID = "profile-test"
	want.DataPolicy = "redacted_excerpt"
	want.MaxEvents = 60
	want.MaxInputTokens = 9000
	want.SessionMemory.Enabled = true
	want.SessionMemory.RecentWindowEvents = 30
	want.SessionMemory.RelevanceLimit = 25
	want.SessionMemory.MaxInputTokens = 13000
	want.SessionMemory.Summary.Enabled = true
	want.SessionMemory.Summary.ProfileID = "summary-profile"
	want.SessionMemory.Summary.SegmentEvents = 40
	want.SessionMemory.Summary.SegmentBytes = 32768
	want.SessionMemory.Summary.MaxCallsPerSession = 20
	want.SessionMemory.Summary.MaxInputTokens = 11000
	want.SessionMemory.Summary.IdleTimeoutSeconds = 600
	override := detection.DefaultPlan()
	override.Mode = "primary"
	override.MaxTokensPerSession = 5000
	want.DetectionProductPlans = map[string]detection.Plan{"Claude-Code": override}

	saved, err := store.SaveJudgmentSettings(ctx, orgID, want)
	if err != nil {
		t.Fatalf("SaveJudgmentSettings: %v", err)
	}
	if saved.SessionMemory.Summary.IdleTimeoutSeconds != 600 {
		t.Fatalf("idle timeout = %d", saved.SessionMemory.Summary.IdleTimeoutSeconds)
	}
	if saved.DetectionProductPlans["claude-code"].MaxTokensPerSession != 5000 {
		t.Fatalf("产品计划键应归一化: %+v", saved.DetectionProductPlans)
	}
	got, err := store.GetJudgmentSettings(ctx, orgID)
	if err != nil {
		t.Fatalf("GetJudgmentSettings: %v", err)
	}
	if got.ProfileID != want.ProfileID || got.DataPolicy != want.DataPolicy ||
		got.MaxEvents != want.MaxEvents || got.MaxInputTokens != want.MaxInputTokens ||
		got.SessionMemory != want.SessionMemory {
		t.Fatalf("settings roundtrip mismatch:\n got=%+v\nwant=%+v", got.SessionMemory, want.SessionMemory)
	}
	if got.DetectionProductPlans["claude-code"].Mode != "primary" ||
		got.DetectionProductPlans["claude-code"].MaxTokensPerSession != 5000 {
		t.Fatalf("产品级检测计划未完整往返: %+v", got.DetectionProductPlans)
	}
	if planned := got.PlanForProduct(" Claude-Code "); planned.Mode != "primary" {
		t.Fatalf("读取后的产品计划解析失败: %+v", planned)
	}
}

// TestJudgmentSettingsProductPlansDefaultEmpty 验证旧行/新行未设置时返回空 map。
func TestJudgmentSettingsProductPlansDefaultEmpty(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000d2"
	bootstrapOrg(ctx, t, store, orgID, "org-settings-empty", "admin")

	got, err := store.GetJudgmentSettings(ctx, orgID)
	if err != nil {
		t.Fatalf("GetJudgmentSettings: %v", err)
	}
	if got.DetectionProductPlans == nil || len(got.DetectionProductPlans) != 0 {
		t.Fatalf("无覆盖时应为空 map，got %+v", got.DetectionProductPlans)
	}
	if got.PlanForProduct("claude-code") != got.DetectionPlan {
		t.Fatal("无覆盖时产品解析应返回基础计划")
	}
}
