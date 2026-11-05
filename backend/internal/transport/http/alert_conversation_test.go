package httptransport

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/conversation"
)

type fakeAlertConversationRuntime struct {
	runtime.Store
	alert           runtime.Alert
	alertOrg        string
	alertErr        error
	session         runtime.Session
	sessionErr      error
	events          []runtime.StoredEvent
	eventsBySession map[string][]runtime.StoredEvent
	siblings        []runtime.Session
	siblingOrg      string

	gotSessionID string
	gotAfter     time.Time
	gotSeq       int64
	gotLimit     int
	eventsCalled bool
}

func (f *fakeAlertConversationRuntime) GetAlert(_ context.Context, orgID, alertID string) (runtime.Alert, error) {
	if f.alertErr != nil {
		return runtime.Alert{}, f.alertErr
	}
	if f.alertOrg != "" && orgID != f.alertOrg {
		return runtime.Alert{}, runtime.ErrNotFound
	}
	if alertID != f.alert.ID {
		return runtime.Alert{}, runtime.ErrNotFound
	}
	return f.alert, nil
}

func (f *fakeAlertConversationRuntime) GetAgentSession(_ context.Context, _, sessionID string) (runtime.Session, error) {
	if f.sessionErr != nil {
		return runtime.Session{}, f.sessionErr
	}
	if sessionID != f.session.ID {
		return runtime.Session{}, runtime.ErrNotFound
	}
	return f.session, nil
}

func (f *fakeAlertConversationRuntime) SessionEventsAfter(
	_ context.Context, _, sessionID string, afterObservedAt time.Time, afterSequence int64, limit int,
) ([]runtime.StoredEvent, error) {
	f.eventsCalled = true
	f.gotSessionID = sessionID
	f.gotAfter, f.gotSeq, f.gotLimit = afterObservedAt, afterSequence, limit
	if f.eventsBySession != nil {
		return f.eventsBySession[sessionID], nil
	}
	return f.events, nil
}

func (f *fakeAlertConversationRuntime) SessionSiblings(_ context.Context, orgID, _ string) ([]runtime.Session, error) {
	f.siblingOrg = orgID
	return f.siblings, nil
}

func alertConversationRequest(t *testing.T, orgID, role, alertID, query string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/runtime/alerts/"+alertID+"/conversation"+query, nil)
	req.SetPathValue("alertID", alertID)
	return req.WithContext(withPrincipal(req.Context(), principal{User: identity.User{
		OrganizationID: orgID,
		Role:           role,
	}}))
}

type alertConversationJSON struct {
	AlertID         string                `json:"alert_id"`
	SessionID       string                `json:"session_id"`
	SessionIDs      []string              `json:"session_ids"`
	MergedFragments int                   `json:"merged_fragments"`
	Items           []conversation.Item   `json:"items"`
	NextCursor      string                `json:"next_cursor"`
	HasMore         bool                  `json:"has_more"`
	Coverage        conversation.Coverage `json:"coverage"`
	Truncated       bool                  `json:"truncated"`
	BodyAccess      string                `json:"body_access"`
	EmptyState      *struct {
		State   string `json:"state"`
		Message string `json:"message"`
	} `json:"empty_state"`
}

func decodeAlertConversation(t *testing.T, rec *httptest.ResponseRecorder) alertConversationJSON {
	t.Helper()
	var body alertConversationJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析告警会话响应: %v body=%s", err, rec.Body.String())
	}
	return body
}

func TestAlertConversationRouteIsRegistered(t *testing.T) {
	router := NewRouter(Options{
		Runtime: &fakeAlertConversationRuntime{},
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/runtime/alerts/a1/conversation", nil))
	// Matched but unauthenticated: a missing route would be 404.
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401: %s", rec.Code, rec.Body.String())
	}
}

func TestAlertConversationRequiresRuntimeReadPermission(t *testing.T) {
	fake := &fakeAlertConversationRuntime{
		alert:    runtime.Alert{ID: "a1", Scope: runtime.AlertScope{RuntimeSessionID: "s1"}},
		alertOrg: "org-1",
	}
	srv := &server{runtime: fake, logger: slog.Default()}
	rec := httptest.NewRecorder()
	// endpoint_admin has no runtime:read.
	srv.requirePermission(identity.PermRuntimeRead, http.HandlerFunc(srv.handleGetAlertConversation)).
		ServeHTTP(rec, alertConversationRequest(t, "org-1", identity.RoleEndpointAdmin, "a1", ""))

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
	if fake.eventsCalled {
		t.Fatal("无权限的请求不应读取会话事件")
	}
}

func TestAlertConversationCrossOrganizationReturnsNotFound(t *testing.T) {
	fake := &fakeAlertConversationRuntime{
		alert:    runtime.Alert{ID: "a1", Scope: runtime.AlertScope{RuntimeSessionID: "s1"}},
		alertOrg: "org-1",
	}
	srv := &server{runtime: fake, logger: slog.Default()}
	rec := httptest.NewRecorder()
	srv.handleGetAlertConversation(rec, alertConversationRequest(t, "org-2", identity.RoleSecurityAnalyst, "a1", ""))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
	if fake.eventsCalled {
		t.Fatal("跨组织请求不应读取会话事件")
	}
}

func TestAlertConversationWithoutRuntimeSessionReturnsConflict(t *testing.T) {
	fake := &fakeAlertConversationRuntime{
		alert:    runtime.Alert{ID: "a1"},
		alertOrg: "org-1",
	}
	srv := &server{runtime: fake, logger: slog.Default()}
	rec := httptest.NewRecorder()
	srv.handleGetAlertConversation(rec, alertConversationRequest(t, "org-1", identity.RoleSecurityAnalyst, "a1", ""))

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Code != "session_not_correlated" {
		t.Fatalf("错误码不符: %s err=%v", rec.Body.String(), err)
	}
	if fake.eventsCalled {
		t.Fatal("未关联会话的告警不应读取事件")
	}
}

func TestAlertConversationMissingSessionReturnsNotFound(t *testing.T) {
	fake := &fakeAlertConversationRuntime{
		alert:      runtime.Alert{ID: "a1", Scope: runtime.AlertScope{RuntimeSessionID: "gone"}},
		alertOrg:   "org-1",
		sessionErr: runtime.ErrNotFound,
	}
	srv := &server{runtime: fake, logger: slog.Default()}
	rec := httptest.NewRecorder()
	srv.handleGetAlertConversation(rec, alertConversationRequest(t, "org-1", identity.RoleSecurityAnalyst, "a1", ""))

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
}

func TestAlertConversationForwardsCursorAndReportsMore(t *testing.T) {
	base := time.Date(2026, 11, 3, 22, 29, 0, 0, time.UTC)
	cursor := conversation.EncodeCursor(base.Add(time.Minute), 9)
	fake := &fakeAlertConversationRuntime{
		alert:    runtime.Alert{ID: "a1", Scope: runtime.AlertScope{RuntimeSessionID: "s1"}},
		alertOrg: "org-1",
		session:  runtime.Session{ID: "s1", AgentProduct: "claude-code"},
	}
	srv := &server{runtime: fake, logger: slog.Default()}
	rec := httptest.NewRecorder()
	srv.handleGetAlertConversation(rec, alertConversationRequest(t, "org-1", identity.RoleViewer, "a1", "?cursor="+cursor+"&limit=5"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if !fake.gotAfter.Equal(base.Add(time.Minute)) || fake.gotSeq != 9 {
		t.Fatalf("cursor forwarded as %v/%d", fake.gotAfter, fake.gotSeq)
	}
	body := decodeAlertConversation(t, rec)
	if body.AlertID != "a1" || body.SessionID != "s1" {
		t.Fatalf("告警/会话标识错误: %+v", body)
	}
	if body.Items == nil || len(body.Items) != 0 {
		t.Fatalf("空窗口应返回空数组而不是 nil: %+v", body.Items)
	}
	if body.EmptyState == nil || body.EmptyState.State != "no_more_events" {
		t.Fatalf("空状态错误: %+v", body.EmptyState)
	}
	if body.HasMore {
		t.Fatal("空窗口不应报告 has_more")
	}
}

func TestAlertConversationTurnCutSetsNextCursorAndHasMore(t *testing.T) {
	base := time.Date(2026, 11, 3, 22, 29, 0, 0, time.UTC)
	fake := &fakeAlertConversationRuntime{
		alert:    runtime.Alert{ID: "a1", Scope: runtime.AlertScope{RuntimeSessionID: "s1"}},
		alertOrg: "org-1",
		session:  runtime.Session{ID: "s1", AgentProduct: "claude-code"},
		events: []runtime.StoredEvent{
			{
				EventID: "e1", Sequence: 1, AgentProduct: "claude-code", NativeEventName: "UserPromptSubmit",
				ObservedAt: base, Normalized: json.RawMessage(`{"prompt":"first","prompt_id":"p1"}`),
			},
			{
				EventID: "e2", Sequence: 2, AgentProduct: "claude-code", NativeEventName: "MessageDisplay",
				ObservedAt: base.Add(time.Minute), Normalized: json.RawMessage(`{}`),
				NativePayload: json.RawMessage(`{"delta":"reply","message_id":"m1"}`),
			},
			{
				EventID: "e3", Sequence: 3, AgentProduct: "claude-code", NativeEventName: "UserPromptSubmit",
				ObservedAt: base.Add(2 * time.Minute), Normalized: json.RawMessage(`{"prompt":"second","prompt_id":"p2"}`),
			},
		},
	}
	srv := &server{runtime: fake, logger: slog.Default()}
	rec := httptest.NewRecorder()
	srv.handleGetAlertConversation(rec, alertConversationRequest(t, "org-1", identity.RoleSecurityAnalyst, "a1", "?limit=1"))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	body := decodeAlertConversation(t, rec)
	users := 0
	for _, item := range body.Items {
		if item.Kind == conversation.KindUserMessage {
			users++
			if item.Text != "first" {
				t.Fatalf("第一页 user 投影错误: %+v", item)
			}
		}
	}
	if users != 1 {
		t.Fatalf("第一页应只包含一个用户回合: %+v", body.Items)
	}
	if body.NextCursor == "" || !body.HasMore {
		t.Fatalf("第二回合存在时 next_cursor/has_more 必须置位: %+v", body)
	}
	if at, seq, err := conversation.DecodeCursor(body.NextCursor); err != nil || !at.Equal(base.Add(time.Minute)) || seq != 2 {
		t.Fatalf("next_cursor 应指向最后包含的事件: %v/%d err=%v", at, seq, err)
	}
	if fake.gotLimit != conversation.MaxWindowEvents {
		t.Fatalf("event window = %d, want %d", fake.gotLimit, conversation.MaxWindowEvents)
	}
}

func TestAlertConversationMergesNativeSessionSiblings(t *testing.T) {
	base := time.Date(2026, 11, 3, 22, 29, 0, 0, time.UTC)
	fake := &fakeAlertConversationRuntime{
		alert:    runtime.Alert{ID: "a1", Scope: runtime.AlertScope{RuntimeSessionID: "s1"}},
		alertOrg: "org-1",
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
				ObservedAt: base, Normalized: json.RawMessage(`{"prompt":"alert prompt","prompt_id":"p1"}`),
			}},
			"s2": {{
				EventID: "e2", Sequence: 1, AgentProduct: "claude-code", NativeEventName: "ModsTurnComplete",
				ObservedAt: base.Add(time.Minute), Normalized: json.RawMessage(`{}`),
				NativePayload: json.RawMessage(`{"payload":{"answer":"alert answer"}}`),
			}},
		},
	}
	srv := &server{runtime: fake, logger: slog.Default()}
	rec := httptest.NewRecorder()
	srv.handleGetAlertConversation(rec, alertConversationRequest(t, "org-1", identity.RoleSecurityAnalyst, "a1", ""))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	body := decodeAlertConversation(t, rec)
	if body.SessionID != "s1" || len(body.SessionIDs) != 2 || body.MergedFragments != 1 {
		t.Fatalf("merged alert metadata = %+v", body)
	}
	if len(body.Items) != 2 || body.Items[1].Text != "alert answer" {
		t.Fatalf("alert conversation must merge sibling fragments: %+v", body.Items)
	}
	if fake.siblingOrg != "org-1" {
		t.Fatalf("sibling lookup must stay in the alert organization, got %q", fake.siblingOrg)
	}
}

func TestAlertConversationSensitiveProjection(t *testing.T) {
	base := time.Date(2026, 11, 3, 22, 29, 0, 0, time.UTC)
	events := []runtime.StoredEvent{{
		EventID: "e1", Sequence: 1, AgentProduct: "claude-code", NativeEventName: "UserPromptSubmit",
		ObservedAt: base, Normalized: json.RawMessage(`{"prompt":"nihao","prompt_id":"p1"}`),
	}}

	run := func(role string) alertConversationJSON {
		t.Helper()
		fake := &fakeAlertConversationRuntime{
			alert:    runtime.Alert{ID: "a1", Scope: runtime.AlertScope{RuntimeSessionID: "s1"}},
			alertOrg: "org-1",
			session:  runtime.Session{ID: "s1", AgentProduct: "claude-code"},
			events:   events,
		}
		srv := &server{runtime: fake, logger: slog.Default()}
		rec := httptest.NewRecorder()
		srv.handleGetAlertConversation(rec, alertConversationRequest(t, "org-1", role, "a1", ""))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status = %d: %s", role, rec.Code, rec.Body.String())
		}
		return decodeAlertConversation(t, rec)
	}

	analyst := run(identity.RoleSecurityAnalyst)
	if len(analyst.Items) != 1 || analyst.Items[0].Text != "nihao" || analyst.Items[0].TextState != conversation.TextObserved {
		t.Fatalf("有敏感权限的投影错误: %+v", analyst.Items)
	}
	if analyst.BodyAccess != alertConversationBodyFull {
		t.Fatalf("body_access = %q, want full", analyst.BodyAccess)
	}

	viewer := run(identity.RoleViewer)
	if len(viewer.Items) != 1 || viewer.Items[0].Text != "" || viewer.Items[0].TextState != conversation.TextPermissionDenied {
		t.Fatalf("无敏感权限的投影泄露正文: %+v", viewer.Items)
	}
	if viewer.BodyAccess != alertConversationBodyPermissionDenied {
		t.Fatalf("body_access = %q, want permission_denied", viewer.BodyAccess)
	}
	if viewer.Coverage.Prompt != conversation.CoveragePermissionDenied {
		t.Fatalf("coverage 应标记 permission_denied: %+v", viewer.Coverage)
	}
}

func TestAlertConversationRejectsInvalidLimit(t *testing.T) {
	for _, limit := range []string{"0", "101", "abc"} {
		fake := &fakeAlertConversationRuntime{
			alert:    runtime.Alert{ID: "a1", Scope: runtime.AlertScope{RuntimeSessionID: "s1"}},
			alertOrg: "org-1",
			session:  runtime.Session{ID: "s1"},
		}
		srv := &server{runtime: fake, logger: slog.Default()}
		rec := httptest.NewRecorder()
		srv.handleGetAlertConversation(rec, alertConversationRequest(t, "org-1", identity.RoleViewer, "a1", "?limit="+limit))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("limit=%s status = %d, want 400: %s", limit, rec.Code, rec.Body.String())
		}
	}
}
