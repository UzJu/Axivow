package httptransport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
)

func TestCreateAgentRolloutDefaultsAutoAdvanceTrue(t *testing.T) {
	fake := &fakeRolloutAPI{create: rollout.CreateResult{
		Rollout: inventory.AgentRollout{ID: "ro-1", TargetVersion: "0.5.0", Status: "active"},
	}}
	s := &server{rollouts: fake, identity: &fakeAuditStore{}}
	rec := httptest.NewRecorder()
	s.handleCreateAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts", validRolloutBody, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	if len(fake.createIn) != 1 || !fake.createIn[0].AutoAdvance {
		t.Fatalf("省略 auto_advance 时应默认 true: %+v", fake.createIn)
	}

	manualBody := strings.TrimSuffix(validRolloutBody, "}") + `,"auto_advance":false}`
	rec = httptest.NewRecorder()
	s.handleCreateAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts", manualBody, identity.RoleSecurityAdmin))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", rec.Code, rec.Body.String())
	}
	if len(fake.createIn) != 2 || fake.createIn[1].AutoAdvance {
		t.Fatalf("显式 auto_advance=false 必须透传为手动模式: %+v", fake.createIn)
	}
}

func TestCreateAgentRolloutAutoAdvanceResponseIsJSON(t *testing.T) {
	fake := &fakeRolloutAPI{create: rollout.CreateResult{
		Rollout: inventory.AgentRollout{ID: "ro-1", TargetVersion: "0.5.0", Status: "active"},
	}}
	s := &server{rollouts: fake, identity: &fakeAuditStore{}}
	rec := httptest.NewRecorder()
	s.handleCreateAgentRollout(rec, rolloutHTTPRequest(http.MethodPost, "/api/v1/agent-rollouts", validRolloutBody, identity.RoleSecurityAdmin))
	var resp struct {
		Rollout inventory.AgentRollout `json:"rollout"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || resp.Rollout.ID != "ro-1" {
		t.Fatalf("响应不是有效 JSON: %s (err=%v)", rec.Body.String(), err)
	}
}
