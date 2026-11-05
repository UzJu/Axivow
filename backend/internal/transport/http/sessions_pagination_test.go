package httptransport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// sessionListFake records the arguments handleListSessions passes to the
// runtime store so the transport contract can be asserted without a database.
type sessionListFake struct {
	runtime.Store
	sessions []runtime.Session
	next     string
	err      error

	gotOrg    string
	gotCursor string
	gotLimit  int
	gotFilter runtime.SessionFilter
}

func (f *sessionListFake) ListSessions(_ context.Context, orgID, cursor string, limit int, filter runtime.SessionFilter) ([]runtime.Session, string, error) {
	f.gotOrg, f.gotCursor, f.gotLimit, f.gotFilter = orgID, cursor, limit, filter
	return f.sessions, f.next, f.err
}

func (f *sessionListFake) SessionTitles(context.Context, string, []string) (map[string]runtime.SessionTitle, error) {
	return map[string]runtime.SessionTitle{}, nil
}

func listSessionsRequest(t *testing.T, rawQuery string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions"+rawQuery, nil)
	return req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
		OrganizationID: "org-1",
		Role:           identity.RoleSecurityAnalyst,
	}}))
}

func TestListSessionsRecentPassesInstanceScopeAndCursor(t *testing.T) {
	fake := &sessionListFake{
		sessions: []runtime.Session{{ID: "s8", AgentInstanceID: "claude-abc"}},
		next:     "s8",
	}
	s := &server{runtime: fake, logger: slog.Default()}
	rec := httptest.NewRecorder()
	s.handleListSessions(rec, listSessionsRequest(t,
		"?endpoint_id=e1&os_user_id=501&agent_product=claude-code&agent_instance_id=claude-abc&status=active&order=recent&cursor=s9&limit=7"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if fake.gotOrg != "org-1" {
		t.Fatalf("orgID = %q，期望 org-1", fake.gotOrg)
	}
	if fake.gotCursor != "s9" {
		t.Fatalf("cursor = %q，期望 s9", fake.gotCursor)
	}
	if fake.gotLimit != 7 {
		t.Fatalf("limit = %d，期望 7", fake.gotLimit)
	}
	want := runtime.SessionFilter{
		EndpointID:      "e1",
		OSUserID:        "501",
		AgentProduct:    "claude-code",
		AgentInstanceID: "claude-abc",
		Status:          runtime.SessionActive,
		OrderRecent:     true,
	}
	if fake.gotFilter != want {
		t.Fatalf("filter = %+v，期望 %+v", fake.gotFilter, want)
	}
	var body struct {
		Items      []runtime.Session `json:"items"`
		NextCursor *string           `json:"next_cursor"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Items) != 1 || body.Items[0].ID != "s8" {
		t.Fatalf("items = %+v", body.Items)
	}
	if body.NextCursor == nil || *body.NextCursor != "s8" {
		t.Fatalf("next_cursor = %v，期望 s8", body.NextCursor)
	}
}

func TestListSessionsDefaultOrderKeepsLegacyCursor(t *testing.T) {
	fake := &sessionListFake{sessions: []runtime.Session{{ID: "s4"}}}
	s := &server{runtime: fake, logger: slog.Default()}
	rec := httptest.NewRecorder()
	s.handleListSessions(rec, listSessionsRequest(t, "?cursor=s3"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if fake.gotCursor != "s3" {
		t.Fatalf("cursor = %q，期望 s3", fake.gotCursor)
	}
	if fake.gotLimit != 50 {
		t.Fatalf("limit = %d，期望默认 50", fake.gotLimit)
	}
	if fake.gotFilter.OrderRecent || fake.gotFilter.OSUserID != "" || fake.gotFilter.AgentInstanceID != "" {
		t.Fatalf("默认请求 filter = %+v，不应启用 recent 或实例过滤", fake.gotFilter)
	}
}

func TestListSessionsInvalidCursorReturnsBadRequest(t *testing.T) {
	fake := &sessionListFake{err: fmt.Errorf("resolve cursor: %w", runtime.ErrInvalidCursor)}
	s := &server{runtime: fake, logger: slog.Default()}
	rec := httptest.NewRecorder()
	s.handleListSessions(rec, listSessionsRequest(t, "?order=recent&cursor=not-a-uuid"))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d，期望 400: %s", rec.Code, rec.Body.String())
	}
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Code != "invalid_cursor" {
		t.Fatalf("code = %q，期望 invalid_cursor", body.Code)
	}
}

func TestListSessionsStorageErrorReturnsInternal(t *testing.T) {
	fake := &sessionListFake{err: errors.New("db down")}
	s := &server{runtime: fake, logger: slog.Default()}
	rec := httptest.NewRecorder()
	s.handleListSessions(rec, listSessionsRequest(t, "?order=recent"))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d，期望 500: %s", rec.Code, rec.Body.String())
	}
}
