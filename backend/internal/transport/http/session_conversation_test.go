package httptransport

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/conversation"
)

type fakeConversationRuntime struct {
	runtime.Store
	session         runtime.Session
	events          []runtime.StoredEvent
	eventsBySession map[string][]runtime.StoredEvent
	siblings        []runtime.Session
	siblingOrg      string
	titles          map[string]runtime.SessionTitle
	sessions        []runtime.Session
	tree            runtime.SessionTree
	gotAfter        time.Time
	gotSeq          int64
	gotLimit        int
	titleIDs        []string
	titleOrgs       []string
}

func (f *fakeConversationRuntime) GetAgentSession(_ context.Context, _, _ string) (runtime.Session, error) {
	return f.session, nil
}

func (f *fakeConversationRuntime) SessionEventsAfter(_ context.Context, _, sessionID string, afterObservedAt time.Time, afterSequence int64, limit int) ([]runtime.StoredEvent, error) {
	f.gotAfter, f.gotSeq, f.gotLimit = afterObservedAt, afterSequence, limit
	if f.eventsBySession != nil {
		return f.eventsBySession[sessionID], nil
	}
	return f.events, nil
}

func (f *fakeConversationRuntime) SessionSiblings(_ context.Context, orgID, _ string) ([]runtime.Session, error) {
	f.siblingOrg = orgID
	return f.siblings, nil
}

func (f *fakeConversationRuntime) SessionTitles(_ context.Context, orgID string, sessionIDs []string) (map[string]runtime.SessionTitle, error) {
	f.titleIDs = sessionIDs
	f.titleOrgs = append(f.titleOrgs, orgID)
	return f.titles, nil
}

func (f *fakeConversationRuntime) ListSessions(_ context.Context, _, _ string, _ int, _ runtime.SessionFilter) ([]runtime.Session, string, error) {
	return f.sessions, "", nil
}

func (f *fakeConversationRuntime) SessionTree(_ context.Context, _ string, _ int) (runtime.SessionTree, error) {
	return f.tree, nil
}

func conversationRequest(t *testing.T, role, sessionID, query string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/"+sessionID+"/conversation"+query, nil)
	req.SetPathValue("id", sessionID)
	return req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
		OrganizationID: "org-1",
		Role:           role,
	}}))
}

func TestSessionConversationProjectsBodiesForSensitiveRole(t *testing.T) {
	base := time.Date(2026, 11, 3, 22, 29, 0, 0, time.UTC)
	fake := &fakeConversationRuntime{
		session: runtime.Session{ID: "s1", AgentProduct: "claude-code"},
		events: []runtime.StoredEvent{{
			EventID: "e1", Sequence: 1, AgentProduct: "claude-code", NativeEventName: "UserPromptSubmit",
			ObservedAt: base, Normalized: json.RawMessage(`{"prompt":"nihao","prompt_id":"p1"}`),
		}},
	}
	s := &server{runtime: fake, logger: slog.Default()}
	rec := httptest.NewRecorder()
	s.handleGetSessionConversation(rec, conversationRequest(t, identity.RoleSecurityAnalyst, "s1", ""))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var page conversation.Result
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].Text != "nihao" || page.Items[0].TextState != "observed" {
		t.Fatalf("sensitive projection = %+v", page.Items)
	}
	if fake.gotLimit != conversation.MaxWindowEvents {
		t.Fatalf("event window = %d, want %d", fake.gotLimit, conversation.MaxWindowEvents)
	}
}

func TestSessionConversationMergesNativeSessionSiblings(t *testing.T) {
	base := time.Date(2026, 11, 3, 22, 29, 0, 0, time.UTC)
	fake := &fakeConversationRuntime{
		session: runtime.Session{
			ID: "s1", AgentProduct: "claude-code", NativeSessionID: "native-1", SessionIDSource: "native",
		},
		siblings: []runtime.Session{
			{ID: "s1", AgentProduct: "claude-code", NativeSessionID: "native-1", SessionIDSource: "native"},
			{ID: "s2", AgentProduct: "claude-code", NativeSessionID: "native-1", SessionIDSource: "native"},
		},
		eventsBySession: map[string][]runtime.StoredEvent{
			"s1": {{
				EventID: "e1", Sequence: 1, AgentProduct: "claude-code", NativeEventName: "UserPromptSubmit",
				ObservedAt: base, Normalized: json.RawMessage(`{"prompt":"hook prompt","prompt_id":"p1"}`),
			}},
			"s2": {{
				EventID: "e2", Sequence: 1, AgentProduct: "claude-code", NativeEventName: "ModsTurnComplete",
				ObservedAt: base.Add(time.Minute), Normalized: json.RawMessage(`{"model":"sonnet"}`),
				NativePayload: json.RawMessage(`{"payload":{"answer":"merged answer"}}`),
			}},
		},
	}
	s := &server{runtime: fake, logger: slog.Default()}
	rec := httptest.NewRecorder()
	s.handleGetSessionConversation(rec, conversationRequest(t, identity.RoleSecurityAnalyst, "s1", ""))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var page conversation.Result
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(page.Items) != 2 {
		t.Fatalf("merged items = %d, want 2: %+v", len(page.Items), page.Items)
	}
	if page.Items[0].Kind != conversation.KindUserMessage || page.Items[0].EventIDs[0] != "e1" {
		t.Fatalf("first fragment must render first: %+v", page.Items[0])
	}
	if page.Items[1].Kind != conversation.KindAssistantMessage || page.Items[1].Text != "merged answer" {
		t.Fatalf("sibling fragment must contribute the answer: %+v", page.Items[1])
	}
	if page.SessionID != "s1" || len(page.SessionIDs) != 2 || page.MergedFragments != 1 {
		t.Fatalf("merged session metadata = %+v", page)
	}
	if fake.siblingOrg != "org-1" {
		t.Fatalf("sibling lookup must stay in the caller organization, got %q", fake.siblingOrg)
	}
}

func TestSessionConversationHidesBodiesForViewer(t *testing.T) {
	base := time.Date(2026, 11, 3, 22, 29, 0, 0, time.UTC)
	fake := &fakeConversationRuntime{
		session: runtime.Session{ID: "s1", AgentProduct: "claude-code"},
		events: []runtime.StoredEvent{{
			EventID: "e1", Sequence: 1, AgentProduct: "claude-code", NativeEventName: "UserPromptSubmit",
			ObservedAt: base, Normalized: json.RawMessage(`{"prompt":"nihao","prompt_id":"p1"}`),
		}},
	}
	s := &server{runtime: fake, logger: slog.Default()}
	rec := httptest.NewRecorder()
	s.handleGetSessionConversation(rec, conversationRequest(t, identity.RoleViewer, "s1", ""))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var page conversation.Result
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].Text != "" || page.Items[0].TextState != "permission_denied" {
		t.Fatalf("viewer projection = %+v", page.Items)
	}
}

func TestSessionConversationForwardsCursor(t *testing.T) {
	at := time.Date(2026, 11, 3, 22, 29, 17, 0, time.UTC)
	cursor := conversation.EncodeCursor(at, 9)
	fake := &fakeConversationRuntime{
		session: runtime.Session{ID: "s1", AgentProduct: "claude-code"},
	}
	s := &server{runtime: fake, logger: slog.Default()}
	rec := httptest.NewRecorder()
	s.handleGetSessionConversation(rec, conversationRequest(t, identity.RoleViewer, "s1", "?cursor="+cursor+"&limit=5"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if !fake.gotAfter.Equal(at) || fake.gotSeq != 9 {
		t.Fatalf("cursor forwarded as %v/%d", fake.gotAfter, fake.gotSeq)
	}
}

func TestSessionConversationRejectsInvalidCursor(t *testing.T) {
	fake := &fakeConversationRuntime{session: runtime.Session{ID: "s1"}}
	s := &server{runtime: fake, logger: slog.Default()}
	rec := httptest.NewRecorder()
	s.handleGetSessionConversation(rec, conversationRequest(t, identity.RoleViewer, "s1", "?cursor=garbage"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
}

func TestListSessionsIncludesProjectedTitle(t *testing.T) {
	at := time.Date(2026, 11, 3, 22, 29, 0, 0, time.UTC)
	fake := &fakeConversationRuntime{
		sessions: []runtime.Session{{ID: "s1", AgentProduct: "claude-code"}},
		titles:   map[string]runtime.SessionTitle{"s1": {Text: "first prompt", PromptAt: at}},
	}
	s := &server{runtime: fake, logger: slog.Default()}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions", nil)
	req = req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{OrganizationID: "org-1", Role: identity.RoleSecurityAnalyst}}))
	rec := httptest.NewRecorder()
	s.handleListSessions(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Items []runtime.Session `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Items) != 1 || body.Items[0].Title != "first prompt" || body.Items[0].FirstPromptAt == nil {
		t.Fatalf("session title projection = %+v", body.Items)
	}
}

func TestSessionTreeIncludesProjectedTitle(t *testing.T) {
	at := time.Date(2026, 11, 3, 22, 29, 0, 0, time.UTC)
	fake := &fakeConversationRuntime{
		tree: runtime.SessionTree{Endpoints: []runtime.SessionTreeEndpoint{{
			EndpointID: "e1",
			Users: []runtime.SessionTreeUser{{
				OSUserID: "501",
				Agents: []runtime.SessionTreeAgent{{
					AgentProduct: "claude-code",
					Sessions:     []runtime.Session{{ID: "s1"}},
				}},
			}},
		}}},
		titles: map[string]runtime.SessionTitle{"s1": {Text: "tree prompt", PromptAt: at}},
	}
	s := &server{runtime: fake, logger: slog.Default()}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/tree", nil)
	req = req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{OrganizationID: "org-1", Role: identity.RoleSecurityAnalyst}}))
	rec := httptest.NewRecorder()
	s.handleSessionTree(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var tree runtime.SessionTree
	if err := json.Unmarshal(rec.Body.Bytes(), &tree); err != nil {
		t.Fatalf("decode: %v", err)
	}
	session := tree.Endpoints[0].Users[0].Agents[0].Sessions[0]
	if session.Title != "tree prompt" || session.FirstPromptAt == nil {
		t.Fatalf("session title projection = %+v", session)
	}
}

// endpoint_limit/endpoint_offset 只裁切终端行；组织级计数仍覆盖全部终端。
func TestSessionTreePagesEndpoints(t *testing.T) {
	fake := &fakeConversationRuntime{
		tree: runtime.SessionTree{
			Endpoints: []runtime.SessionTreeEndpoint{
				{EndpointID: "e1", SessionCount: 3},
				{EndpointID: "e2", SessionCount: 2},
				{EndpointID: "e3", SessionCount: 1},
			},
			TotalSessions:    6,
			CoverageGapCount: 4,
		},
	}
	s := &server{runtime: fake, logger: slog.Default()}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions/tree?endpoint_limit=1&endpoint_offset=1", nil)
	req = req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{OrganizationID: "org-1", Role: identity.RoleViewer}}))
	rec := httptest.NewRecorder()
	s.handleSessionTree(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var tree runtime.SessionTree
	if err := json.Unmarshal(rec.Body.Bytes(), &tree); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if tree.TotalEndpoints != 3 || tree.TotalSessions != 6 || tree.CoverageGapCount != 4 {
		t.Fatalf("组织级计数 = %+v", tree)
	}
	if len(tree.Endpoints) != 1 || tree.Endpoints[0].EndpointID != "e2" {
		t.Fatalf("分页后的终端 = %+v", tree.Endpoints)
	}
}

// Titles are prompt excerpts, so callers without runtime:read_sensitive must
// not receive them even though the listing itself is readable.
func TestSessionTitlesHiddenForViewer(t *testing.T) {
	fake := &fakeConversationRuntime{
		sessions: []runtime.Session{{ID: "s1", AgentProduct: "claude-code"}},
		titles:   map[string]runtime.SessionTitle{"s1": {Text: "first prompt"}},
	}
	s := &server{runtime: fake, logger: slog.Default()}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sessions", nil)
	req = req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{OrganizationID: "org-1", Role: identity.RoleViewer}}))
	rec := httptest.NewRecorder()
	s.handleListSessions(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Items []runtime.Session `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Items) != 1 || body.Items[0].Title != "" || body.Items[0].FirstPromptAt != nil {
		t.Fatalf("viewer session title projection = %+v", body.Items)
	}
	if len(fake.titleIDs) != 0 {
		t.Fatalf("viewer 不应触发标题查询: %v", fake.titleIDs)
	}
}
