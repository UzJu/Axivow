package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
)

type fakeDetectionRolloutStore struct {
	runtime.Store
	rollouts       []detection.Rollout
	upserted       []detection.Rollout
	upsertErr      error
	listErr        error
	qualityGroups  []postgres.DetectionQualityGroup
	qualityQueries []postgres.DetectionQualityQuery
	qualityReport  detection.QualityReport
}

func (f *fakeDetectionRolloutStore) ListDetectionRollouts(_ context.Context, orgID, experimentID string) ([]detection.Rollout, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	out := []detection.Rollout{}
	for _, item := range f.rollouts {
		if experimentID != "" && item.ExperimentID != experimentID {
			continue
		}
		out = append(out, item)
	}
	return out, nil
}

func (f *fakeDetectionRolloutStore) UpsertDetectionRollout(_ context.Context, orgID string, rollout detection.Rollout) (detection.Rollout, error) {
	if f.upsertErr != nil {
		return detection.Rollout{}, f.upsertErr
	}
	rollout.ID = "rollout-1"
	rollout.OrganizationID = orgID
	f.upserted = append(f.upserted, rollout)
	return rollout, nil
}

func (f *fakeDetectionRolloutStore) DetectionQualityByArm(_ context.Context, orgID string, query postgres.DetectionQualityQuery) ([]postgres.DetectionQualityGroup, error) {
	f.qualityQueries = append(f.qualityQueries, query)
	out := []postgres.DetectionQualityGroup{}
	for _, group := range f.qualityGroups {
		if query.ExperimentID != "" && group.ExperimentID != query.ExperimentID {
			continue
		}
		if query.Arm != "" && group.Arm != query.Arm {
			continue
		}
		if query.AgentProduct != "" && group.AgentProduct != query.AgentProduct {
			continue
		}
		out = append(out, group)
	}
	return out, nil
}

func (f *fakeDetectionRolloutStore) DetectionQuality(_ context.Context, orgID string, since time.Time) (detection.QualityReport, error) {
	return f.qualityReport, nil
}

type fakeRolloutInventory struct {
	inventory.Store
	endpoints map[string]inventory.Endpoint
	groups    map[string]inventory.EndpointGroup
}

func (f *fakeRolloutInventory) GetEndpoint(_ context.Context, orgID, endpointID string) (inventory.Endpoint, error) {
	if endpoint, ok := f.endpoints[endpointID]; ok && endpoint.OrganizationID == orgID {
		return endpoint, nil
	}
	return inventory.Endpoint{}, inventory.ErrNotFound
}

func (f *fakeRolloutInventory) GetEndpointGroup(_ context.Context, orgID, groupID string) (inventory.EndpointGroup, error) {
	if group, ok := f.groups[groupID]; ok && group.OrganizationID == orgID {
		return group, nil
	}
	return inventory.EndpointGroup{}, inventory.ErrNotFound
}

func (f *fakeRolloutInventory) ListEndpoints(_ context.Context, orgID, cursor string, limit int, filter inventory.EndpointFilter) ([]inventory.Endpoint, string, error) {
	out := []inventory.Endpoint{}
	for _, endpoint := range f.endpoints {
		if endpoint.OrganizationID != orgID {
			continue
		}
		if filter.GroupID != "" {
			if endpoint.GroupID == nil || *endpoint.GroupID != filter.GroupID {
				continue
			}
		}
		out = append(out, endpoint)
	}
	return out, "", nil
}

const rolloutTestOrg = "org-1"

func rolloutTestPrincipal(req *http.Request, role string) *http.Request {
	return req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
		ID: "user-1", OrganizationID: rolloutTestOrg, Role: role,
	}}))
}

func sampleRollouts() []detection.Rollout {
	return []detection.Rollout{
		{
			ID: "r1", ExperimentID: "exp-a", ScopeKind: detection.ScopeOrganization,
			Arm: detection.ArmControlNoAlert, AlertProjection: detection.AlertProjectionOff, Enabled: true,
		},
		{
			ID: "r2", ExperimentID: "exp-a", ScopeKind: detection.ScopeAgentProduct, ScopeValue: "claude-code",
			Arm: detection.ArmShadow, AlertProjection: detection.AlertProjectionCountOnly, Enabled: true,
		},
		{
			ID: "r3", ExperimentID: "exp-b", ScopeKind: detection.ScopeOrganization,
			Arm: detection.ArmPrimary, AlertProjection: detection.AlertProjectionOn, Enabled: false,
		},
	}
}

func TestListDetectionRolloutsFiltersAndPaginates(t *testing.T) {
	store := &fakeDetectionRolloutStore{rollouts: sampleRollouts()}
	srv := &server{runtime: store}
	req := httptest.NewRequest(http.MethodGet,
		"/api/v1/runtime/detection-rollouts?experiment_id=exp-a&arm=shadow&enabled=true&limit=1", nil)
	req = rolloutTestPrincipal(req, identity.RoleViewer)
	rec := httptest.NewRecorder()
	srv.handleListDetectionRollouts(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Items []detection.Rollout `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if len(body.Items) != 1 || body.Items[0].ID != "r2" {
		t.Fatalf("过滤结果错误: %+v", body.Items)
	}
}

func TestListDetectionRolloutsRejectsInvalidArm(t *testing.T) {
	srv := &server{runtime: &fakeDetectionRolloutStore{}}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/runtime/detection-rollouts?arm=bogus", nil)
	req = rolloutTestPrincipal(req, identity.RoleViewer)
	rec := httptest.NewRecorder()
	srv.handleListDetectionRollouts(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s，期望 400", rec.Code, rec.Body.String())
	}
}

func TestCreateDetectionRolloutRecordsCreatorAndNormalizesScope(t *testing.T) {
	store := &fakeDetectionRolloutStore{}
	srv := &server{runtime: store}
	body := `{"experiment_id":"exp-1","scope_kind":"organization","scope_value":"ignored",` +
		`"arm":"shadow","alert_projection":"count_only","enabled":true}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/runtime/detection-rollouts", strings.NewReader(body))
	req = rolloutTestPrincipal(req, identity.RolePlatformAdmin)
	rec := httptest.NewRecorder()
	srv.handleCreateDetectionRollout(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(store.upserted) != 1 {
		t.Fatalf("upsert 次数=%d", len(store.upserted))
	}
	saved := store.upserted[0]
	if saved.CreatedBy != "user-1" {
		t.Fatalf("created_by=%q，期望 user-1", saved.CreatedBy)
	}
	if saved.ScopeValue != "" {
		t.Fatalf("organization scope_value 应规范化空串: %q", saved.ScopeValue)
	}
	if saved.ExperimentID != "exp-1" || saved.Arm != detection.ArmShadow {
		t.Fatalf("保存内容错误: %+v", saved)
	}
}

func TestCreateDetectionRolloutBucketRangeDefaultsAndPersists(t *testing.T) {
	cases := []struct {
		name      string
		extra     string
		wantStart int
		wantEnd   int
	}{
		{"default full range", ``, 0, 99},
		{"explicit range", `,"bucket_start":25,"bucket_end":49`, 25, 49},
		{"start only", `,"bucket_start":70`, 70, 99},
		{"end only", `,"bucket_end":24`, 0, 24},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeDetectionRolloutStore{}
			srv := &server{runtime: store}
			body := `{"experiment_id":"exp-1","scope_kind":"organization","arm":"shadow",` +
				`"alert_projection":"count_only","enabled":true` + tc.extra + `}`
			req := httptest.NewRequest(http.MethodPost, "/api/v1/runtime/detection-rollouts", strings.NewReader(body))
			req = rolloutTestPrincipal(req, identity.RolePlatformAdmin)
			rec := httptest.NewRecorder()
			srv.handleCreateDetectionRollout(rec, req)
			if rec.Code != http.StatusCreated {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if len(store.upserted) != 1 {
				t.Fatalf("upsert 次数=%d", len(store.upserted))
			}
			saved := store.upserted[0]
			if saved.BucketStart != tc.wantStart || saved.BucketEnd != tc.wantEnd {
				t.Fatalf("bucket range = [%d,%d]，期望 [%d,%d]",
					saved.BucketStart, saved.BucketEnd, tc.wantStart, tc.wantEnd)
			}
		})
	}
}

func TestCreateDetectionRolloutMapsBucketOverlapToConflict(t *testing.T) {
	store := &fakeDetectionRolloutStore{upsertErr: detection.ErrRolloutBucketOverlap}
	srv := &server{runtime: store}
	body := `{"experiment_id":"exp-1","scope_kind":"organization","arm":"shadow",` +
		`"alert_projection":"count_only","bucket_start":0,"bucket_end":49}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/runtime/detection-rollouts", strings.NewReader(body))
	req = rolloutTestPrincipal(req, identity.RolePlatformAdmin)
	rec := httptest.NewRecorder()
	srv.handleCreateDetectionRollout(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s，期望 409", rec.Code, rec.Body.String())
	}
	var bodyResp struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &bodyResp); err != nil {
		t.Fatalf("解析错误响应: %v", err)
	}
	if bodyResp.Code != "rollout_bucket_overlap" {
		t.Fatalf("error code = %q，期望 rollout_bucket_overlap", bodyResp.Code)
	}
}

func TestCreateDetectionRolloutRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"missing experiment", `{"scope_kind":"organization","arm":"shadow","alert_projection":"off"}`},
		{"invalid scope kind", `{"experiment_id":"exp","scope_kind":"galaxy","arm":"shadow","alert_projection":"off"}`},
		{"missing scope value", `{"experiment_id":"exp","scope_kind":"agent_product","arm":"shadow","alert_projection":"off"}`},
		{"invalid arm", `{"experiment_id":"exp","scope_kind":"organization","arm":"bogus","alert_projection":"off"}`},
		{"missing projection", `{"experiment_id":"exp","scope_kind":"organization","arm":"shadow"}`},
		{"percentage out of range", `{"experiment_id":"exp","scope_kind":"organization","arm":"canary","percentage":101,"alert_projection":"on"}`},
		{"percentage on non-canary", `{"experiment_id":"exp","scope_kind":"organization","arm":"primary","percentage":50,"alert_projection":"on"}`},
		{"invalid window", `{"experiment_id":"exp","scope_kind":"organization","arm":"shadow","alert_projection":"off",` +
			`"effective_from":"2026-11-05T10:00:00Z","effective_to":"2026-11-05T09:00:00Z"}`},
		{"invalid session bucket", `{"experiment_id":"exp","scope_kind":"session_bucket","scope_value":"100","arm":"shadow","alert_projection":"off"}`},
		{"bucket start out of range", `{"experiment_id":"exp","scope_kind":"organization","arm":"shadow","alert_projection":"off","bucket_start":100}`},
		{"bucket end out of range", `{"experiment_id":"exp","scope_kind":"organization","arm":"shadow","alert_projection":"off","bucket_end":-1}`},
		{"bucket start after end", `{"experiment_id":"exp","scope_kind":"organization","arm":"shadow","alert_projection":"off","bucket_start":60,"bucket_end":40}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := &server{runtime: &fakeDetectionRolloutStore{}}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/runtime/detection-rollouts", strings.NewReader(tc.body))
			req = rolloutTestPrincipal(req, identity.RolePlatformAdmin)
			rec := httptest.NewRecorder()
			srv.handleCreateDetectionRollout(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s，期望 400", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestCreateDetectionRolloutRejectsEndedWindow(t *testing.T) {
	srv := &server{runtime: &fakeDetectionRolloutStore{}}
	body := `{"experiment_id":"exp","scope_kind":"organization","arm":"shadow","alert_projection":"off",` +
		`"effective_from":"2026-11-01T00:00:00Z","effective_to":"2026-11-02T00:00:00Z"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/runtime/detection-rollouts", strings.NewReader(body))
	req = rolloutTestPrincipal(req, identity.RolePlatformAdmin)
	rec := httptest.NewRecorder()
	srv.handleCreateDetectionRollout(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s，期望 409", rec.Code, rec.Body.String())
	}
}

func TestCreateDetectionRolloutScopeOutsideOrganizationIs404(t *testing.T) {
	inventoryStore := &fakeRolloutInventory{endpoints: map[string]inventory.Endpoint{
		"other-org-endpoint": {ID: "other-org-endpoint", OrganizationID: "org-other"},
	}}
	srv := &server{runtime: &fakeDetectionRolloutStore{}, inventory: inventoryStore}
	body := `{"experiment_id":"exp","scope_kind":"endpoint","scope_value":"other-org-endpoint",` +
		`"arm":"shadow","alert_projection":"off"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/runtime/detection-rollouts", strings.NewReader(body))
	req = rolloutTestPrincipal(req, identity.RolePlatformAdmin)
	rec := httptest.NewRecorder()
	srv.handleCreateDetectionRollout(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s，期望 404", rec.Code, rec.Body.String())
	}
}

func TestCreateDetectionRolloutRequiresDraftPermission(t *testing.T) {
	srv := &server{runtime: &fakeDetectionRolloutStore{}}
	handler := srv.requirePermission(identity.PermPoliciesDraft,
		http.HandlerFunc(srv.handleCreateDetectionRollout))
	body := `{"experiment_id":"exp","scope_kind":"organization","arm":"shadow","alert_projection":"off"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/runtime/detection-rollouts", strings.NewReader(body))
	req = rolloutTestPrincipal(req, identity.RoleViewer)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s，期望 403", rec.Code, rec.Body.String())
	}
}

func TestDetectionQualityByArmFiltersAndReportsControlZeroAlerts(t *testing.T) {
	store := &fakeDetectionRolloutStore{qualityGroups: []postgres.DetectionQualityGroup{
		{
			ExperimentID: "exp-1", Arm: "control_no_alert", AgentProduct: "claude-code",
			Findings: 4, Positive: 2, Confirmed: 1, FalsePositive: 1, NeedsReview: 2,
			Insufficient: 1, Open: 1, Alerts: 0,
		},
		{
			ExperimentID: "exp-1", Arm: "primary", AgentProduct: "claude-code",
			Findings: 2, Positive: 2, Confirmed: 1, FalsePositive: 0, Alerts: 2,
		},
	}}
	srv := &server{runtime: store}
	req := httptest.NewRequest(http.MethodGet,
		"/api/v1/runtime/detection-quality?arm=control_no_alert&experiment=exp-1&product=claude-code", nil)
	req = rolloutTestPrincipal(req, identity.RoleViewer)
	rec := httptest.NewRecorder()
	srv.handleDetectionQualityByArm(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(store.qualityQueries) != 1 {
		t.Fatalf("quality 查询次数=%d", len(store.qualityQueries))
	}
	query := store.qualityQueries[0]
	if query.Arm != "control_no_alert" || query.ExperimentID != "exp-1" || query.AgentProduct != "claude-code" {
		t.Fatalf("过滤条件未传递: %+v", query)
	}
	var body detectionQualityResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if body.Total != 4 || body.Alerts != 0 {
		t.Fatalf("控制组必须可核对为零告警: %+v", body)
	}
	if len(body.Groups) != 1 || body.Groups[0].Alerts != 0 {
		t.Fatalf("groups=%+v", body.Groups)
	}
	group := body.Groups[0]
	if group.Precision == nil || *group.Precision != 0.5 {
		t.Fatalf("precision 期望 0.5: %+v", group.Precision)
	}
	if group.Coverage == nil || *group.Coverage != 0.75 {
		t.Fatalf("coverage 期望 0.75: %+v", group.Coverage)
	}
	if group.Recall != nil || group.FalsePositiveRate != nil {
		t.Fatalf("缺少标注数据时 recall/fpr 必须为 null: %+v", group)
	}
	if len(group.MetricGaps) == 0 {
		t.Fatalf("必须说明缺失指标的原因: %+v", group)
	}
}

func TestDetectionQualityByArmRejectsInvalidArm(t *testing.T) {
	srv := &server{runtime: &fakeDetectionRolloutStore{}}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/runtime/detection-quality?arm=bogus", nil)
	req = rolloutTestPrincipal(req, identity.RoleViewer)
	rec := httptest.NewRecorder()
	srv.handleDetectionQualityByArm(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s，期望 400", rec.Code, rec.Body.String())
	}
}

func TestDetectionQualityUnfilteredIncludesLegacyReport(t *testing.T) {
	store := &fakeDetectionRolloutStore{
		qualityReport: detection.QualityReport{
			Total: 3, Positive: 2,
			ByFamily: []detection.QualityBucket{{Family: "prompt_injection", Count: 3}},
		},
	}
	srv := &server{runtime: store}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/runtime/detection-quality", nil)
	req = rolloutTestPrincipal(req, identity.RoleViewer)
	rec := httptest.NewRecorder()
	srv.handleDetectionQualityByArm(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body detectionQualityResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if len(body.ByFamily) != 1 || body.ByFamily[0].Family != "prompt_injection" {
		t.Fatalf("未返回 legacy by_family: %+v", body.ByFamily)
	}
}

// canaryInventory returns an org-scoped endpoint reporting one product
// capability. Only the state/actions differ per case, so the tests assert the
// evidence gate rather than product-specific adapter code.
func canaryInventory(product, state string, actions []string) *fakeRolloutInventory {
	return &fakeRolloutInventory{endpoints: map[string]inventory.Endpoint{
		"ep-1": {
			ID: "ep-1", OrganizationID: rolloutTestOrg,
			Capabilities: []inventory.Capability{{
				AgentProduct: product, Capability: "hook:sync:PreToolUse",
				State: state, Actions: actions, Surface: "cli",
			}},
		},
	}}
}

func createCanaryRequest(body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/runtime/detection-rollouts", strings.NewReader(body))
	return rolloutTestPrincipal(req, identity.RolePlatformAdmin)
}

// TestCreateCanaryRolloutRejectsUnverifiedProduct pins the 409 gate: a product
// with only pending_review/static_only evidence may not enter canary.
func TestCreateCanaryRolloutRejectsUnverifiedProduct(t *testing.T) {
	cases := []struct {
		name  string
		body  string
		state string
	}{
		{
			name:  "agent product pending_review",
			body:  `{"experiment_id":"exp","scope_kind":"agent_product","scope_value":"openclaw","arm":"canary","percentage":10,"alert_projection":"on"}`,
			state: "pending_review",
		},
		{
			name:  "agent product static_only",
			body:  `{"experiment_id":"exp","scope_kind":"agent_product","scope_value":"cursor","arm":"canary","percentage":10,"alert_projection":"on"}`,
			state: "static_only",
		},
		{
			name:  "organization has no verified block",
			body:  `{"experiment_id":"exp","scope_kind":"organization","arm":"canary","percentage":10,"alert_projection":"on"}`,
			state: "pending_review",
		},
		{
			name:  "endpoint has no verified block",
			body:  `{"experiment_id":"exp","scope_kind":"endpoint","scope_value":"ep-1","arm":"canary","percentage":10,"alert_projection":"on"}`,
			state: "unsupported",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			product := "openclaw"
			if strings.Contains(tc.body, `"cursor"`) {
				product = "cursor"
			}
			if tc.state == "unsupported" {
				product = "claude-code"
			}
			store := &fakeDetectionRolloutStore{}
			srv := &server{runtime: store, inventory: canaryInventory(product, tc.state, []string{"observe", "block"})}
			rec := httptest.NewRecorder()
			srv.handleCreateDetectionRollout(rec, createCanaryRequest(tc.body))
			if rec.Code != http.StatusConflict {
				t.Fatalf("status=%d body=%s，期望 409 product_capability_unverified", rec.Code, rec.Body.String())
			}
			var body struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("解析错误响应: %v", err)
			}
			if body.Code != "product_capability_unverified" {
				t.Fatalf("error code = %q，期望 product_capability_unverified", body.Code)
			}
			if len(store.upserted) != 0 {
				t.Fatalf("未验证产品不得写入 rollout: %+v", store.upserted)
			}
		})
	}
}

// TestCreateCanaryRolloutAcceptsVerifiedBlock is the positive control: a
// supported + block capability for the named product allows canary creation.
func TestCreateCanaryRolloutAcceptsVerifiedBlock(t *testing.T) {
	store := &fakeDetectionRolloutStore{}
	srv := &server{runtime: store, inventory: canaryInventory("claude-code", "supported", []string{"observe", "block"})}
	body := `{"experiment_id":"exp","scope_kind":"agent_product","scope_value":"claude-code","arm":"canary","percentage":10,"alert_projection":"on"}`
	rec := httptest.NewRecorder()
	srv.handleCreateDetectionRollout(rec, createCanaryRequest(body))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s，期望 201", rec.Code, rec.Body.String())
	}
	if len(store.upserted) != 1 {
		t.Fatalf("upsert 次数=%d", len(store.upserted))
	}
}

// TestCreateCanaryRolloutRequiresBlockAction ensures a supported observe-only
// capability (for example OpenClaw deny_observed) does not count as verified
// blocking evidence.
func TestCreateCanaryRolloutRequiresBlockAction(t *testing.T) {
	store := &fakeDetectionRolloutStore{}
	srv := &server{runtime: store, inventory: canaryInventory("openclaw", "supported", []string{"observe"})}
	body := `{"experiment_id":"exp","scope_kind":"agent_product","scope_value":"openclaw","arm":"canary","percentage":10,"alert_projection":"on"}`
	rec := httptest.NewRecorder()
	srv.handleCreateDetectionRollout(rec, createCanaryRequest(body))
	if rec.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s，期望 409", rec.Code, rec.Body.String())
	}
}

// TestCreateShadowRolloutDoesNotRequireProductEvidence keeps the canary-only
// scope of this task explicit: shadow/control drafts still work without a
// capability matrix.
func TestCreateShadowRolloutDoesNotRequireProductEvidence(t *testing.T) {
	store := &fakeDetectionRolloutStore{}
	srv := &server{runtime: store}
	body := `{"experiment_id":"exp","scope_kind":"agent_product","scope_value":"openclaw","arm":"shadow","alert_projection":"off"}`
	rec := httptest.NewRecorder()
	srv.handleCreateDetectionRollout(rec, createCanaryRequest(body))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s，期望 201", rec.Code, rec.Body.String())
	}
}
