package httptransport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
)

func gateRequest(target string, role string, experiment string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if experiment != "" {
		req.SetPathValue("experiment", experiment)
	}
	return req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
		ID: "u1", OrganizationID: "org-1", Role: role,
	}}))
}

func TestDetectionRolloutGateReturnsPerArmDecisions(t *testing.T) {
	store := &fakeDetectionRolloutStore{qualityGroups: []postgres.DetectionQualityGroup{
		{ExperimentID: "exp-1", Arm: string(detection.ArmControlNoAlert), Findings: 5, Alerts: 0},
		{ExperimentID: "exp-1", Arm: string(detection.ArmCanary), Findings: 10, Confirmed: 9, FalsePositive: 1, Alerts: 4},
		{ExperimentID: "other", Arm: string(detection.ArmCanary), Findings: 10, Confirmed: 0, FalsePositive: 10},
	}}
	s := &server{runtime: store}
	rec := httptest.NewRecorder()
	s.handleDetectionRolloutGate(rec, gateRequest(
		"/api/v1/runtime/detection-rollouts/exp-1/gate", identity.RoleSecurityAnalyst, "exp-1"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body detection.RolloutGateReport
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应 JSON 无效: %v", err)
	}
	if body.ExperimentID != "exp-1" || body.Days != 30 || !body.CanPromoteAny {
		t.Fatalf("响应 = %#v", body)
	}
	found := false
	for _, arm := range body.Arms {
		if arm.Arm == string(detection.ArmCanary) {
			found = true
			if !arm.CanPromote || arm.Precision == nil || *arm.Precision != 0.9 {
				t.Fatalf("canary arm = %#v", arm)
			}
		}
	}
	if !found {
		t.Fatalf("响应缺少 canary arm: %#v", body.Arms)
	}
	if len(store.qualityQueries) != 1 || store.qualityQueries[0].ExperimentID != "exp-1" {
		t.Fatalf("查询条件 = %#v", store.qualityQueries)
	}
}

func TestDetectionRolloutGateRejectsBadInput(t *testing.T) {
	s := &server{runtime: &fakeDetectionRolloutStore{}}
	for _, target := range []string{
		"/api/v1/runtime/detection-rollouts//gate",
		"/api/v1/runtime/detection-rollouts/exp-1/gate?days=0",
		"/api/v1/runtime/detection-rollouts/exp-1/gate?days=foo",
		"/api/v1/runtime/detection-rollouts/exp-1/gate?min_precision=2",
	} {
		experiment := "exp-1"
		if target == "/api/v1/runtime/detection-rollouts//gate" {
			experiment = ""
		}
		rec := httptest.NewRecorder()
		s.handleDetectionRolloutGate(rec, gateRequest(target, identity.RoleSecurityAnalyst, experiment))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d，期望 400", target, rec.Code)
		}
	}
}

type runtimeWithoutQuality struct {
	runtime.Store
}

func TestDetectionRolloutGateUnavailableWithoutQualityStore(t *testing.T) {
	s := &server{runtime: runtimeWithoutQuality{}}
	rec := httptest.NewRecorder()
	s.handleDetectionRolloutGate(rec, gateRequest(
		"/api/v1/runtime/detection-rollouts/exp-1/gate", identity.RoleSecurityAnalyst, "exp-1"))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d，期望 503", rec.Code)
	}
}

func TestDetectionRolloutGateRequiresPoliciesRead(t *testing.T) {
	store := &fakeDetectionRolloutStore{}
	s := &server{runtime: store}
	handler := s.requirePermission(identity.PermPoliciesRead, http.HandlerFunc(s.handleDetectionRolloutGate))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, gateRequest(
		"/api/v1/runtime/detection-rollouts/exp-1/gate", identity.RoleEndpointAdmin, "exp-1"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d，期望 403", rec.Code)
	}
	if len(store.qualityQueries) != 0 {
		t.Fatalf("无权限请求不应读取质量数据")
	}
}
