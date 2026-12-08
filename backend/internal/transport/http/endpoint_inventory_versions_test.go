package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/productversion"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

type reviewVersionStore struct {
	runtime.Store
	calls    int
	org      string
	endpoint string
	since    time.Time
}

func (s *reviewVersionStore) EndpointProductVersions(ctx context.Context, org, endpoint string, since time.Time) ([]productversion.Observation, error) {
	s.calls++
	s.org, s.endpoint, s.since = org, endpoint, since
	return []productversion.Observation{}, nil
}

type countedChannelCatalog struct{ calls int }

func (c *countedChannelCatalog) Channels(context.Context, string, string, map[string]bool) []productversion.Channel {
	c.calls++
	return []productversion.Channel{}
}

func TestEndpointInventoryVersionsAreOptIn(t *testing.T) {
	versions := &reviewVersionStore{}
	channels := &countedChannelCatalog{}
	s := &server{productVersions: channels, inventory: &fakeInventoryStore{endpoint: inventory.Endpoint{ID: "e1", Hostname: "host"}}, runtime: versions}
	for _, tc := range []struct {
		flag    string
		enabled bool
	}{{"", false}, {"&include_versions=false", false}, {"&include_versions=true", true}} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/endpoints/e1/inventory?include_probes=false"+tc.flag, nil)
		req.SetPathValue("id", "e1")
		req = req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{OrganizationID: "org-1"}}))
		rec := httptest.NewRecorder()
		s.handleGetEndpointInventory(rec, req)
		var body map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != 200 {
			t.Fatalf("code=%d err=%v body=%s", rec.Code, err, rec.Body.String())
		}
		for _, k := range []string{"endpoint", "assets", "coverage", "products", "probes", "discovery_scopes"} {
			if _, ok := body[k]; !ok {
				t.Fatalf("missing legacy field %s", k)
			}
		}
		for _, k := range []string{"runtime_versions", "runtime_versions_status", "channel_versions"} {
			if _, ok := body[k]; ok != tc.enabled {
				t.Fatalf("%s present=%v want=%v", k, ok, tc.enabled)
			}
		}
	}
	if channels.calls != 1 {
		t.Fatalf("channel calls=%d", channels.calls)
	}
	if versions.calls != 1 || versions.org != "org-1" || versions.endpoint != "e1" || time.Since(versions.since) < 7*24*time.Hour || time.Since(versions.since) > 7*24*time.Hour+time.Second {
		t.Fatalf("scope and window=%+v", versions)
	}
}

type orgScopedVersionInventory struct{ fakeInventoryStore }

func (f *orgScopedVersionInventory) GetEndpoint(ctx context.Context, org, id string) (inventory.Endpoint, error) {
	if org != "org-1" || id != "e1" {
		return inventory.Endpoint{}, inventory.ErrNotFound
	}
	return f.fakeInventoryStore.GetEndpoint(ctx, org, id)
}

func TestEndpointInventoryVersionsRejectsForeignOrganization(t *testing.T) {
	versions := &reviewVersionStore{}
	s := &server{inventory: &orgScopedVersionInventory{fakeInventoryStore{endpoint: inventory.Endpoint{ID: "e1"}}}, runtime: versions}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/endpoints/e1/inventory?include_versions=true", nil)
	req.SetPathValue("id", "e1")
	req = req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{OrganizationID: "org-2"}}))
	rec := httptest.NewRecorder()
	s.handleGetEndpointInventory(rec, req)
	if rec.Code != http.StatusNotFound || versions.calls != 0 {
		t.Fatalf("code %d, runtime queries %d", rec.Code, versions.calls)
	}
}

func (s *reviewVersionStore) EndpointProductVersionsPage(ctx context.Context, org, endpoint string, since, until time.Time, size int, offset int64) (productversion.Page, error) {
	s.calls++
	s.org, s.endpoint, s.since = org, endpoint, since
	return productversion.Page{Rows: []productversion.Observation{}, Total: 123, Products: []string{"codex"}}, nil
}

func TestEndpointInventoryVersionsPageKeepsWindowAndTotal(t *testing.T) {
	versions := &reviewVersionStore{}
	s := &server{inventory: &orgScopedVersionInventory{fakeInventoryStore{endpoint: inventory.Endpoint{ID: "e1"}}}, runtime: versions}
	until := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/endpoints/e1/inventory?include_probes=false&include_versions=true&runtime_versions_page=2&runtime_versions_until="+until.Format(time.RFC3339), nil)
	req.SetPathValue("id", "e1")
	req = req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{OrganizationID: "org-1"}}))
	rec := httptest.NewRecorder()
	s.handleGetEndpointInventory(rec, req)
	var body struct {
		Page runtimeVersionWindow `json:"runtime_versions_page"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != 200 {
		t.Fatalf("code=%d: %s %v", rec.Code, rec.Body, err)
	}
	if body.Page.Number != 2 || body.Page.Size != 100 || body.Page.Total != 123 || !body.Page.Until.Equal(until) || !versions.since.Equal(until.Add(-7*24*time.Hour)) || versions.org != "org-1" {
		t.Fatalf("unexpected window %+v: store %+v", body.Page, versions)
	}
}

type nativeVersionCatalog struct {
	countedChannelCatalog
	verified int
}

func (c *nativeVersionCatalog) VerifyClaudeNative(_ context.Context, os, arch, version, digest string, size int64) bool {
	c.verified++
	return os == "linux" && arch == "amd64" && version == "2.1.329" && digest == "official-file" && size == 377545232
}

func TestEndpointNativeClaudeEvidenceRequiresVerification(t *testing.T) {
	candidate := func(path, digest string) inventory.EndpointAsset {
		return inventory.EndpointAsset{AssetType: inventory.AssetTypeAgent, AgentProduct: "claude-code", Metadata: map[string]any{
			"surface": "cli", "canonical_install_path": path, "identity_source": "unverified-claude-native-layout",
			"claude_native_release_hint": "2.1.329", "claude_native_sha256": digest, "claude_native_size": float64(377545232),
			"install_observed_at": "2026-12-04T19:19:05Z", "product_version": "2.1.329",
		}}
	}
	catalog := &nativeVersionCatalog{}
	s := &server{
		inventory:       &orgScopedVersionInventory{fakeInventoryStore{endpoint: inventory.Endpoint{ID: "e1", OS: "linux", Architecture: "amd64"}}},
		assets:          &fakeInventoryAssets{assets: []inventory.EndpointAsset{candidate("/home/a/claude", "official-file"), candidate("/home/b/claude", "replacement")}},
		productVersions: catalog,
	}
	for _, tc := range []struct {
		org, query    string
		status, calls int
	}{
		{"org-1", "", 200, 0}, {"org-1", "?include_versions=false", 200, 0},
		{"org-2", "?include_versions=true", 404, 0}, {"org-1", "?include_versions=true", 200, 2},
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/endpoints/e1/inventory"+tc.query, nil)
		req.SetPathValue("id", "e1")
		req = req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{OrganizationID: tc.org}}))
		rec := httptest.NewRecorder()
		s.handleGetEndpointInventory(rec, req)
		if rec.Code != tc.status || catalog.verified != tc.calls {
			t.Fatalf("status=%d calls=%d", rec.Code, catalog.verified)
		}
		if tc.calls == 0 {
			continue
		}
		var body struct {
			Install []inventory.InstallationEvidence `json:"install_versions"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if len(body.Install) != 2 {
			t.Fatalf("installations: %+v", body.Install)
		}
		a, b := body.Install[0], body.Install[1]
		if a.Product != "claude-code" || a.Version != "2.1.329" || a.VersionSource != "claude-signed-release-manifest" ||
			a.ObservedAt == nil || a.ObservedAt.Format(time.RFC3339) != "2026-12-04T19:19:05Z" || b.Product != "unknown" || b.Version != "" || b.Location != "/home/b/claude" {
			t.Fatalf("verified and replacement installations: %+v", body.Install)
		}
	}
}

type unixLaunchVersionStore struct {
	*reviewVersionStore
	rows []productversion.Observation
}

func (s *unixLaunchVersionStore) EndpointProductVersionsPage(context.Context, string, string, time.Time, time.Time, int, int64) (productversion.Page, error) {
	return productversion.Page{Rows: append([]productversion.Observation(nil), s.rows...), Total: int64(len(s.rows))}, nil
}

func TestEndpointUnixLaunchClaimRequiresCurrentPlatformAndManifest(t *testing.T) {
	at := time.Now().UTC()
	claim := func(path, source, digest string) *productversion.LaunchClaim {
		return &productversion.LaunchClaim{Path: path, Source: source, Release: "2.1.329", Digest: digest, Size: 377545232, ObservedAt: at}
	}
	versions := &unixLaunchVersionStore{reviewVersionStore: &reviewVersionStore{}, rows: []productversion.Observation{
		{Product: "claude-code", RunID: "startup", Version: "2.1.329", LaunchClaim: claim("/first/claude", "claude-linux-proc-exe", "official-file")},
		{Product: "claude-code", RunID: "resumed", LaunchClaim: claim("/second/claude", "claude-linux-proc-exe", "official-file")},
		{Product: "claude-code", RunID: "wrong-image", LaunchClaim: claim("/replacement/claude", "claude-linux-proc-exe", "replacement")},
		{Product: "claude-code", RunID: "wrong-platform", LaunchClaim: claim("/mac/claude", "claude-macos-proc-image", "official-file")},
		{Product: "claude-code", RunID: "conflict", Version: "2.1.328", LaunchClaim: claim("/conflict/claude", "claude-linux-proc-exe", "official-file")},
	}}
	catalog := &nativeVersionCatalog{}
	s := &server{runtime: versions, productVersions: catalog,
		inventory: &orgScopedVersionInventory{fakeInventoryStore{endpoint: inventory.Endpoint{ID: "e1", OS: "linux", Architecture: "amd64"}}},
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/endpoints/e1/inventory?include_versions=true&include_probes=false&runtime_versions_page=1", nil)
	req.SetPathValue("id", "e1")
	req = req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{OrganizationID: "org-1"}}))
	rec := httptest.NewRecorder()
	s.handleGetEndpointInventory(rec, req)
	var body struct {
		Runtime []productversion.Observation `json:"runtime_versions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != 200 || len(body.Runtime) != 5 {
		t.Fatalf("status %d body %s: %v", rec.Code, rec.Body, err)
	}
	for i, want := range []string{"/first/claude", "/second/claude", "", "", ""} {
		if row := body.Runtime[i]; row.LaunchPath != want || (row.LaunchObservedAt != nil) != (want != "") || row.LaunchConflict != (row.RunID == "conflict") {
			t.Fatalf("%s: %+v", row.RunID, row)
		}
	}
	if body.Runtime[1].Version != "" || catalog.verified != 3 || strings.Contains(rec.Body.String(), "official-file") || strings.Contains(rec.Body.String(), "/replacement/claude") {
		t.Fatalf("unverified evidence escaped: %s", rec.Body)
	}
}
