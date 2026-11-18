package pipeline

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/gateway/protocol"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

// 审计 A01/A02：合法但无法完整检查的请求，在强制模式下必须拒绝；非强制模式
// 仍转发，但覆盖声明必须写明 incomplete_inspection。

// incompleteBody 是 Anthropic 的合法请求，content 为对象（无法逐 block 检查）。
const incompleteBody = `{"model":"claude","messages":[{"role":"user","content":{"text":"13800138000"}}]}`

func TestIncompleteInspectionRejectedWhenEnforced(t *testing.T) {
	in := testInspector(t, "block")
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink
	tr := &traceCapture{}
	in.SetTraceSink(tr)

	called := false
	h := in.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newRequest("http://gw/v1/messages", incompleteBody))
	stopAudit()

	if called {
		t.Fatal("不完整检查的请求不得转发")
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("code = %d，期望 400；body=%s", rec.Code, rec.Body.String())
	}
	ev := audits.single(t)
	if ev.Decision != "deny" || ev.Action != "incomplete_inspection" {
		t.Fatalf("decision/action = %q/%q", ev.Decision, ev.Action)
	}
	tc := tr.single(t)
	if !hasSpan(tc, "request_coverage", "incomplete_inspection") {
		t.Fatalf("spans = %+v", tc.Spans)
	}
}

func TestIncompleteInspectionForwardedWithoutEnforcement(t *testing.T) {
	in := testInspector(t, "alert")
	sink, audits, stopAudit := startAuditSink(t)
	in.sink = sink
	tr := &traceCapture{}
	in.SetTraceSink(tr)

	var got string
	h := in.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		w.WriteHeader(http.StatusOK)
	}))
	h.ServeHTTP(httptest.NewRecorder(), newRequest("http://gw/v1/messages", incompleteBody))
	stopAudit()

	if got != incompleteBody {
		t.Fatalf("body = %q，期望原样转发", got)
	}
	ev := audits.single(t)
	if ev.Decision != "allow" || ev.Action != "incomplete_inspection" {
		t.Fatalf("decision/action = %q/%q", ev.Decision, ev.Action)
	}
	tc := tr.single(t)
	if !hasSpan(tc, "request_coverage", "incomplete_inspection") {
		t.Fatalf("spans = %+v", tc.Spans)
	}
}

// 省略 message.type / 字符串 content / function_call_output 现在会被提取，
// 强制模式下命中规则应阻断，而不是按“没有文本”放行。
func TestResponsesShapesNowInspected(t *testing.T) {
	in := testInspector(t, "block")
	bodies := []string{
		`{"model":"m","input":[{"role":"user","content":[{"type":"input_text","text":"13800138000"}]}]}`,
		`{"model":"m","input":[{"type":"message","role":"user","content":"13800138000"}]}`,
		`{"model":"m","input":[{"type":"function_call_output","call_id":"c1","output":"13800138000"}]}`,
	}
	for _, body := range bodies {
		rec := httptest.NewRecorder()
		h := in.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			t.Fatalf("应被阻断: %s", body)
		}))
		h.ServeHTTP(rec, newRequest("http://gw/v1/responses", body))
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s -> code %d，期望 403", body, rec.Code)
		}
	}
}

// Anthropic tool_use.input 的业务字段（id/name/type）必须参与检查。
func TestAnthropicToolInputBusinessValuesInspected(t *testing.T) {
	in := testInspector(t, "block")
	body := `{"model":"m","messages":[{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"f","input":{"id":"13800138000"}}]}]}`
	rec := httptest.NewRecorder()
	h := in.Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("tool_use.input 的业务值应被阻断")
	}))
	h.ServeHTTP(rec, newRequest("http://gw/v1/messages", body))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("code = %d，期望 403", rec.Code)
	}
}

var _ = protocol.ErrIncompleteInspection
var _ = trace.Trace{}
