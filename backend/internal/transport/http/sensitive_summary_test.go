package httptransport

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

type summaryStore struct {
	runtime.Store
	summary runtime.SensitiveEventSummary
	filter  runtime.SensitiveEventFilter
	err     error
}

func (s *summaryStore) SummarizeSensitiveEvents(_ context.Context, _ string, filter runtime.SensitiveEventFilter) (runtime.SensitiveEventSummary, error) {
	s.filter = filter
	return s.summary, s.err
}

func newSummaryRequest(rawQuery string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sensitive-events/summary?"+rawQuery, nil)
	return req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
		ID: "user-1", OrganizationID: "org-1",
	}}))
}

func TestSensitiveEventSummaryPassesFilters(t *testing.T) {
	store := &summaryStore{summary: runtime.SensitiveEventSummary{
		Total:          3,
		EndpointCount:  1,
		EndpointLimit:  10,
		EndpointOffset: 10,
		Categories:     []runtime.SensitiveFacet{{Value: "pii.email", Count: 3}},
		Endpoints: []runtime.SensitiveEndpointGroup{{
			EndpointID: "ep-1", Hostname: "host-a", EventCount: 3,
			AgentProducts: []string{"claude-code"},
			Categories:    []runtime.SensitiveFacet{{Value: "pii.email", Count: 3}},
		}},
	}}
	srv := &server{runtime: store}
	rec := httptest.NewRecorder()
	srv.handleSensitiveEventSummary(rec, newSummaryRequest(
		"category=pii.email&agent_product=claude-code&q=%20host-a%20&from=2026-05-01T00:00:00Z&to=2026-05-02T00:00:00Z&endpoint_page=2&endpoint_page_size=10"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if store.filter.Category != "pii.email" || store.filter.Search != "host-a" {
		t.Fatalf("筛选参数未传递: %#v", store.filter)
	}
	if store.filter.AgentProduct != "claude-code" {
		t.Fatalf("agent_product 未传递: %#v", store.filter)
	}
	if store.filter.EndpointLimit != 10 || store.filter.EndpointOffset != 10 {
		t.Fatalf("终端分页未换算: limit=%d offset=%d", store.filter.EndpointLimit, store.filter.EndpointOffset)
	}
	if store.filter.From == nil || store.filter.To == nil {
		t.Fatalf("时间范围未解析: %#v", store.filter)
	}
	if !strings.Contains(rec.Body.String(), `"hostname":"host-a"`) ||
		!strings.Contains(rec.Body.String(), `"endpoint_count":1`) ||
		!strings.Contains(rec.Body.String(), `"endpoint_limit":10`) ||
		!strings.Contains(rec.Body.String(), `"endpoint_offset":10`) {
		t.Fatalf("响应缺少终端聚合或分页元数据: %s", rec.Body.String())
	}
}

func TestSensitiveEventSummaryParsesEndpointPagination(t *testing.T) {
	cases := []struct {
		query                 string
		wantLimit, wantOffset int
	}{
		{"", 50, 0},
		{"endpoint_page=1&endpoint_page_size=50", 50, 0},
		{"endpoint_page=3&endpoint_page_size=10", 10, 20},
		{"endpoint_page=3&endpoint_page_size=500", 200, 400},
		{"endpoint_page=0&endpoint_page_size=-1", 50, 0},
		{"endpoint_page=abc&endpoint_page_size=xyz", 50, 0},
	}
	for _, tc := range cases {
		store := &summaryStore{}
		srv := &server{runtime: store}
		rec := httptest.NewRecorder()
		srv.handleSensitiveEventSummary(rec, newSummaryRequest(tc.query))
		if rec.Code != http.StatusOK {
			t.Fatalf("query=%q status = %d: %s", tc.query, rec.Code, rec.Body.String())
		}
		if store.filter.EndpointLimit != tc.wantLimit || store.filter.EndpointOffset != tc.wantOffset {
			t.Fatalf("query=%q: got (limit=%d, offset=%d), want (%d, %d)",
				tc.query, store.filter.EndpointLimit, store.filter.EndpointOffset, tc.wantLimit, tc.wantOffset)
		}
	}
}

func TestSensitiveEventSummarySerializesEmptySlices(t *testing.T) {
	srv := &server{runtime: &summaryStore{}}
	rec := httptest.NewRecorder()
	srv.handleSensitiveEventSummary(rec, newSummaryRequest(""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"categories":[]`) ||
		!strings.Contains(rec.Body.String(), `"endpoints":[]`) {
		t.Fatalf("空汇总应序列化为空数组: %s", rec.Body.String())
	}
}

func TestSensitiveEventSummaryRejectsInvalidTime(t *testing.T) {
	srv := &server{runtime: &summaryStore{}}
	rec := httptest.NewRecorder()
	srv.handleSensitiveEventSummary(rec, newSummaryRequest("from=yesterday"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "invalid_time") {
		t.Fatalf("错误码不符: %s", rec.Body.String())
	}
}

func TestSensitiveEventSummaryStoreError(t *testing.T) {
	srv := &server{runtime: &summaryStore{err: errors.New("boom")}}
	rec := httptest.NewRecorder()
	srv.handleSensitiveEventSummary(rec, newSummaryRequest(""))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
}
