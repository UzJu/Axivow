package httptransport

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/modelprovider"
)

func TestModelConfigurationRequiresPlatformPermission(t *testing.T) {
	models, err := modelprovider.New(modelprovider.Config{})
	if err != nil {
		t.Fatal(err)
	}
	s := &server{models: models}
	for _, role := range []string{identity.RolePlatformAdmin, identity.RoleSecurityAdmin, identity.RoleViewer} {
		req := httptest.NewRequest("GET", "/api/v1/system/model-configuration", nil)
		req = req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{Role: role}}))
		w := httptest.NewRecorder()
		s.requirePermission(identity.PermModelsRead, http.HandlerFunc(s.handleModelConfiguration)).ServeHTTP(w, req)
		expected := http.StatusForbidden
		if role == identity.RolePlatformAdmin {
			expected = http.StatusOK
		}
		if w.Code != expected {
			t.Fatalf("%s: %d", role, w.Code)
		}
		if role == identity.RolePlatformAdmin && !strings.Contains(w.Body.String(), `"providers":[]`) {
			t.Fatal("missing empty configuration")
		}
	}
}
func TestModelRoutesRequireSession(t *testing.T) {
	router := NewRouter(Options{})
	for _, tc := range []struct{ method, path string }{{"GET", "/api/v1/system/model-configuration"}, {"POST", "/api/v1/system/model-profiles/test/test"}} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated %s: %d", tc.path, w.Code)
		}
	}
}

func TestSystemModelCatalogSaveIsStructuredAndWriteOnly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "models.yaml")
	if err := os.WriteFile(path, []byte("revision: initial\nproviders: []\nprofiles: []\n"), 0600); err != nil {
		t.Fatal(err)
	}
	manager, err := modelprovider.NewManager(path, modelprovider.Config{})
	if err != nil {
		t.Fatal(err)
	}
	view, _ := manager.View()
	body := map[string]any{"expected_etag": view.ETag, "catalog": map[string]any{
		"providers":       []map[string]any{{"id": "enterprise", "name": "Shared provider", "protocol": "anthropic", "base_url": "https://example.com/v1"}},
		"profiles":        []map[string]any{{"id": "general", "name": "Shared model", "provider": "enterprise", "model": "remote-model", "timeout_seconds": 30, "max_output_tokens": 1024, "max_concurrency": 2}},
		"default_profile": "general", "credentials": map[string]string{"enterprise": "synthetic-write-only-value"},
	}}
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest("PUT", "/api/v1/system/model-configuration", bytes.NewReader(raw))
	s := &server{modelManager: manager}
	w := httptest.NewRecorder()
	s.handleSaveModelConfiguration(w, req)
	if w.Code != 200 {
		t.Fatalf("structured save failed: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "synthetic-write-only-value") || strings.Contains(w.Body.String(), "skill_semantic_profile") {
		t.Fatal("response leaked secret or business coupling")
	}
	var saved struct {
		DefaultProfile string `json:"default_profile"`
	}
	if json.Unmarshal(w.Body.Bytes(), &saved) != nil || saved.DefaultProfile != "general" {
		t.Fatal("global default missing")
	}
}
