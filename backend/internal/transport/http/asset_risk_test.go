package httptransport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

type fakeAssetRiskStore struct {
	inventory.AssetStore
	orgID string
	ids   []string
	items []inventory.AssetRiskSummary
	err   error
}

func (f *fakeAssetRiskStore) ListAssetRiskSummaries(_ context.Context, orgID string, assetIDs []string) ([]inventory.AssetRiskSummary, error) {
	f.orgID = orgID
	f.ids = append([]string{}, assetIDs...)
	return f.items, f.err
}

type fakeInferredRiskStore struct {
	fakeAssetRiskStore
	orgID   string
	ids     []string
	byAsset map[string][]inventory.AssetRiskSourceSummary
}

func (f *fakeInferredRiskStore) ListInferredAssetRisks(_ context.Context, orgID string, assetIDs []string) (map[string][]inventory.AssetRiskSourceSummary, error) {
	f.orgID = orgID
	f.ids = append([]string{}, assetIDs...)
	return f.byAsset, nil
}

func riskSummaryRequest(t *testing.T, target, role string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	return req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{OrganizationID: "org-1", Role: role},
	}))
}

func decodeRiskSummary(t *testing.T, rec *httptest.ResponseRecorder) inventory.AssetRiskSummaryList {
	t.Helper()
	var body inventory.AssetRiskSummaryList
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应失败: %v: %s", err, rec.Body.String())
	}
	return body
}

func TestParseAssetIDList(t *testing.T) {
	tooMany := make([]string, maxRiskSummaryAssetIDs+1)
	for i := range tooMany {
		// 32-hex is the form Agent-derived asset IDs use and a valid PostgreSQL
		// uuid input without hyphens.
		tooMany[i] = fmt.Sprintf("%032x", i)
	}
	idA := strings.Repeat("a", 32)
	idB := "12345678-1234-1234-1234-1234567890ab"
	for _, tc := range []struct {
		name    string
		raw     string
		want    []string
		wantErr bool
	}{
		{name: "empty", raw: "", wantErr: true},
		{name: "whitespace only", raw: " , , ", wantErr: true},
		{name: "trim and dedupe", raw: " " + idA + ", " + idB + " ," + idA + ",", want: []string{idA, idB}},
		{name: "embedded whitespace rejected", raw: idA + " " + idB, wantErr: true},
		{name: "non-uuid rejected", raw: "asset-0", wantErr: true},
		{name: "malformed hyphens rejected", raw: "1234567-81234-1234-1234-1234567890ab", wantErr: true},
		{name: "too many", raw: strings.Join(tooMany, ","), wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseAssetIDList(tc.raw)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("期望错误，得到 %v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("解析失败: %v", err)
			}
			if strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Fatalf("IDs = %v，期望 %v", got, tc.want)
			}
		})
	}
}

func TestParseRiskSourceList(t *testing.T) {
	got, err := parseRiskSourceList("", false)
	if err != nil {
		t.Fatalf("默认来源解析失败: %v", err)
	}
	if len(got) != len(riskSourceOrder) {
		t.Fatalf("默认来源 = %v，期望全部 %v", got, riskSourceOrder)
	}
	got, err = parseRiskSourceList("runtime_alerts, skill_findings, runtime_alerts", true)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if strings.Join(riskSourceStrings(got), "|") != "runtime_alerts|skill_findings" {
		t.Fatalf("来源 = %v", got)
	}
	if _, err := parseRiskSourceList("not_a_source", true); err == nil {
		t.Fatal("未知来源应返回错误")
	}
}

func riskSourceStrings(sources []inventory.RiskSource) []string {
	out := make([]string, len(sources))
	for i, source := range sources {
		out[i] = string(source)
	}
	return out
}

func TestAssetRiskSummaryFiltersUnauthorizedSources(t *testing.T) {
	store := &fakeAssetRiskStore{items: []inventory.AssetRiskSummary{{
		AssetID:   "11111111-1111-1111-1111-111111111111",
		AssetType: inventory.AssetTypeSkill,
		Name:      "deploy-helper",
		RiskState: inventory.RiskStateAssessed,
		RiskLevel: inventory.RiskLevelHigh,
		Sources: []inventory.AssetRiskSourceSummary{
			{
				Source:          inventory.RiskSourceSkillFindings,
				RiskLevel:       inventory.RiskLevelHigh,
				FindingCount:    2,
				AssessmentState: inventory.AssessmentStateCompleted,
				LinkBasis:       inventory.RiskLinkAssetID,
				Limitations:     []string{},
			},
			{
				Source:          inventory.RiskSourceMCPConfig,
				RiskLevel:       inventory.RiskLevelMedium,
				FindingCount:    1,
				AssessmentState: inventory.AssessmentStateCompleted,
				LinkBasis:       inventory.RiskLinkAssetID,
				Limitations:     []string{},
			},
		},
	}}}
	s := &server{assets: store}
	req := riskSummaryRequest(t, "/api/v1/assets/risk-summary?asset_ids=11111111-1111-1111-1111-111111111111,11111111-1111-1111-1111-111111111111", identity.RoleEndpointAdmin)
	rec := httptest.NewRecorder()
	s.handleAssetRiskSummary(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	body := decodeRiskSummary(t, rec)
	if len(body.Items) != 1 {
		t.Fatalf("items = %+v", body.Items)
	}
	item := body.Items[0]
	if len(item.Sources) != 2 {
		t.Fatalf("sources = %+v", item.Sources)
	}
	if strings.Join(riskSourceStrings(item.UnauthorizedSources), "|") != "runtime_alerts|sensitive_events" {
		t.Fatalf("资产无权来源 = %v", item.UnauthorizedSources)
	}
	if strings.Join(riskSourceStrings(body.UnauthorizedSources), "|") != "runtime_alerts|sensitive_events" {
		t.Fatalf("顶层无权来源 = %v", body.UnauthorizedSources)
	}
	if item.RiskState != inventory.RiskStateAssessed || item.RiskLevel != inventory.RiskLevelHigh {
		t.Fatalf("风险状态 = %s/%s", item.RiskState, item.RiskLevel)
	}
	if body.Summary.AssetsWithRisk != 1 || body.Summary.BySeverity.High != 1 {
		t.Fatalf("汇总 = %+v", body.Summary)
	}
	if store.orgID != "org-1" || len(store.ids) != 1 || store.ids[0] != "11111111-1111-1111-1111-111111111111" {
		t.Fatalf("store 参数 = %q/%v", store.orgID, store.ids)
	}
}

func TestAssetRiskSummaryNotAuthorizedWhenNoSourceAllowed(t *testing.T) {
	store := &fakeAssetRiskStore{items: []inventory.AssetRiskSummary{{
		AssetID:   "11111111-1111-1111-1111-111111111111",
		AssetType: inventory.AssetTypeSkill,
		Sources: []inventory.AssetRiskSourceSummary{{
			Source:          inventory.RiskSourceSkillFindings,
			RiskLevel:       inventory.RiskLevelCritical,
			AssessmentState: inventory.AssessmentStateCompleted,
			LinkBasis:       inventory.RiskLinkAssetID,
			Limitations:     []string{},
		}},
	}}}
	s := &server{assets: store}
	req := riskSummaryRequest(t,
		"/api/v1/assets/risk-summary?asset_ids=11111111-1111-1111-1111-111111111111&sources=skill_findings,runtime_alerts",
		"guest")
	rec := httptest.NewRecorder()
	s.handleAssetRiskSummary(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	body := decodeRiskSummary(t, rec)
	item := body.Items[0]
	if item.RiskState != inventory.RiskStateNotAuthorized || item.RiskLevel != inventory.RiskLevelUnknown {
		t.Fatalf("风险状态 = %s/%s，期望 not_authorized/unknown", item.RiskState, item.RiskLevel)
	}
	if len(item.Sources) != 0 {
		t.Fatalf("无权来源不得返回: %+v", item.Sources)
	}
	if strings.Join(riskSourceStrings(item.UnauthorizedSources), "|") != "skill_findings|runtime_alerts" {
		t.Fatalf("资产无权来源 = %v", item.UnauthorizedSources)
	}
	if body.Summary.AssetsWithRisk != 0 || body.Summary.AssetsUnknown != 0 || body.Summary.AssetsNotAssessed != 0 {
		t.Fatalf("not_authorized 不应计入其他状态: %+v", body.Summary)
	}
}

func TestAssetRiskSummaryRuntimeUnavailableIsUnknown(t *testing.T) {
	store := &fakeAssetRiskStore{items: []inventory.AssetRiskSummary{{
		AssetID:   "11111111-1111-1111-1111-111111111111",
		AssetType: inventory.AssetTypeAgent,
	}}}
	s := &server{assets: store}
	req := riskSummaryRequest(t,
		"/api/v1/assets/risk-summary?asset_ids=11111111-1111-1111-1111-111111111111&sources=runtime_alerts",
		identity.RoleViewer)
	rec := httptest.NewRecorder()
	s.handleAssetRiskSummary(rec, req)

	body := decodeRiskSummary(t, rec)
	item := body.Items[0]
	if len(item.Sources) != 1 {
		t.Fatalf("sources = %+v", item.Sources)
	}
	source := item.Sources[0]
	if source.Source != inventory.RiskSourceRuntimeAlerts || source.RiskLevel != inventory.RiskLevelUnknown {
		t.Fatalf("来源 = %+v", source)
	}
	if !hasRiskLimitation(source, runtimeSourceUnavailable) {
		t.Fatalf("缺少 %s: %+v", runtimeSourceUnavailable, source.Limitations)
	}
	if item.RiskState != inventory.RiskStateUnknown {
		t.Fatalf("risk_state = %s，不得写成 none/not_assessed", item.RiskState)
	}
}

func TestAssetRiskSummaryMergesInferredSourcesAndTakesMaxLevel(t *testing.T) {
	store := &fakeInferredRiskStore{
		fakeAssetRiskStore: fakeAssetRiskStore{items: []inventory.AssetRiskSummary{{
			AssetID:   "11111111-1111-1111-1111-111111111111",
			AssetType: inventory.AssetTypeSkill,
			Sources: []inventory.AssetRiskSourceSummary{{
				Source:          inventory.RiskSourceSkillFindings,
				RiskLevel:       inventory.RiskLevelMedium,
				FindingCount:    1,
				AssessmentState: inventory.AssessmentStateCompleted,
				LinkBasis:       inventory.RiskLinkAssetID,
				Limitations:     []string{},
			}},
		}}},
		byAsset: map[string][]inventory.AssetRiskSourceSummary{
			"11111111-1111-1111-1111-111111111111": {
				{
					Source:          inventory.RiskSourceRuntimeAlerts,
					RiskLevel:       inventory.RiskLevelCritical,
					AlertCount:      3,
					AssessmentState: inventory.AssessmentStateCompleted,
					LinkBasis:       inventory.RiskLinkSkillNameEndpoint,
					Inferred:        true,
					Limitations:     []string{},
				},
				{
					Source:          inventory.RiskSourceSensitive,
					RiskLevel:       inventory.RiskLevelCritical,
					AssessmentState: inventory.AssessmentStateCompleted,
					LinkBasis:       inventory.RiskLinkSkillNameEndpoint,
					Inferred:        true,
					Limitations:     []string{},
				},
			},
		},
	}
	s := &server{assets: store}
	req := riskSummaryRequest(t,
		"/api/v1/assets/risk-summary?asset_ids=11111111-1111-1111-1111-111111111111&sources=skill_findings,runtime_alerts",
		identity.RoleViewer)
	rec := httptest.NewRecorder()
	s.handleAssetRiskSummary(rec, req)

	body := decodeRiskSummary(t, rec)
	item := body.Items[0]
	if len(item.Sources) != 2 {
		t.Fatalf("sources = %+v，未请求的 sensitive_events 不应出现", item.Sources)
	}
	if item.Sources[1].Source != inventory.RiskSourceRuntimeAlerts {
		t.Fatalf("未合并推断来源: %+v", item.Sources)
	}
	if item.RiskState != inventory.RiskStateAssessed || item.RiskLevel != inventory.RiskLevelCritical {
		t.Fatalf("风险状态 = %s/%s，期望取最高等级 critical", item.RiskState, item.RiskLevel)
	}
	if store.orgID != "org-1" {
		t.Fatalf("推断来源组织 = %q", store.orgID)
	}
}

func TestFinalizeAssetRiskState(t *testing.T) {
	concluded := func(level inventory.RiskLevel, state inventory.AssessmentState, limitations ...string) inventory.AssetRiskSourceSummary {
		return inventory.AssetRiskSourceSummary{
			Source:          inventory.RiskSourceSkillFindings,
			RiskLevel:       level,
			AssessmentState: state,
			Limitations:     limitations,
		}
	}
	for _, tc := range []struct {
		name    string
		sources []inventory.AssetRiskSourceSummary
		state   inventory.RiskState
		level   inventory.RiskLevel
	}{
		{
			name:    "not run is not assessed",
			sources: []inventory.AssetRiskSourceSummary{concluded(inventory.RiskLevelUnknown, inventory.AssessmentStateNotRun)},
			state:   inventory.RiskStateNotAssessed,
			level:   inventory.RiskLevelUnknown,
		},
		{
			name:    "completed with no findings is none",
			sources: []inventory.AssetRiskSourceSummary{concluded(inventory.RiskLevelNone, inventory.AssessmentStateCompleted)},
			state:   inventory.RiskStateAssessed,
			level:   inventory.RiskLevelNone,
		},
		{
			name:    "failed check is unknown, never none",
			sources: []inventory.AssetRiskSourceSummary{concluded(inventory.RiskLevelUnknown, inventory.AssessmentStateFailed)},
			state:   inventory.RiskStateUnknown,
			level:   inventory.RiskLevelUnknown,
		},
		{
			name:    "unavailable runtime source is unknown",
			sources: []inventory.AssetRiskSourceSummary{concluded(inventory.RiskLevelUnknown, inventory.AssessmentStateUnknown, runtimeSourceUnavailable)},
			state:   inventory.RiskStateUnknown,
			level:   inventory.RiskLevelUnknown,
		},
		{
			name: "max level wins without adding counts",
			sources: []inventory.AssetRiskSourceSummary{
				concluded(inventory.RiskLevelLow, inventory.AssessmentStateCompleted),
				concluded(inventory.RiskLevelHigh, inventory.AssessmentStateCompleted),
			},
			state: inventory.RiskStateAssessed,
			level: inventory.RiskLevelHigh,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := inventory.AssetRiskSummary{Sources: tc.sources}
			finalizeAssetRisk(&item, []inventory.RiskSource{inventory.RiskSourceSkillFindings})
			if item.RiskState != tc.state || item.RiskLevel != tc.level {
				t.Fatalf("状态 = %s/%s，期望 %s/%s", item.RiskState, item.RiskLevel, tc.state, tc.level)
			}
		})
	}
}

func TestAssetRiskSummaryRejectsBadQuery(t *testing.T) {
	s := &server{assets: &fakeAssetRiskStore{}}
	for _, target := range []string{
		"/api/v1/assets/risk-summary",
		"/api/v1/assets/risk-summary?asset_ids=",
		"/api/v1/assets/risk-summary?asset_ids=a&sources=bogus",
	} {
		req := riskSummaryRequest(t, target, identity.RoleViewer)
		rec := httptest.NewRecorder()
		s.handleAssetRiskSummary(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s 应返回 400，实际 %d: %s", target, rec.Code, rec.Body.String())
		}
	}
}
