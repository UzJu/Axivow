package httptransport

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

type upgradeInventoryStore struct {
	inventory.Store
	endpoints map[string]inventory.Endpoint
}

func (s *upgradeInventoryStore) GetEndpoint(_ context.Context, orgID, endpointID string) (inventory.Endpoint, error) {
	ep, ok := s.endpoints[endpointID]
	if !ok || ep.OrganizationID != orgID {
		return inventory.Endpoint{}, inventory.ErrNotFound
	}
	return ep, nil
}

const upgradeReleaseIndex = `releases:
  - version: "0.5.0"
    os: darwin
    arch: arm64
    artifact: axivow-agent-0.5.0-darwin-arm64.tar.gz
    file_sha256: "1111111111111111111111111111111111111111111111111111111111111111"
    min_source_version: "0.4.6"
  - version: "0.4.6"
    os: darwin
    arch: arm64
    artifact: axivow-agent-0.4.6-darwin-arm64.tar.gz
    file_sha256: "2222222222222222222222222222222222222222222222222222222222222222"
`

func newUpgradeJobHTTPServer(t *testing.T, endpoint inventory.Endpoint) (*server, *fakeActionRuntimeStore) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "release-index.yaml"), []byte(upgradeReleaseIndex), 0o600); err != nil {
		t.Fatal(err)
	}
	endpoint.OrganizationID = "org-1"
	if endpoint.ID == "" {
		endpoint.ID = "ep-1"
	}
	runtimeStore := newFakeActionRuntimeStore()
	return &server{
		inventory:        &upgradeInventoryStore{endpoints: map[string]inventory.Endpoint{endpoint.ID: endpoint}},
		runtime:          runtimeStore,
		logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
		agentReleasesDir: dir,
		agentCommandTTL:  time.Hour,
	}, runtimeStore
}

func upgradeJobHTTPRequest(endpointID, body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/endpoints/"+endpointID+"/upgrade-jobs", strings.NewReader(body))
	req.SetPathValue("id", endpointID)
	p := principal{User: identity.User{ID: "user-1", OrganizationID: "org-1", Role: identity.RoleSecurityAdmin}}
	return req.WithContext(withPrincipal(req.Context(), p))
}

func TestCreateUpgradeJobPreflightRejects(t *testing.T) {
	cases := []struct {
		name     string
		endpoint inventory.Endpoint
		version  string
		wantCode string
	}{
		{
			name:     "unknown version",
			endpoint: inventory.Endpoint{ID: "ep-1", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
			version:  "9.9.9", wantCode: "release_index_invalid",
		},
		{
			name:     "missing artifact for arch",
			endpoint: inventory.Endpoint{ID: "ep-1", OS: "linux", Architecture: "amd64", AgentVersion: "0.4.6"},
			version:  "0.5.0", wantCode: "artifact_missing",
		},
		{
			name:     "no downgrade",
			endpoint: inventory.Endpoint{ID: "ep-1", OS: "darwin", Architecture: "arm64", AgentVersion: "0.5.0"},
			version:  "0.5.0", wantCode: "already_on_version",
		},
		{
			name:     "below min source",
			endpoint: inventory.Endpoint{ID: "ep-1", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.0"},
			version:  "0.5.0", wantCode: "below_min_source_version",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, store := newUpgradeJobHTTPServer(t, tc.endpoint)
			rec := httptest.NewRecorder()
			s.handleCreateUpgradeJob(rec, upgradeJobHTTPRequest("ep-1", `{"release_version":"`+tc.version+`"}`))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d，期望 400: %s", rec.Code, rec.Body.String())
			}
			body := rec.Body.String()
			if !strings.Contains(body, "upgrade_preflight_failed") || !strings.Contains(body, tc.wantCode) {
				t.Fatalf("响应缺少稳定预检码 %s: %s", tc.wantCode, body)
			}
			if len(store.actions) != 0 {
				t.Fatalf("预检失败不得创建 action: %+v", store.actions)
			}
		})
	}
}

func TestCreateUpgradeJobSetsActionExpiry(t *testing.T) {
	s, store := newUpgradeJobHTTPServer(t, inventory.Endpoint{
		ID: "ep-1", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6",
	})
	before := time.Now().UTC()
	rec := httptest.NewRecorder()
	s.handleCreateUpgradeJob(rec, upgradeJobHTTPRequest("ep-1", `{"release_version":"0.5.0"}`))
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d，期望 202: %s", rec.Code, rec.Body.String())
	}
	action, ok := store.actions["act-1"]
	if !ok {
		t.Fatalf("未创建 action: %+v", store.actions)
	}
	if action.ExpiresAt == nil {
		t.Fatal("人工升级 action 必须写入 expires_at")
	}
	want := before.Add(time.Hour)
	if action.ExpiresAt.Before(want.Add(-time.Minute)) || action.ExpiresAt.After(want.Add(time.Minute)) {
		t.Fatalf("expires_at = %s，期望约 %s", action.ExpiresAt, want)
	}
	if action.Reason != "0.5.0" || action.TargetID != "ep-1" {
		t.Fatalf("action = %+v", action)
	}
}

func TestCreateUpgradeJobUnknownEndpoint(t *testing.T) {
	s, _ := newUpgradeJobHTTPServer(t, inventory.Endpoint{
		ID: "ep-1", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6",
	})
	rec := httptest.NewRecorder()
	s.handleCreateUpgradeJob(rec, upgradeJobHTTPRequest("ep-404", `{"release_version":"0.5.0"}`))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d，期望 404", rec.Code)
	}
}

// compareSemver 必须忽略 v/V 前缀和空白，与 rollout/installer 的版本比较一致。
func TestCompareSemverNormalizesPrefix(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v0.5.0", "0.5.0", 0},
		{"V0.5.0", "0.5.0", 0},
		{" v0.10.0 ", "0.9.0", 1},
		{"v0.4.6", "0.5.0", -1},
	}
	for _, tc := range cases {
		if got := compareSemver(tc.a, tc.b); got != tc.want {
			t.Fatalf("compareSemver(%q,%q) = %d，期望 %d", tc.a, tc.b, got, tc.want)
		}
	}
}
