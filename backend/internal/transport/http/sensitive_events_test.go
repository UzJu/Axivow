package httptransport

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

type listSensitiveStore struct {
	runtime.Store
	page   runtime.SensitiveEventPage
	filter runtime.SensitiveEventFilter
}

func (s *listSensitiveStore) ListSensitiveEvents(_ context.Context, _ string, filter runtime.SensitiveEventFilter) (runtime.SensitiveEventPage, error) {
	s.filter = filter
	return s.page, nil
}

func newListRequest(rawQuery string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sensitive-events?"+rawQuery, nil)
	return req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
		ID: "user-1", OrganizationID: "org-1",
	}}))
}

func TestSensitiveEventListPassesAgentProduct(t *testing.T) {
	store := &listSensitiveStore{page: runtime.SensitiveEventPage{
		Items: []runtime.SensitiveEvent{{
			EventID:      "evt-1",
			EndpointID:   "ep-1",
			Hostname:     "host-a",
			AgentProduct: "claude-code",
			UserID:       "501",
			Categories:   []string{"pii.email"},
			Detections: []runtime.SensitiveDetection{{
				Category: "pii.email", Field: "prompt", Count: 1,
				Spans: []runtime.SensitiveSpan{{Start: 0, End: 5}},
			}},
			Excerpts: []runtime.SensitiveExcerpt{},
		}},
		Total: 1,
		Limit: 20,
		Facets: runtime.SensitiveEventFacets{
			Categories: []runtime.SensitiveFacet{},
			Actions:    []runtime.SensitiveFacet{},
			Events:     []runtime.SensitiveFacet{{Value: "claude.tool", Count: 1}},
		},
	}}
	srv := &server{runtime: store}
	rec := httptest.NewRecorder()
	srv.handleListSensitiveEvents(rec, newListRequest("agent_product=claude-code&q=%20host-a%20"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if store.filter.AgentProduct != "claude-code" || store.filter.Search != "host-a" {
		t.Fatalf("筛选参数未传递: %#v", store.filter)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"user_id":"501"`) ||
		!strings.Contains(body, `"spans":[{"start":0,"end":5}]`) ||
		!strings.Contains(body, `"events":[{"value":"claude.tool","count":1}]`) {
		t.Fatalf("响应缺少 user_id/spans/事件 facet: %s", body)
	}
}
