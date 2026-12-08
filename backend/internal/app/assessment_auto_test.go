package app

import (
	"io"
	"log/slog"
	"reflect"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/config"
	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/sandbox"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestSkillAssessmentDefaultsMapConfig(t *testing.T) {
	cfg := config.Config{AssessmentAuto: config.AssessmentAutoConfig{
		Enabled: true,
		Sandbox: config.AssessmentSandboxConfig{
			Enabled: true, Trigger: "risk_findings", MinSeverity: "high",
		},
	}}
	got := skillAssessmentDefaults(cfg)
	want := assessment.SkillAssessmentSettings{
		AutoEnabled: true, SandboxEnabled: true,
		SandboxTrigger: "risk_findings", SandboxMinSeverity: assessment.SeverityHigh,
		Source: "yaml",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("settings=%+v want %+v", got, want)
	}
}

func TestBuildAssessmentAutoWiringBindsModelAndSandboxRevision(t *testing.T) {
	manager, err := modelprovider.NewManager("", modelprovider.Config{
		Revision: "models-007",
		Providers: []modelprovider.Provider{{
			ID: "shared", Protocol: "openai_compatible",
			BaseURL: "https://models.example.com/v1", SecretFile: "secrets/model-key", Secret: "test-key",
		}},
		Profiles: []modelprovider.Profile{{
			ID: "review", Provider: "shared", Model: "review-model",
			TimeoutSeconds: 30, MaxOutputTokens: 256, MaxConcurrency: 1,
			DailyTokenBudget: 150000,
		}},
		DefaultProfile: "review",
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	cfg := config.Config{
		AssessmentAuto: config.AssessmentAutoConfig{Detectors: []string{"static", "ai"}},
		Sandbox:        config.SandboxRuntimeConfig{EvalRevision: "3"},
	}

	wiring := buildAssessmentAutoWiring(cfg, manager, testLogger())
	if !wiring.Policy.Has("static") || !wiring.Policy.Has("ai") {
		t.Fatalf("detectors=%v", wiring.Policy.Detectors)
	}
	if !wiring.Policy.ModelAvailable() {
		t.Fatalf("模型可用时策略必须绑定模型: %+v", wiring.Policy)
	}
	if wiring.Policy.ModelProfile != "review" {
		t.Fatalf("model_profile=%q", wiring.Policy.ModelProfile)
	}
	if wiring.Policy.ModelRevision != "models-007" || wiring.Policy.ModelDigest == "" {
		t.Fatalf("model binding=%+v", wiring.Policy)
	}
	if wiring.DailyTokenBudget != 150000 {
		t.Fatalf("daily budget=%d", wiring.DailyTokenBudget)
	}
	if wiring.RequestConfig.SandboxPolicyRevision != sandbox.PolicyRevision("3") {
		t.Fatalf("sandbox revision=%q", wiring.RequestConfig.SandboxPolicyRevision)
	}
}

func TestBuildAssessmentAutoWiringWithoutModelSkipsAI(t *testing.T) {
	manager, err := modelprovider.NewManager("", modelprovider.Config{})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	cfg := config.Config{AssessmentAuto: config.AssessmentAutoConfig{Detectors: []string{"ai"}}}

	wiring := buildAssessmentAutoWiring(cfg, manager, testLogger())
	if wiring.Policy.ModelAvailable() {
		t.Fatalf("模型不可用时不能报告可用: %+v", wiring.Policy)
	}
	if wiring.Policy.ModelDigest != "" || wiring.Policy.ModelProfile != "" {
		t.Fatalf("模型不可用时应保留空模型字段: %+v", wiring.Policy)
	}
	// 不得静默回退静态检测：检测器集合保持部署配置。
	if !reflect.DeepEqual(wiring.Policy.Detectors, []string{"ai"}) {
		t.Fatalf("detectors=%v", wiring.Policy.Detectors)
	}
	if wiring.DailyTokenBudget != 0 {
		t.Fatalf("daily budget=%d", wiring.DailyTokenBudget)
	}
	// 未配置 eval_revision 时按默认 "1" 计算沙箱策略修订。
	if wiring.RequestConfig.SandboxPolicyRevision != sandbox.PolicyRevision("1") {
		t.Fatalf("sandbox revision=%q", wiring.RequestConfig.SandboxPolicyRevision)
	}
}
