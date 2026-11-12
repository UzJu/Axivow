package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// recordingLedger is a fake platform audit-ledger appender.
type recordingLedger struct {
	events []ControlAuditEvent
	err    error
}

func (r *recordingLedger) append(_ context.Context, ev ControlAuditEvent) error {
	r.events = append(r.events, ev)
	return r.err
}

func (r *recordingLedger) byAction(action string) []ControlAuditEvent {
	var out []ControlAuditEvent
	for _, ev := range r.events {
		if ev.Event.Action == action {
			out = append(out, ev)
		}
	}
	return out
}

func TestControlPlaneActionsReachLedger(t *testing.T) {
	s := New([]byte("server-secret"))
	s.SetControlToken([]byte("ctl"))
	s.SetRequestLogStore(&fakeRequestLogs{})
	s.SetKEK([]byte(readAuditTestKEK))
	ledger := &recordingLedger{}
	s.SetLedgerAppender(ledger.append)
	h := s.Handler(testEdSigner(t))

	create := ingestRequest(t, h, "/api/v1/gateway/keys", "",
		`{"tenant_id":"t1","app_id":"app1","name":"ci","group":"g1","models":["gpt-5"],"ttl_seconds":3600}`)
	if create.Code != http.StatusCreated {
		t.Fatalf("create key = %d %s", create.Code, create.Body.String())
	}
	var created struct {
		Key struct {
			KeyID string `json:"key_id"`
			AppID string `json:"app_id"`
		} `json:"key"`
		Secret string `json:"secret"`
	}
	if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil {
		t.Fatalf("解析 create 响应: %v", err)
	}
	keyID := created.Key.KeyID

	disable := ingestRequest(t, h, "/api/v1/gateway/keys/"+keyID+"/disable", "", "")
	if disable.Code != http.StatusNoContent {
		t.Fatalf("disable key = %d %s", disable.Code, disable.Body.String())
	}

	publish := ingestRequest(t, h, "/api/v1/gateway/policy/publish", "", "")
	if publish.Code != http.StatusCreated {
		t.Fatalf("publish = %d %s", publish.Code, publish.Body.String())
	}
	var published struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(publish.Body.Bytes(), &published); err != nil {
		t.Fatalf("解析 publish 响应: %v", err)
	}

	rollback := ingestRequest(t, h, "/api/v1/gateway/policy/rollback", "", `{"revision_id":1}`)
	if rollback.Code != http.StatusCreated {
		t.Fatalf("rollback = %d %s", rollback.Code, rollback.Body.String())
	}
	var rolledBack struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(rollback.Body.Bytes(), &rolledBack); err != nil {
		t.Fatalf("解析 rollback 响应: %v", err)
	}

	ingestRequestLog(t, h, "req-1", "POST /v1 HTTP/1.1\r\n\r\nbody", "HTTP/1.1 200\r\n\r\nok")
	read := getBody(t, h, "/api/v1/gateway/request-logs/req-1")
	if read.Code != http.StatusOK || !strings.Contains(read.Body.String(), "POST /v1") {
		t.Fatalf("read request log = %d %s", read.Code, read.Body.String())
	}

	creates := ledger.byAction(ActionKeyCreate)
	if len(creates) != 1 {
		t.Fatalf("key create 事件 = %d, 期望 1", len(creates))
	}
	if ev := creates[0]; ev.Outcome != ControlOutcomeSucceeded || ev.Event.KeyID != keyID ||
		ev.Event.AppID != "app1" || ev.Event.TenantID != "t1" || ev.Event.Decision != "allow" {
		t.Fatalf("key create 事件字段错误: %+v", ev)
	}
	if !strings.HasPrefix(creates[0].Event.EventID, ActionKeyCreate+":") {
		t.Fatalf("key create event_id = %q", creates[0].Event.EventID)
	}

	disables := ledger.byAction(ActionKeyDisable)
	if len(disables) != 1 || disables[0].Outcome != ControlOutcomeSucceeded || disables[0].Event.KeyID != keyID {
		t.Fatalf("key disable 事件错误: %+v", disables)
	}

	publishes := ledger.byAction(ActionPolicyPublish)
	if len(publishes) != 1 || publishes[0].Outcome != ControlOutcomeSucceeded || publishes[0].Version != published.Version {
		t.Fatalf("policy publish 事件错误: %+v, 期望 version %q", publishes, published.Version)
	}

	rollbacks := ledger.byAction(ActionPolicyRollback)
	if len(rollbacks) != 1 || rollbacks[0].Outcome != ControlOutcomeSucceeded ||
		rollbacks[0].SourceRevisionID != 1 || rollbacks[0].Version != rolledBack.Version {
		t.Fatalf("policy rollback 事件错误: %+v", rollbacks)
	}

	reads := ledger.byAction(ActionRequestLogRead)
	if len(reads) != 1 || reads[0].Outcome != ControlOutcomeSucceeded || reads[0].Event.RequestID != "req-1" {
		t.Fatalf("read 事件错误: %+v", reads)
	}

	// Every control event must also land in gateway_audit.
	audits := listAuditEvents(t, h)
	for _, action := range []string{ActionKeyCreate, ActionKeyDisable, ActionPolicyPublish, ActionPolicyRollback, ActionRequestLogRead} {
		if got := len(actionEvents(audits, action)); got != 1 {
			t.Fatalf("gateway_audit 中 %s 事件 = %d, 期望 1", action, got)
		}
	}

	// The one-time key secret must never appear in any audited event.
	body, err := json.Marshal(ledger.events)
	if err != nil {
		t.Fatalf("序列化 ledger 事件: %v", err)
	}
	if created.Secret != "" && strings.Contains(string(body), created.Secret) {
		t.Fatal("ledger 事件泄露了 Key secret")
	}
}

func TestControlAuditDeniedOnFailure(t *testing.T) {
	s := New([]byte("server-secret"))
	s.setRevisionStore(failingRevisionStore{err: errors.New("db unavailable")})
	ledger := &recordingLedger{}
	s.SetLedgerAppender(ledger.append)
	h := s.Handler(testEdSigner(t))

	publish := ingestRequest(t, h, "/api/v1/gateway/policy/publish", "", "")
	if publish.Code != http.StatusInternalServerError {
		t.Fatalf("publish = %d %s", publish.Code, publish.Body.String())
	}
	events := ledger.byAction(ActionPolicyPublish)
	if len(events) != 1 {
		t.Fatalf("publish 事件 = %d, 期望 1", len(events))
	}
	if ev := events[0]; ev.Outcome != ControlOutcomeDenied || ev.Reason != "publish_failed" || ev.Event.Decision != "deny" {
		t.Fatalf("publish 失败事件错误: %+v", ev)
	}
	if strings.Contains(events[0].Reason, "db unavailable") {
		t.Fatal("拒绝原因泄露了存储细节")
	}

	// A key whose automatic publish fails is denied with a short reason and
	// still lands in gateway_audit.
	create := ingestRequest(t, h, "/api/v1/gateway/keys", "",
		`{"tenant_id":"t1","app_id":"app1"}`)
	if create.Code != http.StatusInternalServerError {
		t.Fatalf("create key = %d %s", create.Code, create.Body.String())
	}
	creates := ledger.byAction(ActionKeyCreate)
	if len(creates) != 1 || creates[0].Outcome != ControlOutcomeDenied || creates[0].Reason != "publish_failed" {
		t.Fatalf("key create 失败事件错误: %+v", creates)
	}
	if got := len(actionEvents(listAuditEvents(t, h), ActionKeyCreate)); got != 1 {
		t.Fatalf("gateway_audit 中 key create 事件 = %d, 期望 1", got)
	}
}

func TestLedgerFailureDoesNotBlockControlActions(t *testing.T) {
	s := New([]byte("server-secret"))
	s.SetControlToken([]byte("ctl"))
	s.SetRequestLogStore(&fakeRequestLogs{})
	s.SetKEK([]byte(readAuditTestKEK))
	ledger := &recordingLedger{err: errors.New("ledger down")}
	s.SetLedgerAppender(ledger.append)
	h := s.Handler(testEdSigner(t))

	create := ingestRequest(t, h, "/api/v1/gateway/keys", "", `{"app_id":"app1"}`)
	if create.Code != http.StatusCreated {
		t.Fatalf("ledger 失败不应阻断 key 创建: %d %s", create.Code, create.Body.String())
	}
	var created struct {
		Key struct {
			KeyID string `json:"key_id"`
		} `json:"key"`
	}
	if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil {
		t.Fatalf("解析 create 响应: %v", err)
	}
	if rec := ingestRequest(t, h, "/api/v1/gateway/keys/"+created.Key.KeyID+"/disable", "", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("ledger 失败不应阻断 key 禁用: %d %s", rec.Code, rec.Body.String())
	}
	if rec := ingestRequest(t, h, "/api/v1/gateway/policy/publish", "", ""); rec.Code != http.StatusCreated {
		t.Fatalf("ledger 失败不应阻断发布: %d %s", rec.Code, rec.Body.String())
	}
	if rec := ingestRequest(t, h, "/api/v1/gateway/policy/rollback", "", `{"revision_id":1}`); rec.Code != http.StatusCreated {
		t.Fatalf("ledger 失败不应阻断回滚: %d %s", rec.Code, rec.Body.String())
	}

	ingestRequestLog(t, h, "req-1", "POST /v1 HTTP/1.1\r\n\r\nbody", "HTTP/1.1 200\r\n\r\nok")
	read := getBody(t, h, "/api/v1/gateway/request-logs/req-1")
	if read.Code != http.StatusOK || !strings.Contains(read.Body.String(), "POST /v1") {
		t.Fatalf("ledger 失败不应阻断正文读取: %d %s", read.Code, read.Body.String())
	}
	if len(ledger.events) == 0 {
		t.Fatal("appender 未被调用，无法证明失败只记录日志")
	}
}

// TestIngestAuditDoesNotReachLedger guards the design decision that only
// control-plane actions and sensitive reads are mirrored into the platform
// ledger; the per-request ingest audit stream stays in gateway_audit.
func TestIngestAuditDoesNotReachLedger(t *testing.T) {
	s := New([]byte("server-secret"))
	s.SetControlToken([]byte("ctl"))
	s.SetRequestLogStore(&fakeRequestLogs{})
	s.SetKEK([]byte(readAuditTestKEK))
	ledger := &recordingLedger{}
	s.SetLedgerAppender(ledger.append)
	h := s.Handler(testEdSigner(t))

	// Memory mode has no gateway audit sink, so the ingest endpoint rejects the
	// batch; the request must not reach the ledger either.
	ingest := ingestRequest(t, h, "/api/v1/gateway/ingest/audit", "ctl",
		`{"items":[{"event_id":"e1","action":"allow","decision":"allow","occurred_at":"2026-11-04T00:00:00Z"}]}`)
	if ingest.Code != http.StatusServiceUnavailable {
		t.Fatalf("ingest audit = %d %s", ingest.Code, ingest.Body.String())
	}
	ingestRequestLog(t, h, "req-1", "req", "resp")
	if len(ledger.events) != 0 {
		t.Fatalf("ingest 路径不应调用 ledger appender，得到 %d 条", len(ledger.events))
	}
}
