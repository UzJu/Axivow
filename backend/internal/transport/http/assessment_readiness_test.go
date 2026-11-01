package httptransport

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
)

func TestAssessmentReadinessOffersConfiguredModelWithoutGlobalDefault(t *testing.T) {
	models, err := modelprovider.New(modelprovider.Config{Revision: "r1", Providers: []modelprovider.Provider{{ID: "enterprise", Protocol: "anthropic", BaseURL: "https://example.com/v1", SecretFile: "key", Secret: "synthetic-key"}}, Profiles: []modelprovider.Profile{{ID: "general", Name: "Shared model", Provider: "enterprise", Model: "remote-model", TimeoutSeconds: 30, MaxOutputTokens: 2048, MaxConcurrency: 2}}})
	if err != nil {
		t.Fatal(err)
	}
	s := &server{models: models}
	ready := s.readiness()
	if ready.AIReason != "default_model_missing" || len(ready.Models) != 1 || ready.Models[0].ID != "general" {
		t.Fatalf("configured model must remain explicitly selectable: %+v", ready)
	}
	w := httptest.NewRecorder()
	s.handleAssessmentReadiness(w, httptest.NewRequest("GET", "/api/v1/assessment-readiness", nil))
	if strings.Contains(w.Body.String(), "synthetic-key") || strings.Contains(w.Body.String(), "secret_file") {
		t.Fatal("readiness leaked credentials")
	}
}
func TestCreateAssessmentCanExplicitlyUseModelWithoutDefault(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "key"), []byte("synthetic-key"), 0600); err != nil {
		t.Fatal(err)
	}
	config := `revision: r1
providers:
- id: enterprise
  protocol: anthropic
  base_url: https://example.com/v1
  secret_file: key
profiles:
- id: general
  provider: enterprise
  model: remote-model
  timeout_seconds: 30
  max_output_tokens: 2048
  max_concurrency: 2
`
	path := filepath.Join(dir, "models.yaml")
	_ = os.WriteFile(path, []byte(config), 0600)
	manager, err := modelprovider.NewManager(path, modelprovider.Config{})
	if err != nil {
		t.Fatal(err)
	}
	store := &staticAssessmentStore{}
	s := &server{modelManager: manager, assessments: store}
	w := httptest.NewRecorder()
	s.handleCreateAssessment(w, httptest.NewRequest("POST", "/api/v1/assessments", strings.NewReader(`{"asset_version_id":"version","static":true,"ai":true,"model_profile":"general"}`)))
	if w.Code != 201 {
		t.Fatalf("explicit global model rejected: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	s.handleCreateAssessment(w, httptest.NewRequest("POST", "/api/v1/assessments", strings.NewReader(`{"asset_version_id":"version","static":true,"ai":true}`)))
	if w.Code != 409 {
		t.Fatalf("missing default should be explained before scheduling: %d", w.Code)
	}
}
