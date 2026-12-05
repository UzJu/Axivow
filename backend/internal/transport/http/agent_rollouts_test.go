package httptransport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/audit"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
)

type fakeRolloutAPI struct {
	mu         sync.Mutex
	createIn   []rollout.CreateInput
	createdBy  []string
	actions    []string
	err        error
	getErr     error
	detail     rollout.Detail
	create     rollout.CreateResult
	rollouts   []inventory.AgentRollout
	targets    []inventory.RolloutTarget
	listFilter inventory.RolloutFilter
	targetSeen inventory.RolloutTargetFilter
	getIDs     []string
	metrics    rollout.MetricsSnapshot
	metricsErr error
}

func (f *fakeRolloutAPI) Create(_ context.Context, _ string, createdBy string, in rollout.CreateInput) (rollout.CreateResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.createIn = append(f.createIn, in)
	f.createdBy = append(f.createdBy, createdBy)
	if f.err != nil {
		return rollout.CreateResult{}, f.err
	}
	return f.create, nil
}

func (f *fakeRolloutAPI) List(_ context.Context, _ string, status, targetVersion, cursor string, limit int) ([]inventory.AgentRollout, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listFilter = inventory.RolloutFilter{Status: status, TargetVersion: targetVersion, Cursor: cursor, Limit: limit}
	return f.rollouts, "", f.err
}

func (f *fakeRolloutAPI) Get(_ context.Context, _ string, rolloutID string) (rollout.Detail, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.getIDs = append(f.getIDs, rolloutID)
	if f.getErr != nil {
		return rollout.Detail{}, f.getErr
	}
	if f.err != nil {
		return rollout.Detail{}, f.err
	}
	return f.detail, nil
}

func (f *fakeRolloutAPI) ListTargets(_ context.Context, _ string, _ string, status, osName, waveID, cursor string, limit int) ([]inventory.RolloutTarget, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.targetSeen = inventory.RolloutTargetFilter{Status: status, OS: osName, WaveID: waveID, Cursor: cursor, Limit: limit}
	return f.targets, "", f.err
}

func (f *fakeRolloutAPI) MetricsSnapshot(context.Context) (rollout.MetricsSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.metricsErr != nil {
		return rollout.MetricsSnapshot{}, f.metricsErr
	}
	return f.metrics, nil
}

func (f *fakeRolloutAPI) Start(context.Context, string, string) (inventory.AgentRollout, error) {
	f.record("start")
	return f.detail.Rollout, f.err
}

func (f *fakeRolloutAPI) Promote(context.Context, string, string) (inventory.AgentRollout, error) {
	f.record("promote")
	return f.detail.Rollout, f.err
}

func (f *fakeRolloutAPI) Pause(context.Context, string, string, string) (inventory.AgentRollout, error) {
	f.record("pause")
	return f.detail.Rollout, f.err
}

func (f *fakeRolloutAPI) Resume(context.Context, string, string) (inventory.AgentRollout, error) {
	f.record("resume")
	return f.detail.Rollout, f.err
}

func (f *fakeRolloutAPI) Abort(context.Context, string, string, string) (inventory.AgentRollout, error) {
	f.record("abort")
	return f.detail.Rollout, f.err
}

func (f *fakeRolloutAPI) record(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actions = append(f.actions, name)
}

func (f *fakeRolloutAPI) actionList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.actions...)
}

type fakeAuditStore struct {
	identity.Store
	mu      sync.Mutex
	records []audit.Record
}

func (f *fakeAuditStore) AppendAudit(_ context.Context, _ string, rec audit.Record) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.records = append(f.records, rec)
	return nil
}

func (f *fakeAuditStore) auditActions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.records))
	for _, rec := range f.records {
		out = append(out, rec.Action)
	}
	return out
}

func (f *fakeAuditStore) recordsSnapshot() []audit.Record {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]audit.Record(nil), f.records...)
}

func rolloutHTTPRequest(method, target, body, role string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.SetPathValue("id", "ro-1")
	p := principal{User: identity.User{ID: "user-1", OrganizationID: "org-1", Role: role}}
	return req.WithContext(withPrincipal(req.Context(), p))
}

const validRolloutBody = `{"target_version":"0.5.0","scope":{"type":"group","group_ids":["g-1"]},"waves":[{"percent":100}],"failure_threshold":0.1}`

func TestCreateAgentRolloutPreflightFailureReturnsIssues(t *testing.T) {
	fake := &fakeRolloutAPI{err: &rollout.PreflightError{Issues: []rollout.Issue{{
		Code: rollout.IssueArtifactMissing, Message: "缺少 windows/amd64 制品", EndpointIDs: []string{"ep-2"},
	}}}}
	s := &server{rollouts: fake, identity: &fakeAuditStore{}}
	rec := httptest.NewRecorder()
	s.handleCreateAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts", validRolloutBody, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Code    string `json:"code"`
		Details struct {
			Issues []struct {
				Code        string   `json:"code"`
				EndpointIDs []string `json:"endpoint_ids"`
			} `json:"issues"`
		} `json:"details"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if resp.Code != "rollout_preflight_failed" || len(resp.Details.Issues) != 1 ||
		resp.Details.Issues[0].Code != "artifact_missing" || len(resp.Details.Issues[0].EndpointIDs) != 1 {
		t.Fatalf("resp = %+v", resp)
	}
}

func TestCreateAgentRolloutDryRunDoesNotPersist(t *testing.T) {
	fake := &fakeRolloutAPI{create: rollout.CreateResult{Preview: rollout.PreflightResult{
		Summary: rollout.PreflightPreview{
			TotalEndpoints: 3,
			ByOSArch:       map[string]int{"darwin/arm64": 3},
			ByFromVersion:  map[string]int{"0.4.1": 3},
		},
		Waves: []rollout.PlannedWave{{Seq: 1, Percent: 100, Targets: make([]inventory.Endpoint, 3)}},
	}}}
	audits := &fakeAuditStore{}
	s := &server{rollouts: fake, identity: audits}
	body := strings.TrimSuffix(validRolloutBody, "}") + `,"dry_run":true}`
	rec := httptest.NewRecorder()
	s.handleCreateAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts", body, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if len(fake.createIn) != 1 || !fake.createIn[0].DryRun {
		t.Fatalf("dry_run 应透传给服务: %+v", fake.createIn)
	}
	if fake.createdBy[0] != "user-1" {
		t.Fatalf("createdBy = %q，期望当前用户", fake.createdBy[0])
	}
	var resp struct {
		OK      bool              `json:"ok"`
		Issues  []json.RawMessage `json:"issues"`
		Preview struct {
			Total     int            `json:"total"`
			ByOS      map[string]int `json:"by_os"`
			ByArch    map[string]int `json:"by_arch"`
			ByVersion map[string]int `json:"by_version"`
			Waves     []struct {
				Seq       int `json:"seq"`
				Endpoints int `json:"endpoints"`
			} `json:"waves"`
		} `json:"preview"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if !resp.OK || resp.Issues == nil || len(resp.Issues) != 0 || resp.Preview.Total != 3 ||
		resp.Preview.ByOS["darwin"] != 3 || resp.Preview.ByArch["arm64"] != 3 ||
		resp.Preview.ByVersion["0.4.1"] != 3 || len(resp.Preview.Waves) != 1 || resp.Preview.Waves[0].Endpoints != 3 {
		t.Fatalf("dry_run 响应必须为 {ok,issues,preview}: %s", rec.Body.String())
	}
	if actions := audits.auditActions(); len(actions) != 0 {
		t.Fatalf("dry_run 不得写审计: %v", actions)
	}
}

func TestCreateAgentRolloutReturnsEnvelope(t *testing.T) {
	created := inventory.AgentRollout{ID: "ro-1", TargetVersion: "0.5.0", Status: "active"}
	fake := &fakeRolloutAPI{create: rollout.CreateResult{Rollout: created}}
	audits := &fakeAuditStore{}
	s := &server{rollouts: fake, identity: audits}
	rec := httptest.NewRecorder()
	s.handleCreateAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts", validRolloutBody, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK      bool                   `json:"ok"`
		Issues  []json.RawMessage      `json:"issues"`
		Preview any                    `json:"preview"`
		Rollout inventory.AgentRollout `json:"rollout"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if !resp.OK || resp.Issues == nil || len(resp.Issues) != 0 || resp.Preview != nil || resp.Rollout.ID != "ro-1" {
		t.Fatalf("正式创建响应 = %s", rec.Body.String())
	}
	if got := audits.auditActions(); len(got) != 1 || got[0] != "agent.rollout.create" {
		t.Fatalf("audit = %v", got)
	}
}

func TestCreateAgentRolloutRejectsUnknownFieldsAndBadWaves(t *testing.T) {
	fake := &fakeRolloutAPI{}
	s := &server{rollouts: fake, identity: &fakeAuditStore{}}
	cases := []string{
		strings.TrimSuffix(validRolloutBody, "}") + `,"bogus":1}`,
		`{"target_version":"0.5.0","scope":{"type":"group","group_ids":["g-1"]},"waves":[],"failure_threshold":0.1}`,
		`{"target_version":"0.5.0","scope":{"type":"group","group_ids":["g-1"]},"waves":[{"percent":100}],"failure_threshold":1.5}`,
		`{"target_version":"","scope":{"type":"group","group_ids":["g-1"]},"waves":[{"percent":100}],"failure_threshold":0.1}`,
		`{"target_version":"0.5.0","scope":{"type":"group"},"waves":[{"percent":100}],"failure_threshold":0.1}`,
	}
	for _, body := range cases {
		rec := httptest.NewRecorder()
		s.handleCreateAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts", body, identity.RoleSecurityAdmin))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %s status = %d, want 400", body, rec.Code)
		}
	}
	if len(fake.createIn) != 0 {
		t.Fatal("非法请求不得调用服务")
	}
}

func TestPauseAgentRolloutRequiresReasonAndWritesAudit(t *testing.T) {
	fake := &fakeRolloutAPI{detail: rollout.Detail{Rollout: inventory.AgentRollout{ID: "ro-1"}}}
	audits := &fakeAuditStore{}
	s := &server{rollouts: fake, identity: audits}
	rec := httptest.NewRecorder()
	s.handlePauseAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts/ro-1/pause", `{}`, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("缺少 reason status = %d, want 400", rec.Code)
	}
	if len(fake.actionList()) != 0 {
		t.Fatal("缺少 reason 不得调用服务")
	}
	rec = httptest.NewRecorder()
	s.handlePauseAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts/ro-1/pause", `{"reason":"失败率异常"}`, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if got := audits.auditActions(); len(got) != 1 || got[0] != "agent.rollout.pause" {
		t.Fatalf("audit = %v, want [agent.rollout.pause]", got)
	}
}

func TestAgentRolloutNotFoundMapsTo404(t *testing.T) {
	s := &server{rollouts: &fakeRolloutAPI{err: inventory.ErrNotFound}, identity: &fakeAuditStore{}}
	rec := httptest.NewRecorder()
	s.handleGetAgentRollout(rec, rolloutHTTPRequest(http.MethodGet, "/api/v1/agent-rollouts/ro-1", "", identity.RoleViewer))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestAgentRolloutErrorCodesMap(t *testing.T) {
	cases := []struct {
		err  error
		code string
	}{
		{inventory.ErrRolloutConflict, "rollout_conflict"},
		{inventory.ErrRolloutStateConflict, "rollout_conflict"},
		{rollout.ErrDuplicate, "duplicate_rollout"},
	}
	for _, tc := range cases {
		s := &server{rollouts: &fakeRolloutAPI{err: tc.err}, identity: &fakeAuditStore{}}
		rec := httptest.NewRecorder()
		s.handleStartAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts/ro-1/start", "", identity.RoleSecurityAdmin))
		if rec.Code != http.StatusConflict {
			t.Fatalf("%v status = %d, want 409", tc.err, rec.Code)
		}
		var resp struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.Code != tc.code {
			t.Fatalf("%v code = %q，期望 %q (err=%v)", tc.err, resp.Code, tc.code, err)
		}
	}
}

func TestAgentRolloutWriteRequiresEndpointsUpdate(t *testing.T) {
	s := &server{rollouts: &fakeRolloutAPI{}, identity: &fakeAuditStore{}}
	handler := s.requirePermission(identity.PermEndpointsUpdate, http.HandlerFunc(s.handleCreateAgentRollout))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts", validRolloutBody, identity.RoleViewer))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

func TestListAgentRolloutTargetsPassesFilters(t *testing.T) {
	fake := &fakeRolloutAPI{targets: []inventory.RolloutTarget{{ID: "t-1", Status: "failed"}}}
	s := &server{rollouts: fake, identity: &fakeAuditStore{}}
	req := rolloutHTTPRequest(http.MethodGet, "/api/v1/agent-rollouts/ro-1/targets?status=failed&os=darwin&wave_id=wave-1&limit=20", "", identity.RoleViewer)
	rec := httptest.NewRecorder()
	s.handleListAgentRolloutTargets(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Items []inventory.RolloutTarget `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || len(resp.Items) != 1 || resp.Items[0].ID != "t-1" {
		t.Fatalf("resp = %+v, err = %v", resp, err)
	}
	if fake.targetSeen != (inventory.RolloutTargetFilter{Status: "failed", OS: "darwin", WaveID: "wave-1", Limit: 20}) {
		t.Fatalf("filter = %+v", fake.targetSeen)
	}
}

func TestListAgentRolloutsPassesFilters(t *testing.T) {
	fake := &fakeRolloutAPI{rollouts: []inventory.AgentRollout{{ID: "ro-1"}}}
	s := &server{rollouts: fake, identity: &fakeAuditStore{}}
	req := rolloutHTTPRequest(http.MethodGet, "/api/v1/agent-rollouts?status=active&target_version=0.5.0&limit=15", "", identity.RoleViewer)
	rec := httptest.NewRecorder()
	s.handleListAgentRollouts(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if fake.listFilter != (inventory.RolloutFilter{Status: "active", TargetVersion: "0.5.0", Limit: 15}) {
		t.Fatalf("filter = %+v", fake.listFilter)
	}
}

func TestAgentRolloutActionAuditsEvenIfDetailReadFails(t *testing.T) {
	fake := &fakeRolloutAPI{getErr: errors.New("detail store unavailable")}
	audits := &fakeAuditStore{}
	s := &server{rollouts: fake, identity: audits}
	rec := httptest.NewRecorder()
	s.handleStartAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts/ro-1/start", "", identity.RoleSecurityAdmin))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("详情读取失败应返回 500，得到 %d: %s", rec.Code, rec.Body.String())
	}
	if got := audits.auditActions(); len(got) != 1 || got[0] != "agent.rollout.start" {
		t.Fatalf("状态变更成功后必须写审计，即使后续详情读取失败: %v", got)
	}
}

func TestAgentRolloutActionReturnsDetailEnvelope(t *testing.T) {
	fake := &fakeRolloutAPI{detail: rollout.Detail{
		Rollout:      inventory.AgentRollout{ID: "ro-1", Status: "active"},
		Waves:        []inventory.RolloutWave{{ID: "w-1", Seq: 1}},
		TargetCounts: map[string]int{"pending": 2},
	}}
	s := &server{rollouts: fake, identity: &fakeAuditStore{}}
	rec := httptest.NewRecorder()
	s.handleStartAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts/ro-1/start", "", identity.RoleSecurityAdmin))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Rollout      inventory.AgentRollout  `json:"rollout"`
		Waves        []inventory.RolloutWave `json:"waves"`
		TargetCounts map[string]int          `json:"target_counts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if resp.Rollout.ID != "ro-1" || len(resp.Waves) != 1 || resp.TargetCounts["pending"] != 2 {
		t.Fatalf("resp = %+v", resp)
	}
}

func TestGetAgentRolloutReturnsDetailEnvelope(t *testing.T) {
	fake := &fakeRolloutAPI{detail: rollout.Detail{Rollout: inventory.AgentRollout{ID: "ro-1"}}}
	s := &server{rollouts: fake, identity: &fakeAuditStore{}}
	rec := httptest.NewRecorder()
	s.handleGetAgentRollout(rec, rolloutHTTPRequest(http.MethodGet, "/api/v1/agent-rollouts/ro-1", "", identity.RoleViewer))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Waves        []json.RawMessage `json:"waves"`
		TargetCounts map[string]int    `json:"target_counts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if resp.Waves == nil || resp.TargetCounts == nil {
		t.Fatalf("waves/target_counts 不得为 null: %s", rec.Body.String())
	}
}

func TestRollbackAgentRolloutRequiresReason(t *testing.T) {
	fake := &fakeRolloutAPI{}
	s := &server{rollouts: fake, identity: &fakeAuditStore{}}
	for _, body := range []string{`{}`, `{"reason":"   "}`} {
		rec := httptest.NewRecorder()
		s.handleRollbackAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts/ro-1/rollback", body, identity.RoleSecurityAdmin))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %s status = %d, want 400: %s", body, rec.Code, rec.Body.String())
		}
	}
	if len(fake.createIn) != 0 {
		t.Fatal("缺少 reason 不得调用服务")
	}
}

func TestRollbackAgentRolloutRequiresEndpointsUpdate(t *testing.T) {
	s := &server{rollouts: &fakeRolloutAPI{}, identity: &fakeAuditStore{}}
	handler := s.requirePermission(identity.PermEndpointsUpdate, http.HandlerFunc(s.handleRollbackAgentRollout))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts/ro-1/rollback", `{"reason":"回滚"}`, identity.RoleViewer))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

func TestRollbackAgentRolloutCreatesReversePlanAndAudits(t *testing.T) {
	fake := &fakeRolloutAPI{
		create: rollout.CreateResult{
			Rollout: inventory.AgentRollout{
				ID: "ro-2", TargetVersion: "0.4.6", Rollback: true, ParentRolloutID: "ro-1",
			},
			ExcludedTargets: 2,
		},
		detail: rollout.Detail{
			Rollout:      inventory.AgentRollout{ID: "ro-2", TargetVersion: "0.4.6", Rollback: true},
			Waves:        []inventory.RolloutWave{{ID: "w-1", Seq: 1, Percent: 100}},
			TargetCounts: map[string]int{"pending": 2},
		},
	}
	audits := &fakeAuditStore{}
	s := &server{rollouts: fake, identity: audits}
	rec := httptest.NewRecorder()
	s.handleRollbackAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts/ro-1/rollback", `{"reason":"0.5.0 健康检查失败"}`, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if len(fake.createIn) != 1 || fake.createIn[0].RollbackOf != "ro-1" {
		t.Fatalf("CreateInput = %+v，期望 RollbackOf=ro-1", fake.createIn)
	}
	if len(fake.getIDs) != 1 || fake.getIDs[0] != "ro-2" {
		t.Fatalf("Get 应读取新计划 ro-2: %v", fake.getIDs)
	}
	var resp struct {
		Rollout      inventory.AgentRollout `json:"rollout"`
		TargetCounts map[string]int         `json:"target_counts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if resp.Rollout.ID != "ro-2" || !resp.Rollout.Rollback || resp.TargetCounts["pending"] != 2 {
		t.Fatalf("响应 = %s", rec.Body.String())
	}
	records := audits.recordsSnapshot()
	if len(records) != 1 || records[0].Action != "agent.rollout.rollback" ||
		records[0].TargetID != "ro-1" || records[0].Result != "success" {
		t.Fatalf("audit = %+v", records)
	}
	diff := records[0].Diff
	if diff["reason"] != "0.5.0 健康检查失败" || diff["rollback_rollout_id"] != "ro-2" ||
		diff["target_version"] != "0.4.6" || diff["excluded_targets"] != 2 {
		t.Fatalf("audit diff = %+v", diff)
	}
}

func TestRollbackAgentRolloutAuditsEvenIfDetailReadFails(t *testing.T) {
	fake := &fakeRolloutAPI{
		create: rollout.CreateResult{Rollout: inventory.AgentRollout{ID: "ro-2", TargetVersion: "0.4.6"}},
		getErr: errors.New("detail store unavailable"),
	}
	audits := &fakeAuditStore{}
	s := &server{rollouts: fake, identity: audits}
	rec := httptest.NewRecorder()
	s.handleRollbackAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts/ro-1/rollback", `{"reason":"回滚"}`, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("详情读取失败应返回 500，得到 %d", rec.Code)
	}
	records := audits.recordsSnapshot()
	if len(records) != 1 || records[0].Action != "agent.rollout.rollback" || records[0].TargetID != "ro-1" {
		t.Fatalf("回滚计划创建成功后必须写审计，即使详情读取失败: %+v", records)
	}
}

func TestRollbackAgentRolloutErrorMapping(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		code   string
		issues string
	}{
		{
			name: "rollback_version_missing",
			err: &rollout.PreflightError{Issues: []rollout.Issue{{
				Code: rollout.IssueRollbackVersionMissing, Message: "源计划未配置 rollback_version",
			}}},
			status: http.StatusBadRequest,
			code:   "rollout_preflight_failed",
			issues: "rollback_version_missing",
		},
		{name: "no_verified_targets", err: rollout.ErrNoVerifiedTargets, status: http.StatusConflict, code: "no_verified_targets"},
		{name: "not_found", err: inventory.ErrNotFound, status: http.StatusNotFound, code: "not_found"},
		{name: "rollback_unavailable", err: rollout.ErrRollbackUnavailable, status: http.StatusInternalServerError, code: "internal_error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := &server{rollouts: &fakeRolloutAPI{err: tc.err}, identity: &fakeAuditStore{}}
			rec := httptest.NewRecorder()
			s.handleRollbackAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts/ro-1/rollback", `{"reason":"回滚"}`, identity.RoleSecurityAdmin))
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.status, rec.Body.String())
			}
			var resp struct {
				Code    string `json:"code"`
				Details struct {
					Issues []struct {
						Code string `json:"code"`
					} `json:"issues"`
				} `json:"details"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.Code != tc.code {
				t.Fatalf("code = %q, want %q (err=%v)", resp.Code, tc.code, err)
			}
			if tc.issues != "" && (len(resp.Details.Issues) != 1 || resp.Details.Issues[0].Code != tc.issues) {
				t.Fatalf("details.issues = %+v，期望 %s", resp.Details.Issues, tc.issues)
			}
		})
	}
}
