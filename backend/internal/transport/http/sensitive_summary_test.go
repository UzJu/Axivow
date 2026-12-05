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
		Total:         3,
		EndpointCount: 1,
		Categories:    []runtime.SensitiveFacet{{Value: "pii.email", Count: 3}},
		Endpoints: []runtime.SensitiveEndpointGroup{{
			EndpointID: "ep-1", Hostname: "host-a", EventCount: 3,
			AgentProducts: []string{"claude-code"},
			Categories:    []runtime.SensitiveFacet{{Value: "pii.email", Count: 3}},
		}},
	}}
	srv := &server{runtime: store}
	rec := httptest.NewRecorder()
	srv.handleSensitiveEventSummary(rec, newSummaryRequest(
		"category=pii.email&q=%20host-a%20&from=2026-05-01T00:00:00Z&to=2026-05-02T00:00:00Z"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if store.filter.Category != "pii.email" || store.filter.Search != "host-a" {
		t.Fatalf("筛选参数未传递: %#v", store.filter)
	}
	if store.filter.From == nil || store.filter.To == nil {
		t.Fatalf("时间范围未解析: %#v", store.filter)
	}
	if !strings.Contains(rec.Body.String(), `"hostname":"host-a"`) ||
		!strings.Contains(rec.Body.String(), `"endpoint_count":1`) {
		t.Fatalf("响应缺少终端聚合: %s", rec.Body.String())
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
