package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

type fakeJudgmentSettingsStore struct {
	item judgment.Settings
}

func (f *fakeJudgmentSettingsStore) GetJudgmentSettings(context.Context, string) (judgment.Settings, error) {
	return f.item, nil
}

func (f *fakeJudgmentSettingsStore) SaveJudgmentSettings(_ context.Context, _ string, item judgment.Settings) (judgment.Settings, error) {
	f.item = item
	return item, nil
}

// fakeSettingsRuntime embeds the runtime.Store interface so it satisfies the
// server field while only the judgment settings methods are callable; any
// other method panics and no test may reach it.
type fakeSettingsRuntime struct {
	runtime.Store
	store *fakeJudgmentSettingsStore
}

func (f *fakeSettingsRuntime) GetJudgmentSettings(ctx context.Context, orgID string) (judgment.Settings, error) {
	return f.store.GetJudgmentSettings(ctx, orgID)
}

func (f *fakeSettingsRuntime) SaveJudgmentSettings(ctx context.Context, orgID string, item judgment.Settings) (judgment.Settings, error) {
	return f.store.SaveJudgmentSettings(ctx, orgID, item)
}

func settingsRequest(method, body string) *http.Request {
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, "/api/v1/runtime/judgment-settings", reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	return req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
		ID: "admin-principal", OrganizationID: "org-1", Role: identity.RolePlatformAdmin,
	}}))
}

func TestGetJudgmentSettingsSerializesEmptyProductPlans(t *testing.T) {
	store := &fakeJudgmentSettingsStore{item: judgment.DefaultSettings()}
	store.item.DetectionProductPlans = nil
	srv := &server{runtime: &fakeSettingsRuntime{store: store}}
	rec := httptest.NewRecorder()
	srv.handleGetJudgmentSettings(rec, settingsRequest(http.MethodGet, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		DetectionProductPlans map[string]detection.Plan `json:"detection_product_plans"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if body.DetectionProductPlans == nil || len(body.DetectionProductPlans) != 0 {
		t.Fatalf("detection_product_plans 应为空对象: %s", rec.Body.String())
	}
}

func TestSaveJudgmentSettingsNormalizesProductPlanKeys(t *testing.T) {
	store := &fakeJudgmentSettingsStore{item: judgment.DefaultSettings()}
	srv := &server{runtime: &fakeSettingsRuntime{store: store}}
	override := detection.DefaultPlan()
	override.Mode = "primary"
	override.MaxTokensPerSession = 5000
	rawPlans, _ := json.Marshal(map[string]detection.Plan{"  Claude-Code ": override})
	body := `{"detection_product_plans":` + string(rawPlans) + `}`
	rec := httptest.NewRecorder()
	srv.handleSaveJudgmentSettings(rec, settingsRequest(http.MethodPut, body))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	saved, ok := store.item.DetectionProductPlans["claude-code"]
	if !ok {
		t.Fatalf("产品键未归一化为 claude-code: %+v", store.item.DetectionProductPlans)
	}
	if saved.Mode != "primary" || saved.MaxTokensPerSession != 5000 {
		t.Fatalf("产品覆盖未原样保存: %+v", saved)
	}
	if store.item.DetectionPlan.Mode == "" {
		t.Fatal("基础计划不应被产品覆盖替换")
	}
}

func TestSaveJudgmentSettingsRejectsInvalidProductPlans(t *testing.T) {
	valid := `{"mode":"shadow","fast_enabled":true,"deep_enabled":true,"risk_gating":true,` +
		`"max_findings":8,"fast_max_facts":24,"deep_max_facts":80,"min_confidence":0.55,` +
		`"semantic_taint":true,"counterfactual":true,"counterfactual_max_flows":2,` +
		`"embedding_profile":"","metadata_critic":false,"behavior_baseline":true,` +
		`"benign_confidence":0.7,"max_model_calls_per_turn":1,"max_tokens_per_session":240000,` +
		`"sampling_percent":100}`
	cases := []struct {
		name string
		body string
	}{
		{name: "empty key", body: `{"detection_product_plans":{"  ": ` + valid + `}}`},
		{name: "overlong key", body: `{"detection_product_plans":{"` + strings.Repeat("a", 65) + `": ` + valid + `}}`},
		{name: "missing mode", body: `{"detection_product_plans":{"codex":{"fast_max_facts":10}}}`},
		{name: "out of range", body: `{"detection_product_plans":{"codex":{"mode":"shadow","sampling_percent":101}}}`},
		{name: "duplicate after normalization", body: `{"detection_product_plans":{"Claude-Code": ` + valid + `, "claude-code": ` + valid + `}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeJudgmentSettingsStore{item: judgment.DefaultSettings()}
			srv := &server{runtime: &fakeSettingsRuntime{store: store}}
			rec := httptest.NewRecorder()
			srv.handleSaveJudgmentSettings(rec, settingsRequest(http.MethodPut, tc.body))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s，期望 400", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestDetectionPlanInRangeMirrorsPlanBounds(t *testing.T) {
	plan := detection.DefaultPlan()
	if !detectionPlanInRange(plan) {
		t.Fatal("默认计划应通过范围校验")
	}
	plan.Mode = ""
	if detectionPlanInRange(plan) {
		t.Fatal("缺少 mode 的产品计划必须被拒绝")
	}
	plan = detection.DefaultPlan()
	plan.MaxTokensPerSession = 999
	if detectionPlanInRange(plan) {
		t.Fatal("会话预算低于下限必须被拒绝")
	}
}
