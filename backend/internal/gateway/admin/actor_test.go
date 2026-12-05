package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// userActorHeaders are the internal headers the Backend router sets for an
// authenticated console user.
func userActorHeaders() map[string]string {
	return map[string]string{
		ActorTypeHeader: ActorKindUser,
		ActorIDHeader:   "u-1",
		ActorNameHeader: "alice",
	}
}

// actorRequest performs a request with extra headers, standing in for the
// Backend router that owns the internal actor headers.
func actorRequest(t *testing.T, h http.Handler, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func newActorTestStore(t *testing.T) (*Store, *recordingLedger, http.Handler) {
	t.Helper()
	s := New([]byte("server-secret"))
	s.SetControlToken([]byte("ctl"))
	s.SetRequestLogStore(&fakeRequestLogs{})
	s.SetContentStore(&fakeContentStore{})
	s.SetTraces(&fakeTraceStore{})
	s.SetKEK([]byte(readAuditTestKEK))
	ledger := &recordingLedger{}
	s.SetLedgerAppender(ledger.append)
	return s, ledger, s.Handler(testEdSigner(t))
}

func TestControlAndReadAuditRecordConsoleActor(t *testing.T) {
	_, ledger, h := newActorTestStore(t)
	headers := userActorHeaders()

	create := actorRequest(t, h, http.MethodPost, "/api/v1/gateway/keys",
		`{"tenant_id":"t1","app_id":"app1"}`, headers)
	if create.Code != http.StatusCreated {
		t.Fatalf("create key = %d %s", create.Code, create.Body.String())
	}
	var created struct {
		Key struct {
			KeyID string `json:"key_id"`
		} `json:"key"`
	}
	if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil {
		t.Fatalf("解析 create 响应: %v", err)
	}
	keyID := created.Key.KeyID

	if rec := actorRequest(t, h, http.MethodPost, "/api/v1/gateway/keys/"+keyID+"/disable", "", headers); rec.Code != http.StatusNoContent {
		t.Fatalf("disable key = %d %s", rec.Code, rec.Body.String())
	}
	if rec := actorRequest(t, h, http.MethodPost, "/api/v1/gateway/policy/publish", "", headers); rec.Code != http.StatusCreated {
		t.Fatalf("publish = %d %s", rec.Code, rec.Body.String())
	}
	if rec := actorRequest(t, h, http.MethodPost, "/api/v1/gateway/policy/rollback", `{"revision_id":1}`, headers); rec.Code != http.StatusCreated {
		t.Fatalf("rollback = %d %s", rec.Code, rec.Body.String())
	}

	// The request log itself is ingested with the service token, not the actor
	// headers; only the console read carries the user.
	ingestRequestLog(t, h, "req-1", "POST /v1 HTTP/1.1\r\n\r\nbody", "HTTP/1.1 200\r\n\r\nok")
	if rec := actorRequest(t, h, http.MethodGet, "/api/v1/gateway/request-logs/req-1", "", headers); rec.Code != http.StatusOK {
		t.Fatalf("read request log = %d %s", rec.Code, rec.Body.String())
	}

	ingestTraceContent(t, h)
	if rec := actorRequest(t, h, http.MethodGet, "/api/v1/gateway/traces/t1/content", "", headers); rec.Code != http.StatusOK {
		t.Fatalf("read trace content = %d %s", rec.Code, rec.Body.String())
	}

	wantActions := []string{
		ActionKeyCreate, ActionKeyDisable, ActionPolicyPublish,
		ActionPolicyRollback, ActionRequestLogRead, ActionTraceContentRead,
	}
	for _, action := range wantActions {
		events := ledger.byAction(action)
		if len(events) != 1 {
			t.Fatalf("ledger 中 %s 事件 = %d, 期望 1", action, len(events))
		}
		ev := events[0].Event
		if ev.ActorType != ActorKindUser || ev.ActorID != "u-1" || ev.ActorName != "alice" {
			t.Fatalf("%s ledger actor = %q/%q/%q", action, ev.ActorType, ev.ActorID, ev.ActorName)
		}
	}

	// gateway_audit must carry the same attribution.
	audits := listAuditEvents(t, h)
	for _, action := range wantActions {
		events := actionEvents(audits, action)
		if len(events) != 1 {
			t.Fatalf("gateway_audit 中 %s 事件 = %d, 期望 1", action, len(events))
		}
		if ev := events[0]; ev.ActorType != ActorKindUser || ev.ActorID != "u-1" || ev.ActorName != "alice" {
			t.Fatalf("%s gateway_audit actor = %q/%q/%q", action, ev.ActorType, ev.ActorID, ev.ActorName)
		}
	}
}

func TestAuditActorStaysEmptyWithoutInternalHeaders(t *testing.T) {
	s, ledger, h := newActorTestStore(t)

	// A direct handler call (no router) and a malformed header set must not
	// claim a user actor: only user + non-empty id is accepted.
	create := ingestRequest(t, h, "/api/v1/gateway/keys", "", `{"tenant_id":"t1","app_id":"app1"}`)
	if create.Code != http.StatusCreated {
		t.Fatalf("create key = %d %s", create.Code, create.Body.String())
	}
	var created struct {
		Key struct {
			KeyID string `json:"key_id"`
		} `json:"key"`
	}
	if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil {
		t.Fatalf("解析 create 响应: %v", err)
	}
	malformed := map[string]string{
		ActorTypeHeader: "system",
		ActorIDHeader:   "spoofed",
		ActorNameHeader: "mallory",
	}
	if rec := actorRequest(t, h, http.MethodPost, "/api/v1/gateway/keys/"+created.Key.KeyID+"/disable", "", malformed); rec.Code != http.StatusNoContent {
		t.Fatalf("disable key = %d %s", rec.Code, rec.Body.String())
	}

	for _, action := range []string{ActionKeyCreate, ActionKeyDisable} {
		events := ledger.byAction(action)
		if len(events) != 1 {
			t.Fatalf("ledger 中 %s 事件 = %d, 期望 1", action, len(events))
		}
		if ev := events[0].Event; ev.ActorType != "" || ev.ActorID != "" || ev.ActorName != "" {
			t.Fatalf("%s 缺失/非法内部头时 actor = %q/%q/%q，期望空", action, ev.ActorType, ev.ActorID, ev.ActorName)
		}
	}

	// The in-memory audit ring reports the same empty actor.
	for _, ev := range s.QueryAudit("", time.Time{}, time.Time{}, 10) {
		if ev.ActorType != "" || ev.ActorName != "" {
			t.Fatalf("%s 缺失内部头时 actor = %q/%q", ev.Action, ev.ActorType, ev.ActorName)
		}
	}
}

// TestControlAuditRecordsAPIKeyActor verifies the Backend router can attribute
// gateway control actions to an authenticated OpenAPI key instead of a user.
func TestControlAuditRecordsAPIKeyActor(t *testing.T) {
	_, ledger, h := newActorTestStore(t)
	headers := map[string]string{
		ActorTypeHeader: ActorKindAPIKey,
		ActorIDHeader:   "ak-1",
		ActorNameHeader: "ci-key",
	}

	create := actorRequest(t, h, http.MethodPost, "/api/v1/gateway/keys",
		`{"tenant_id":"t1","app_id":"app1"}`, headers)
	if create.Code != http.StatusCreated {
		t.Fatalf("create key = %d %s", create.Code, create.Body.String())
	}

	events := ledger.byAction(ActionKeyCreate)
	if len(events) != 1 {
		t.Fatalf("ledger 中 %s 事件 = %d, 期望 1", ActionKeyCreate, len(events))
	}
	if ev := events[0].Event; ev.ActorType != ActorKindAPIKey || ev.ActorID != "ak-1" || ev.ActorName != "ci-key" {
		t.Fatalf("ledger actor = %q/%q/%q", ev.ActorType, ev.ActorID, ev.ActorName)
	}

	// gateway_audit must carry the same attribution.
	found := false
	for _, ev := range listAuditEvents(t, h) {
		if ev.Action != ActionKeyCreate {
			continue
		}
		found = true
		if ev.ActorType != ActorKindAPIKey || ev.ActorID != "ak-1" || ev.ActorName != "ci-key" {
			t.Fatalf("gateway_audit actor = %q/%q/%q", ev.ActorType, ev.ActorID, ev.ActorName)
		}
	}
	if !found {
		t.Fatalf("gateway_audit 缺少 %s 事件", ActionKeyCreate)
	}
}
