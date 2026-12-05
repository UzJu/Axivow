package httptransport

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// fakeSessionPageRuntime embeds the runtime.Store port and implements only the
// optional page capability used by the new handlers.
type fakeSessionPageRuntime struct {
	runtime.Store

	page        runtime.SessionPageResult
	pageErr     error
	summary     runtime.SessionSummary
	summaryErr  error
	newCount    int
	newErr      error
	titles      map[string]runtime.SessionTitle
	titlesErr   error
	gotOrg      string
	gotPage     runtime.SessionPageQuery
	gotSummary  runtime.SessionSummaryQuery
	gotNewQuery runtime.NewSessionQuery
}

func (f *fakeSessionPageRuntime) ListSessionPage(_ context.Context, orgID string, query runtime.SessionPageQuery) (runtime.SessionPageResult, error) {
	f.gotOrg, f.gotPage = orgID, query
	return f.page, f.pageErr
}

func (f *fakeSessionPageRuntime) SummarizeSessions(_ context.Context, orgID string, query runtime.SessionSummaryQuery) (runtime.SessionSummary, error) {
	f.gotOrg, f.gotSummary = orgID, query
	return f.summary, f.summaryErr
}

func (f *fakeSessionPageRuntime) CountNewSessions(_ context.Context, orgID string, query runtime.NewSessionQuery) (int, error) {
	f.gotOrg, f.gotNewQuery = orgID, query
	return f.newCount, f.newErr
}

func (f *fakeSessionPageRuntime) SessionTitles(context.Context, string, []string) (map[string]runtime.SessionTitle, error) {
	return f.titles, f.titlesErr
}

func sessionPageRequest(t *testing.T, path, role string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	return req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
		OrganizationID: "org-1",
		Role:           role,
	}}))
}

func newSessionPageServer(runtimeStore runtime.Store) *server {
	return &server{runtime: runtimeStore, logger: slog.Default()}
}

func TestListSessionPageParsesQueryAndReturnsSnapshot(t *testing.T) {
	fake := &fakeSessionPageRuntime{
		page: runtime.SessionPageResult{
			Items: []runtime.SessionPageItem{{
				ID: "s2", EndpointID: "e1", AgentProduct: "codex", Status: runtime.SessionActive,
			}},
			Total:    3,
			HasNewer: true,
		},
	}
	s := newSessionPageServer(fake)
	rec := httptest.NewRecorder()
	s.handleListSessionPage(rec, sessionPageRequest(t,
		"/api/v1/sessions/page?page=2&page_size=50&as_of=2026-11-03T10:00:00Z"+
			"&from=2026-11-02T10:00:00Z&to=2026-11-03T10:00:00Z"+
			"&endpoint_id=e1&os_user_id=501&agent_product=claude-code&agent_instance_id=inst-1"+
			"&status=active&risk=gap&order=oldest&q=needle", identity.RoleSecurityAnalyst))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if fake.gotOrg != "org-1" {
		t.Fatalf("orgID = %q，期望 org-1", fake.gotOrg)
	}
	got := fake.gotPage
	if got.Page != 2 || got.PageSize != 50 || !got.OrderOldest {
		t.Fatalf("page query = %+v，期望 page=2/page_size=50/oldest", got)
	}
	if got.EndpointID != "e1" || got.OSUserID != "501" || got.AgentProduct != "claude-code" || got.AgentInstanceID != "inst-1" {
		t.Fatalf("过滤条件 = %+v", got)
	}
	if got.Status != runtime.SessionActive || got.Q != "needle" {
		t.Fatalf("status/q = %q/%q", got.Status, got.Q)
	}
	if got.Risk != "gap" {
		t.Fatalf("risk = %q，期望 gap", got.Risk)
	}
	if !got.AllowPromptSearch {
		t.Fatalf("security_analyst 应允许 prompt 搜索")
	}
	wantAsOf, _ := time.Parse(time.RFC3339Nano, "2026-11-03T10:00:00Z")
	if !got.AsOf.Equal(wantAsOf) {
		t.Fatalf("as_of = %s，期望 %s", got.AsOf, wantAsOf)
	}

	var body runtime.SessionPage
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Page != 2 || body.PageSize != 50 || body.MaxPage != runtime.MaxSessionPage {
		t.Fatalf("page envelope = %+v", body)
	}
	if body.ApproxTotal != 3 || body.PageCount != 1 || !body.HasNewer {
		t.Fatalf("counts = total %d page_count %d has_newer %v", body.ApproxTotal, body.PageCount, body.HasNewer)
	}
	if body.CountPrecision != runtime.SessionCountPrecisionExact {
		t.Fatalf("count_precision = %q，期望 exact", body.CountPrecision)
	}
	if body.QueryID == "" || body.ServerTime.IsZero() {
		t.Fatalf("query_id/server_time 未填充: %+v", body)
	}
	if len(body.Items) != 1 || body.Items[0].ProfileID == "" || body.Items[0].Fidelity == "" {
		t.Fatalf("items/profile = %+v", body.Items)
	}
}

func TestListSessionPageClampsDisplayedPageAndCapsPageCount(t *testing.T) {
	fake := &fakeSessionPageRuntime{
		page: runtime.SessionPageResult{
			Items: []runtime.SessionPageItem{{ID: "s1", AgentProduct: "claude-code"}},
			Total: 3,
			Page:  1,
		},
	}
	s := newSessionPageServer(fake)
	rec := httptest.NewRecorder()
	s.handleListSessionPage(rec, sessionPageRequest(t,
		"/api/v1/sessions/page?page=5&page_size=20", identity.RoleViewer))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body runtime.SessionPage
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Page != 1 || body.PageCount != 1 || body.Truncated {
		t.Fatalf("夹取响应 = page %d page_count %d truncated %v，期望 1/1/false",
			body.Page, body.PageCount, body.Truncated)
	}

	// Actual pages exceed max_page: page_count is capped and truncated is set.
	fake.page = runtime.SessionPageResult{Total: runtime.MaxSessionPage*20 + 1, Page: runtime.MaxSessionPage}
	rec = httptest.NewRecorder()
	s.handleListSessionPage(rec, sessionPageRequest(t,
		"/api/v1/sessions/page?page=200&page_size=20", identity.RoleViewer))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Page != runtime.MaxSessionPage || body.PageCount != runtime.MaxSessionPage || !body.Truncated {
		t.Fatalf("超最大页响应 = page %d page_count %d truncated %v，期望 200/200/true",
			body.Page, body.PageCount, body.Truncated)
	}
}

func TestListSessionPageRejectsInvalidPagingAndTimes(t *testing.T) {
	tests := []struct {
		name string
		path string
		code string
	}{
		{name: "page zero", path: "?page=0", code: "invalid_page"},
		{name: "page not a number", path: "?page=abc", code: "invalid_page"},
		{name: "page above max", path: "?page=201", code: "page_out_of_range"},
		{name: "page size not allowed", path: "?page_size=25", code: "invalid_page_size"},
		{name: "invalid as_of", path: "?as_of=not-a-time", code: "invalid_as_of"},
		{name: "invalid from", path: "?from=not-a-time", code: "invalid_range"},
		{name: "from after to", path: "?from=2026-11-04T00:00:00Z&to=2026-11-03T00:00:00Z", code: "invalid_range"},
		{name: "range over 30 days", path: "?from=2026-10-01T00:00:00Z&to=2026-11-03T00:00:00Z", code: "invalid_range"},
		{name: "invalid status", path: "?status=unknown", code: "invalid_status"},
		{name: "invalid risk", path: "?risk=unknown", code: "invalid_risk"},
		{name: "invalid order", path: "?order=random", code: "invalid_order"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeSessionPageRuntime{}
			s := newSessionPageServer(fake)
			rec := httptest.NewRecorder()
			s.handleListSessionPage(rec, sessionPageRequest(t, "/api/v1/sessions/page"+tc.path, identity.RoleSecurityAnalyst))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d，期望 400: %s", rec.Code, rec.Body.String())
			}
			var body errorBody
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if body.Code != tc.code {
				t.Fatalf("code = %q，期望 %q", body.Code, tc.code)
			}
			if fake.gotOrg != "" {
				t.Fatalf("参数校验失败后不应查询存储，org = %q", fake.gotOrg)
			}
		})
	}
}

func TestListSessionPageEmptyResultIsEmptyArray(t *testing.T) {
	fake := &fakeSessionPageRuntime{}
	s := newSessionPageServer(fake)
	rec := httptest.NewRecorder()
	s.handleListSessionPage(rec, sessionPageRequest(t, "/api/v1/sessions/page", identity.RoleViewer))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if string(raw["items"]) != "[]" {
		t.Fatalf("items = %s，期望 []", raw["items"])
	}
	if string(raw["approx_total"]) != "0" {
		t.Fatalf("approx_total = %s，期望 0", raw["approx_total"])
	}
}

func TestListSessionPageTitlesRequireSensitivePermission(t *testing.T) {
	fake := &fakeSessionPageRuntime{
		page: runtime.SessionPageResult{
			Items: []runtime.SessionPageItem{{ID: "s1", AgentProduct: "claude-code"}},
			Total: 1,
		},
		titles: map[string]runtime.SessionTitle{
			"s1": {Text: "secret prompt", PromptAt: time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)},
		},
	}

	for _, tc := range []struct {
		name      string
		role      string
		wantTitle bool
	}{
		{name: "viewer without sensitive", role: identity.RoleViewer, wantTitle: false},
		{name: "analyst with sensitive", role: identity.RoleSecurityAnalyst, wantTitle: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSessionPageServer(fake)
			rec := httptest.NewRecorder()
			s.handleListSessionPage(rec, sessionPageRequest(t, "/api/v1/sessions/page", tc.role))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
			}
			var body runtime.SessionPage
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if len(body.Items) != 1 {
				t.Fatalf("items = %+v", body.Items)
			}
			if tc.wantTitle {
				if body.Items[0].Title != "secret prompt" || body.Items[0].FirstPromptAt == nil {
					t.Fatalf("title = %+v，期望敏感角色可见", body.Items[0])
				}
			} else if body.Items[0].Title != "" || body.Items[0].FirstPromptAt != nil {
				t.Fatalf("title = %+v，无敏感权限不应返回", body.Items[0])
			}
			if fake.gotPage.AllowPromptSearch != tc.wantTitle {
				t.Fatalf("allow_prompt_search = %v，期望 %v", fake.gotPage.AllowPromptSearch, tc.wantTitle)
			}
		})
	}
}

func TestSessionSummaryReturnsExactCounts(t *testing.T) {
	fake := &fakeSessionPageRuntime{
		summary: runtime.SessionSummary{
			ApproxTotal: 9, ApproxActive: 4, ApproxEnded: 3, ApproxRisky: 2, ApproxCoverageGaps: 1,
			OnlineEndpoints: 3, TotalEndpoints: 5,
			EndpointCounts: []runtime.SessionEndpointCount{{
				EndpointID: "e1", ApproxTotal: 9, ApproxActive: 4, ApproxEnded: 3,
				ApproxRisky: 2, ApproxCoverageGaps: 1,
			}},
		},
	}
	s := newSessionPageServer(fake)
	rec := httptest.NewRecorder()
	s.handleSessionSummary(rec, sessionPageRequest(t,
		"/api/v1/sessions/summary?from=2026-11-02T10:00:00Z&to=2026-11-03T10:00:00Z"+
			"&endpoint_id=e1&os_user_id=501&agent_product=claude-code&status=active&risk=risk&q=needle",
		identity.RoleViewer))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if fake.gotOrg != "org-1" {
		t.Fatalf("orgID = %q", fake.gotOrg)
	}
	got := fake.gotSummary
	if got.EndpointID != "e1" || got.OSUserID != "501" || got.AgentProduct != "claude-code" ||
		got.Status != runtime.SessionActive || got.Risk != "risk" || got.Q != "needle" {
		t.Fatalf("summary query = %+v", got)
	}
	var body runtime.SessionSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.ApproxTotal != 9 || body.ApproxActive != 4 || body.ApproxEnded != 3 ||
		body.ApproxRisky != 2 || body.ApproxCoverageGaps != 1 ||
		body.OnlineEndpoints != 3 || body.TotalEndpoints != 5 {
		t.Fatalf("summary = %+v", body)
	}
	if len(body.EndpointCounts) != 1 || body.EndpointCounts[0].EndpointID != "e1" ||
		body.EndpointCounts[0].ApproxEnded != 3 {
		t.Fatalf("endpoint_counts = %+v", body.EndpointCounts)
	}
	if body.CountPrecision != runtime.SessionCountPrecisionExact || body.AsOf.IsZero() || body.QueryID == "" {
		t.Fatalf("summary metadata = %+v", body)
	}
	if fake.gotSummary.AllowPromptSearch {
		t.Fatalf("viewer 不应获得 prompt 搜索权限")
	}

	// The same filter propagates for a sensitive role.
	rec = httptest.NewRecorder()
	s.handleSessionSummary(rec, sessionPageRequest(t, "/api/v1/sessions/summary?q=needle", identity.RoleSecurityAnalyst))
	if rec.Code != http.StatusOK {
		t.Fatalf("analyst status = %d: %s", rec.Code, rec.Body.String())
	}
	if !fake.gotSummary.AllowPromptSearch {
		t.Fatalf("security_analyst 应允许 prompt 搜索")
	}
}

func TestNewSessionCountReturnsCountAndSnapshot(t *testing.T) {
	fake := &fakeSessionPageRuntime{newCount: 4}
	s := newSessionPageServer(fake)
	rec := httptest.NewRecorder()
	s.handleNewSessionCount(rec, sessionPageRequest(t,
		"/api/v1/sessions/new-count?since=2026-11-03T10:00:00Z&endpoint_id=e1&os_user_id=501&agent_product=claude-code",
		identity.RoleViewer))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if fake.gotOrg != "org-1" {
		t.Fatalf("orgID = %q", fake.gotOrg)
	}
	wantSince, _ := time.Parse(time.RFC3339Nano, "2026-11-03T10:00:00Z")
	if !fake.gotNewQuery.Since.Equal(wantSince) || fake.gotNewQuery.EndpointID != "e1" ||
		fake.gotNewQuery.OSUserID != "501" || fake.gotNewQuery.AgentProduct != "claude-code" {
		t.Fatalf("new query = %+v", fake.gotNewQuery)
	}
	if fake.gotNewQuery.Until.Before(fake.gotNewQuery.Since) {
		t.Fatalf("until = %s 早于 since = %s", fake.gotNewQuery.Until, fake.gotNewQuery.Since)
	}
	var body runtime.NewSessionCount
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Count != 4 || !body.Since.Equal(wantSince) || body.LatestAsOf.IsZero() {
		t.Fatalf("new count = %+v", body)
	}
}

func TestNewSessionCountRequiresSince(t *testing.T) {
	s := newSessionPageServer(&fakeSessionPageRuntime{})
	rec := httptest.NewRecorder()
	s.handleNewSessionCount(rec, sessionPageRequest(t, "/api/v1/sessions/new-count", identity.RoleViewer))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d，期望 400", rec.Code)
	}
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Code != "invalid_since" {
		t.Fatalf("code = %q，期望 invalid_since", body.Code)
	}
}

func TestSessionPageHandlersEnforcePermissionAndCapability(t *testing.T) {
	noPermission := newSessionPageServer(&fakeSessionPageRuntime{})
	rec := httptest.NewRecorder()
	noPermission.handleListSessionPage(rec, sessionPageRequest(t, "/api/v1/sessions/page", identity.RoleEndpointAdmin))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("无 runtime:read 角色 status = %d，期望 403: %s", rec.Code, rec.Body.String())
	}

	unauthenticated := httptest.NewRecorder()
	noPermission.handleListSessionPage(unauthenticated, httptest.NewRequest(http.MethodGet, "/api/v1/sessions/page", nil))
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("无主体 status = %d，期望 401", unauthenticated.Code)
	}

	// A store that only implements runtime.Store must not masquerade as an
	// empty page.
	unsupported := newSessionPageServer(struct{ runtime.Store }{})
	rec = httptest.NewRecorder()
	unsupported.handleListSessionPage(rec, sessionPageRequest(t, "/api/v1/sessions/page", identity.RoleViewer))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("不支持分页能力 status = %d，期望 503: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "unavailable") {
		t.Fatalf("body = %s", rec.Body.String())
	}
}
