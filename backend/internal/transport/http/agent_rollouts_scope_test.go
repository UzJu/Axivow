package httptransport

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
)

func TestCreateAgentRolloutAcceptsLabelsAndPercentScopes(t *testing.T) {
	cases := []struct {
		name  string
		body  string
		check func(t *testing.T, scope inventory.RolloutScope)
	}{
		{
			name: "labels",
			body: `{"target_version":"0.5.0","scope":{"type":"labels","match":{"env":"prod","region":"us-east"}},"waves":[{"percent":100}],"failure_threshold":0.1}`,
			check: func(t *testing.T, scope inventory.RolloutScope) {
				if scope.Type != inventory.ScopeTypeLabels || scope.Match["env"] != "prod" || scope.Match["region"] != "us-east" {
					t.Fatalf("labels scope 未透传: %+v", scope)
				}
			},
		},
		{
			name: "percent",
			body: `{"target_version":"0.5.0","scope":{"type":"percent","percent":10},"waves":[{"percent":100}],"failure_threshold":0.1}`,
			check: func(t *testing.T, scope inventory.RolloutScope) {
				if scope.Type != inventory.ScopeTypePercent || scope.Percent != 10 {
					t.Fatalf("percent scope 未透传: %+v", scope)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeRolloutAPI{create: rollout.CreateResult{Rollout: inventory.AgentRollout{ID: "ro-1"}}}
			s := &server{rollouts: fake, identity: &fakeAuditStore{}}
			rec := httptest.NewRecorder()
			s.handleCreateAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts", tc.body, identity.RoleSecurityAdmin))
			if rec.Code != http.StatusCreated {
				t.Fatalf("status = %d, want 201: %s", rec.Code, rec.Body.String())
			}
			if len(fake.createIn) != 1 {
				t.Fatalf("服务调用次数 = %d，期望 1", len(fake.createIn))
			}
			tc.check(t, fake.createIn[0].Scope)
		})
	}
}

func TestCreateAgentRolloutRejectsInvalidScopes(t *testing.T) {
	bodies := map[string]string{
		"labels-empty":      `{"target_version":"0.5.0","scope":{"type":"labels"},"waves":[{"percent":100}],"failure_threshold":0.1}`,
		"labels-too-many":   `{"target_version":"0.5.0","scope":{"type":"labels","match":{"a":"1","b":"1","c":"1","d":"1","e":"1","f":"1","g":"1","h":"1","i":"1","j":"1","k":"1"}},"waves":[{"percent":100}],"failure_threshold":0.1}`,
		"labels-long-value": `{"target_version":"0.5.0","scope":{"type":"labels","match":{"env":"` + strings.Repeat("x", 65) + `"}},"waves":[{"percent":100}],"failure_threshold":0.1}`,
		"percent-zero":      `{"target_version":"0.5.0","scope":{"type":"percent","percent":0},"waves":[{"percent":100}],"failure_threshold":0.1}`,
		"percent-over":      `{"target_version":"0.5.0","scope":{"type":"percent","percent":101},"waves":[{"percent":100}],"failure_threshold":0.1}`,
		"endpoints":         `{"target_version":"0.5.0","scope":{"type":"endpoints","endpoint_ids":["ep-1"]},"waves":[{"percent":100}],"failure_threshold":0.1}`,
		"unknown-type":      `{"target_version":"0.5.0","scope":{"type":"hostname"},"waves":[{"percent":100}],"failure_threshold":0.1}`,
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			fake := &fakeRolloutAPI{}
			s := &server{rollouts: fake, identity: &fakeAuditStore{}}
			rec := httptest.NewRecorder()
			s.handleCreateAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts", body, identity.RoleSecurityAdmin))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body.String())
			}
			var resp struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.Code != "invalid_request" {
				t.Fatalf("code = %q, want invalid_request (err=%v)", resp.Code, err)
			}
			if len(fake.createIn) != 0 {
				t.Fatal("非法 scope 不得调用服务")
			}
		})
	}
}

func TestCreateAgentRolloutDryRunPreviewsExcludedAndNoSelected(t *testing.T) {
	fake := &fakeRolloutAPI{create: rollout.CreateResult{Preview: rollout.PreflightResult{
		Issues: []rollout.Issue{{
			Code:    rollout.IssueNoSelectedEndpoints,
			Message: "候选端点均未被稳定哈希选中",
		}},
		Summary: rollout.PreflightPreview{
			TotalEndpoints:           0,
			ExcludedAlreadyOnVersion: 3,
			ByOSArch:                 map[string]int{},
		},
		Waves: []rollout.PlannedWave{{Seq: 1, Percent: 100}},
	}}}
	s := &server{rollouts: fake, identity: &fakeAuditStore{}}
	body := `{"target_version":"0.5.0","scope":{"type":"percent","percent":1},"waves":[{"percent":100}],"failure_threshold":0.1,"dry_run":true}`
	rec := httptest.NewRecorder()
	s.handleCreateAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts", body, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK     bool `json:"ok"`
		Issues []struct {
			Code string `json:"code"`
		} `json:"issues"`
		Preview struct {
			Total                    int `json:"total"`
			ExcludedAlreadyOnVersion int `json:"excluded_already_on_version"`
		} `json:"preview"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if resp.OK {
		t.Fatal("no_selected_endpoints 时 dry_run ok 必须为 false")
	}
	if len(resp.Issues) != 1 || resp.Issues[0].Code != "no_selected_endpoints" {
		t.Fatalf("issues = %+v，期望 no_selected_endpoints", resp.Issues)
	}
	if resp.Preview.ExcludedAlreadyOnVersion != 3 {
		t.Fatalf("excluded_already_on_version = %d，期望 3", resp.Preview.ExcludedAlreadyOnVersion)
	}
}

func TestCreateAgentRolloutNoSelectedEndpointsReturns400(t *testing.T) {
	fake := &fakeRolloutAPI{err: &rollout.PreflightError{Issues: []rollout.Issue{{
		Code:    rollout.IssueNoSelectedEndpoints,
		Message: "候选端点均未被稳定哈希选中",
	}}}}
	s := &server{rollouts: fake, identity: &fakeAuditStore{}}
	body := `{"target_version":"0.5.0","scope":{"type":"percent","percent":1},"waves":[{"percent":100}],"failure_threshold":0.1}`
	rec := httptest.NewRecorder()
	s.handleCreateAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts", body, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Code    string `json:"code"`
		Details struct {
			Issues []struct {
				Code string `json:"code"`
			} `json:"issues"`
		} `json:"details"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.Code != "rollout_preflight_failed" {
		t.Fatalf("code = %q, want rollout_preflight_failed (err=%v)", resp.Code, err)
	}
	if len(resp.Details.Issues) != 1 || resp.Details.Issues[0].Code != "no_selected_endpoints" {
		t.Fatalf("details.issues = %+v", resp.Details.Issues)
	}
}

func TestCreateAgentRolloutDryRunForwardsSameScope(t *testing.T) {
	body := `{"target_version":"0.5.0","scope":{"type":"percent","percent":25},"waves":[{"percent":50},{"percent":50}],"failure_threshold":0.1}`
	fake := &fakeRolloutAPI{create: rollout.CreateResult{
		Rollout: inventory.AgentRollout{ID: "ro-1"},
		Preview: rollout.PreflightResult{
			Summary: rollout.PreflightPreview{TotalEndpoints: 2, ByOSArch: map[string]int{"darwin/arm64": 2}},
			Waves: []rollout.PlannedWave{
				{Seq: 1, Percent: 50, Targets: make([]inventory.Endpoint, 1)},
				{Seq: 2, Percent: 50, Targets: make([]inventory.Endpoint, 1)},
			},
		},
	}}
	s := &server{rollouts: fake, identity: &fakeAuditStore{}}
	for _, dry := range []bool{true, false} {
		payload := strings.TrimSuffix(body, "}") + fmt.Sprintf(`,"dry_run":%t}`, dry)
		rec := httptest.NewRecorder()
		s.handleCreateAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts", payload, identity.RoleSecurityAdmin))
		if rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
			t.Fatalf("dry_run=%t status = %d: %s", dry, rec.Code, rec.Body.String())
		}
	}
	if len(fake.createIn) != 2 {
		t.Fatalf("服务调用次数 = %d，期望 2", len(fake.createIn))
	}
	if !fake.createIn[0].DryRun || fake.createIn[1].DryRun {
		t.Fatalf("dry_run 透传错误: %+v", fake.createIn)
	}
	first, second := fake.createIn[0].Scope, fake.createIn[1].Scope
	if first.Type != second.Type || first.Percent != second.Percent {
		t.Fatalf("dry_run 与真实创建的 scope 必须一致: %+v vs %+v", first, second)
	}
}
