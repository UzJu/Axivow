package httptransport

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/identity"
)

type staticAssessmentStore struct {
	assessment.Store
	detectors      []string
	hash, org      string
	policyRevision string
	config         assessment.RequestConfig
	err            error
}

func (s *staticAssessmentStore) CreateRunWithMeta(_ context.Context, org, version, hash, policyRevision string, detectors []string, config assessment.RequestConfig) (assessment.Run, error) {
	s.detectors = detectors
	s.org = org
	s.hash = hash
	s.policyRevision = policyRevision
	s.config = config
	return assessment.Run{ID: "run", Detectors: detectors, PolicyRevision: policyRevision, RequestConfig: config}, s.err
}
func TestCreateAssessmentDefaultsToStaticAndScopesCaller(t *testing.T) {
	store := &staticAssessmentStore{}
	s := &server{assessments: store}
	req := httptest.NewRequest("POST", "/api/v1/assessments", strings.NewReader(`{"asset_version_id":"version"}`))
	req = req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{OrganizationID: "org"}}))
	w := httptest.NewRecorder()
	s.handleCreateAssessment(w, req)
	if w.Code != http.StatusCreated || len(store.detectors) != 1 || store.detectors[0] != "static" || store.org != "org" || store.hash == "" {
		t.Fatalf("unexpected create: %d %+v", w.Code, store)
	}
	store.err = assessment.ErrNotFound
	req = httptest.NewRequest("POST", "/api/v1/assessments", strings.NewReader(`{"asset_version_id":"other-org-version","static":true}`))
	req = req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{OrganizationID: "org"}}))
	w = httptest.NewRecorder()
	s.handleCreateAssessment(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("foreign/missing skill should be 404, got %d", w.Code)
	}
}
