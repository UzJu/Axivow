package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
	"github.com/UzJu/Axivow/backend/internal/gateway/upstream"
)

const aadTestKEK = "0123456789abcdef0123456789abcdef"

func newAADTestStore() *Store {
	s := New(nil)
	s.SetControlToken([]byte("ctl"))
	s.SetTraces(&fakeTraceStore{})
	s.SetKEK([]byte(aadTestKEK))
	return s
}

func TestProviderCredentialCiphertextBoundToProviderID(t *testing.T) {
	s := newAADTestStore()
	creds := &fakeCredStore{}
	s.SetCredentialStore(creds)
	h := s.Handler(edSigner{})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/gateway/credentials/openai", strings.NewReader(`{"credential":"sk-upstream"}`))
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT credential = %d %s", rec.Code, rec.Body.String())
	}
	if !upstream.IsV2(creds.sealed["openai"]) {
		t.Fatal("新写入的 Provider 凭证必须是 v2 格式")
	}

	// Moving the sealed blob to another provider row must not decrypt.
	creds.sealed["other"] = creds.sealed["openai"]
	moved := tokenRequest(t, h, http.MethodGet, "/api/v1/gateway/internal/credentials/other", "", "ctl")
	if moved.Code != http.StatusInternalServerError || !strings.Contains(moved.Body.String(), "open_failed") {
		t.Fatalf("换 provider 解密 = %d %s", moved.Code, moved.Body.String())
	}
	if strings.Contains(moved.Body.String(), "sk-upstream") {
		t.Fatal("解密失败时返回了明文凭证")
	}

	// The original provider still reads back fine.
	ok := tokenRequest(t, h, http.MethodGet, "/api/v1/gateway/internal/credentials/openai", "", "ctl")
	if ok.Code != http.StatusOK || !strings.Contains(ok.Body.String(), "sk-upstream") {
		t.Fatalf("原 provider 读取 = %d %s", ok.Code, ok.Body.String())
	}
}

func TestProviderCredentialReadsLegacyCiphertext(t *testing.T) {
	s := newAADTestStore()
	creds := &fakeCredStore{}
	s.SetCredentialStore(creds)
	h := s.Handler(edSigner{})

	legacy, err := upstream.Seal([]byte(aadTestKEK), []byte("sk-legacy"))
	if err != nil {
		t.Fatal(err)
	}
	creds.sealed = map[string][]byte{"openai": legacy}
	rec := tokenRequest(t, h, http.MethodGet, "/api/v1/gateway/internal/credentials/openai", "", "ctl")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "sk-legacy") {
		t.Fatalf("旧格式凭证读取 = %d %s", rec.Code, rec.Body.String())
	}
}

func TestTraceContentCiphertextBoundToTraceID(t *testing.T) {
	s := newAADTestStore()
	content := &fakeContentStore{}
	s.SetContentStore(content)
	h := s.Handler(edSigner{})

	rec := ingestRequest(t, h, "/api/v1/gateway/ingest/traces", "ctl",
		`{"items":[{"id":"t1","started_at":"2026-11-04T00:00:00Z","content":{"request":"aGVsbG8="}}]}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("trace ingest = %d %s", rec.Code, rec.Body.String())
	}
	if !upstream.IsV2(content.payload) {
		t.Fatal("新写入的 trace 正文必须是 v2 格式")
	}

	// Move the ciphertext under another trace id: the AAD no longer matches.
	content.stored = "t2"
	moved := getBody(t, h, "/api/v1/gateway/traces/t2/content")
	if moved.Code != http.StatusInternalServerError || !strings.Contains(moved.Body.String(), "content_unreadable") {
		t.Fatalf("换 trace 解密 = %d %s", moved.Code, moved.Body.String())
	}
	if strings.Contains(moved.Body.String(), "hello") {
		t.Fatal("解密失败时返回了正文")
	}

	content.stored = "t1"
	ok := getBody(t, h, "/api/v1/gateway/traces/t1/content")
	if ok.Code != http.StatusOK || !strings.Contains(ok.Body.String(), "hello") {
		t.Fatalf("原 trace 读取 = %d %s", ok.Code, ok.Body.String())
	}
}

func TestTraceContentReadsLegacyCiphertext(t *testing.T) {
	s := newAADTestStore()
	content := &fakeContentStore{}
	s.SetContentStore(content)
	h := s.Handler(edSigner{})

	payload, err := json.Marshal(trace.CapturedContent{Request: []byte("hello")})
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := upstream.Seal([]byte(aadTestKEK), payload)
	if err != nil {
		t.Fatal(err)
	}
	content.payload, content.stored, content.ok = legacy, "t1", true
	rec := getBody(t, h, "/api/v1/gateway/traces/t1/content")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "hello") {
		t.Fatalf("旧格式 trace 正文读取 = %d %s", rec.Code, rec.Body.String())
	}
}

func TestRequestLogCiphertextBoundToRequestID(t *testing.T) {
	s := newAADTestStore()
	logs := &fakeRequestLogs{}
	s.SetRequestLogStore(logs)
	h := s.Handler(edSigner{})

	rec := ingestRequest(t, h, "/api/v1/gateway/ingest/request-log", "ctl",
		`{"request_id":"req-1","request":"POST /v1 HTTP/1.1\r\n\r\nbody","response":"HTTP/1.1 200\r\n\r\nok"}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("request-log ingest = %d %s", rec.Code, rec.Body.String())
	}
	if !upstream.IsV2(logs.sealed["req-1"]) {
		t.Fatal("新写入的 request log 必须是 v2 格式")
	}

	logs.sealed["req-2"] = logs.sealed["req-1"]
	moved := getBody(t, h, "/api/v1/gateway/request-logs/req-2")
	if moved.Code != http.StatusInternalServerError || !strings.Contains(moved.Body.String(), "content_unreadable") {
		t.Fatalf("换 request id 解密 = %d %s", moved.Code, moved.Body.String())
	}
	if strings.Contains(moved.Body.String(), "POST /v1") {
		t.Fatal("解密失败时返回了正文")
	}

	ok := getBody(t, h, "/api/v1/gateway/request-logs/req-1")
	if ok.Code != http.StatusOK || !strings.Contains(ok.Body.String(), "POST /v1") {
		t.Fatalf("原 request log 读取 = %d %s", ok.Code, ok.Body.String())
	}
}

func TestRequestLogReadsLegacyCiphertext(t *testing.T) {
	s := newAADTestStore()
	logs := &fakeRequestLogs{}
	s.SetRequestLogStore(logs)
	h := s.Handler(edSigner{})

	payload, err := json.Marshal(map[string]any{"request": "POST /legacy", "response": "", "truncated": false})
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := upstream.Seal([]byte(aadTestKEK), payload)
	if err != nil {
		t.Fatal(err)
	}
	logs.sealed = map[string][]byte{"req-legacy": legacy}
	rec := getBody(t, h, "/api/v1/gateway/request-logs/req-legacy")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "POST /legacy") {
		t.Fatalf("旧格式 request log 读取 = %d %s", rec.Code, rec.Body.String())
	}
}
