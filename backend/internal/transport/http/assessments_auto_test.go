package httptransport

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/sandbox"
)

// recordingAssessmentStore captures the manual run metadata bound at creation.
type recordingAssessmentStore struct {
	assessment.Store
	detectors      []string
	policyRevision string
	requestHash    string
	config         assessment.RequestConfig
}

func (s *recordingAssessmentStore) CreateRunWithMeta(_ context.Context, _, _, requestHash, policyRevision string, detectors []string, cfg assessment.RequestConfig) (assessment.Run, error) {
	s.detectors = detectors
	s.policyRevision = policyRevision
	s.requestHash = requestHash
	s.config = cfg
	return assessment.Run{ID: "run", Detectors: detectors, PolicyRevision: policyRevision, RequestConfig: cfg}, nil
}

func createAssessmentRequest(t *testing.T, body string) *http.Request {
	t.Helper()
	req := httptest.NewRequest("POST", "/api/v1/assessments", strings.NewReader(body))
	return req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{OrganizationID: "org"}}))
}

func TestCreateAssessmentBindsSandboxPolicyRevision(t *testing.T) {
	store := &recordingAssessmentStore{}
	s := &server{assessments: store, sandboxConfigured: true, sandboxEvalRevision: "7"}
	rec := httptest.NewRecorder()
	s.handleCreateAssessment(rec, createAssessmentRequest(t, `{"asset_version_id":"version","static":true,"sandbox":true}`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if store.config.SandboxPolicyRevision != sandbox.PolicyRevision("7") {
		t.Fatalf("sandbox policy revision = %q", store.config.SandboxPolicyRevision)
	}
	if want := assessment.PolicyRevisionFor([]string{"static", "sandbox"}, "", ""); store.policyRevision != want {
		t.Fatalf("policy revision = %q, want %q", store.policyRevision, want)
	}
	if store.requestHash == "" {
		t.Fatal("manual run must keep a request hash")
	}
}

func TestCreateAssessmentDefaultsSandboxEvalRevision(t *testing.T) {
	store := &recordingAssessmentStore{}
	s := &server{assessments: store, sandboxConfigured: true}
	rec := httptest.NewRecorder()
	s.handleCreateAssessment(rec, createAssessmentRequest(t, `{"asset_version_id":"version","sandbox":true}`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if store.config.SandboxPolicyRevision != sandbox.PolicyRevision("1") {
		t.Fatalf("sandbox policy revision = %q, want default eval revision 1", store.config.SandboxPolicyRevision)
	}
}

func TestCreateAssessmentPolicyRevisionBindsModelConfig(t *testing.T) {
	store := &recordingAssessmentStore{}
	s := &server{assessments: store, models: uploadTestModels(t)}
	rec := httptest.NewRecorder()
	s.handleCreateAssessment(rec, createAssessmentRequest(t, `{"asset_version_id":"version","static":true,"ai":true}`))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	view := s.models.View()
	if store.config.ModelDigest != view.ConfigurationHash || store.config.ModelProfile != "general" {
		t.Fatalf("model binding = %+v", store.config)
	}
	want := assessment.PolicyRevisionFor([]string{"static", "ai"}, view.ConfigurationHash, "general")
	if store.policyRevision != want {
		t.Fatalf("policy revision = %q, want %q", store.policyRevision, want)
	}
}
