package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
