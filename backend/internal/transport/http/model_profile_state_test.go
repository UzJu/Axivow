package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
)

func fingerprintTestService(t *testing.T, baseURL, secretFile, model string) *modelprovider.Service {
	t.Helper()
	service, err := modelprovider.New(modelprovider.Config{
		Revision: "r1",
		Providers: []modelprovider.Provider{{
			ID: "p1", Protocol: "openai_compatible", BaseURL: baseURL,
			SecretFile: secretFile, Secret: "synthetic-secret",
		}},
		Profiles: []modelprovider.Profile{{
			ID: "m1", Provider: "p1", Model: model,
			TimeoutSeconds: 30, MaxOutputTokens: 256, MaxConcurrency: 1,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestProfileFingerprintTracksRequestShapingConfig(t *testing.T) {
	base := fingerprintTestService(t, "https://example.com", "secrets/a.key", "model-a")
	first, ok := base.Fingerprint("m1")
	if !ok || first == "" {
		t.Fatal("configured profile must have a fingerprint")
	}
	identical := fingerprintTestService(t, "https://example.com", "secrets/a.key", "model-a")
	second, _ := identical.Fingerprint("m1")
	if first != second {
		t.Fatal("identical configuration must keep the same fingerprint")
	}
	for name, service := range map[string]*modelprovider.Service{
		"model":    fingerprintTestService(t, "https://example.com", "secrets/a.key", "model-b"),
		"base_url": fingerprintTestService(t, "https://alt.example.com", "secrets/a.key", "model-a"),
		"secret":   fingerprintTestService(t, "https://example.com", "secrets/b.key", "model-a"),
	} {
		changed, _ := service.Fingerprint("m1")
		if changed == first {
			t.Fatalf("%s change must invalidate the fingerprint", name)
		}
	}
	if _, ok := base.Fingerprint("missing"); ok {
		t.Fatal("unknown profile must not have a fingerprint")
	}
}

func TestRemovedModelProfileIDs(t *testing.T) {
	before := []modelprovider.Profile{{ID: "b"}, {ID: "a"}, {ID: "keep"}}
	after := []modelprovider.Profile{{ID: "keep"}, {ID: "new"}}
	removed := removedModelProfileIDs(before, after)
	if len(removed) != 2 || removed[0] != "a" || removed[1] != "b" {
		t.Fatalf("unexpected removed ids: %v", removed)
	}
}

type fakeModelTestStore struct {
	items []modelprovider.TestRecord
}

func (f *fakeModelTestStore) SaveModelProfileTest(context.Context, modelprovider.TestRecord) error {
	return nil
}
func (f *fakeModelTestStore) ListModelProfileTests(context.Context) ([]modelprovider.TestRecord, error) {
	return f.items, nil
}
func (f *fakeModelTestStore) DeleteModelProfileTestsExcept(context.Context, []string) error {
	return nil
}

func TestListModelProfileTestsMarksStale(t *testing.T) {
	service := fingerprintTestService(t, "https://example.com", "secrets/a.key", "model-a")
	current, _ := service.Fingerprint("m1")
	store := &fakeModelTestStore{items: []modelprovider.TestRecord{
		{ProfileID: "m1", Status: modelprovider.TestStatusPassed, Fingerprint: current},
		{ProfileID: "gone", Status: modelprovider.TestStatusFailed, Fingerprint: "old"},
	}}
	s := &server{models: service, modelTests: store}
	req := httptest.NewRequest("GET", "/api/v1/system/model-profile-tests", nil)
	w := httptest.NewRecorder()
	s.handleListModelProfileTests(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("unexpected status %d", w.Code)
	}
	var body struct {
		Items []modelTestItem `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Items) != 2 || body.Items[0].Stale || !body.Items[1].Stale {
		t.Fatalf("unexpected stale flags: %+v", body.Items)
	}
}

func TestGuardModelProfileRemovalBlocksReferencedProfile(t *testing.T) {
	s := &server{autoModelProfile: "m1"}
	status, code, _ := s.guardModelProfileRemoval(context.Background(), "", []string{"m1"})
	if status != http.StatusConflict || code != "model_profile_in_use" {
		t.Fatalf("referenced profile must be blocked: %d %s", status, code)
	}
	status, code, _ = s.guardModelProfileRemoval(context.Background(), "", []string{"m2"})
	if status != 0 || code != "" {
		t.Fatalf("unreferenced profile must pass: %d %s", status, code)
	}
}

func TestClassifyUpstreamStatusDistinguishesAccessRestriction(t *testing.T) {
	cases := []struct {
		name       string
		upstream   int
		restricted bool
		nonAPI     bool
		code       string
		contains   string
		excludes   string
	}{
		{"invalid credential", http.StatusUnauthorized, false, false, "model_unauthorized", "检查 API Key", ""},
		{"ip restriction", http.StatusForbidden, true, false, "model_access_denied", "IP 白名单", ""},
		{"generic forbidden", http.StatusForbidden, false, false, "model_access_denied", "权限", "命中访问限制"},
		{"rate limited", http.StatusTooManyRequests, false, false, "model_rate_limited", "429", ""},
		{"web page instead of api", http.StatusTooManyRequests, false, true, "model_endpoint_not_api", "网页", "限流"},
		{"upstream error", http.StatusBadGateway, false, false, "model_upstream_error", "502", ""},
		{"request rejected", http.StatusNotFound, false, false, "model_request_rejected", "404", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, status, message := classifyUpstreamStatus(tc.upstream, tc.restricted, tc.nonAPI)
			if code != tc.code || status != http.StatusBadGateway {
				t.Fatalf("unexpected classification: %s %d", code, status)
			}
			if !strings.Contains(message, tc.contains) {
				t.Fatalf("message %q should contain %q", message, tc.contains)
			}
			if tc.excludes != "" && strings.Contains(message, tc.excludes) {
				t.Fatalf("message %q should not contain %q", message, tc.excludes)
			}
		})
	}
}
