package admin

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
	"github.com/UzJu/Axivow/backend/internal/gateway/upstream"
)

var (
	rotationOldKEK = bytes.Repeat([]byte{0x11}, 32)
	rotationNewKEK = bytes.Repeat([]byte{0x22}, 32)
)

func newRotationTestStore(current []byte, previous ...[]byte) *Store {
	s := New(nil)
	s.SetControlToken([]byte("ctl"))
	s.SetTraces(&fakeTraceStore{})
	s.SetKEKs(current, previous...)
	return s
}

// TestKEKRotationReadsPreviousCiphertext writes a credential, trace body and
// request log under the old KEK, then installs the new KEK as current with the
// old one as previous. All three record types must still decrypt.
func TestKEKRotationReadsPreviousCiphertext(t *testing.T) {
	creds := &fakeCredStore{}
	content := &fakeContentStore{}
	logs := &fakeRequestLogs{}
	s := newRotationTestStore(rotationOldKEK)
	s.SetCredentialStore(creds)
	s.SetContentStore(content)
	s.SetRequestLogStore(logs)
	h := s.Handler(edSigner{})

	if rec := tokenRequest(t, h, http.MethodPut, "/api/v1/gateway/credentials/openai", `{"credential":"sk-rotating"}`, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("PUT credential = %d %s", rec.Code, rec.Body.String())
	}
	if rec := ingestRequest(t, h, "/api/v1/gateway/ingest/traces", "ctl",
		`{"items":[{"id":"t1","started_at":"2026-11-04T00:00:00Z","content":{"request":"aGVsbG8="}}]}`); rec.Code != http.StatusAccepted {
		t.Fatalf("trace ingest = %d %s", rec.Code, rec.Body.String())
	}
	if rec := ingestRequest(t, h, "/api/v1/gateway/ingest/request-log", "ctl",
		`{"request_id":"req-1","request":"POST /v1 HTTP/1.1\r\n\r\nbody","response":"HTTP/1.1 200\r\n\r\nok"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("request-log ingest = %d %s", rec.Code, rec.Body.String())
	}

	// Rotate: the new key seals, the old key stays available for reads.
	s.SetKEKs(rotationNewKEK, rotationOldKEK)

	if rec := tokenRequest(t, h, http.MethodGet, "/api/v1/gateway/internal/credentials/openai", "", "ctl"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "sk-rotating") {
		t.Fatalf("轮换后凭证读取 = %d %s", rec.Code, rec.Body.String())
	}
	if rec := getBody(t, h, "/api/v1/gateway/traces/t1/content"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "hello") {
		t.Fatalf("轮换后 trace 正文读取 = %d %s", rec.Code, rec.Body.String())
	}
	if rec := getBody(t, h, "/api/v1/gateway/request-logs/req-1"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "POST /v1") {
		t.Fatalf("轮换后请求记录读取 = %d %s", rec.Code, rec.Body.String())
	}
}

// TestKEKRotationSealsWithCurrentOnly verifies that removing the previous KEK
// keeps current-key ciphertext readable and does not affect new writes.
func TestKEKRotationSealsWithCurrentOnly(t *testing.T) {
	creds := &fakeCredStore{}
	s := newRotationTestStore(rotationNewKEK, rotationOldKEK)
	s.SetCredentialStore(creds)
	h := s.Handler(edSigner{})

	if rec := tokenRequest(t, h, http.MethodPut, "/api/v1/gateway/credentials/openai", `{"credential":"sk-current"}`, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("PUT credential = %d %s", rec.Code, rec.Body.String())
	}
	sealed := creds.sealed["openai"]
	if !upstream.IsV2(sealed) {
		t.Fatal("轮换期间新写入的凭证必须是 v2 格式")
	}
	if _, err := upstream.OpenWithAAD(rotationNewKEK, sealed, upstream.CredentialAAD("openai")); err != nil {
		t.Fatalf("新写入必须用 current KEK 加密: %v", err)
	}
	if _, err := upstream.OpenWithAAD(rotationOldKEK, sealed, upstream.CredentialAAD("openai")); err == nil {
		t.Fatal("新写入不应能用 previous KEK 解密")
	}

	// Rotation complete: drop the previous key.
	s.SetKEKs(rotationNewKEK)
	if rec := tokenRequest(t, h, http.MethodGet, "/api/v1/gateway/internal/credentials/openai", "", "ctl"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "sk-current") {
		t.Fatalf("移除 previous 后凭证读取 = %d %s", rec.Code, rec.Body.String())
	}
}

// TestKEKRotationKeepsAADBinding ensures the rotation key list does not weaken
// the per-record AAD binding.
func TestKEKRotationKeepsAADBinding(t *testing.T) {
	creds := &fakeCredStore{}
	content := &fakeContentStore{}
	s := newRotationTestStore(rotationOldKEK)
	s.SetCredentialStore(creds)
	s.SetContentStore(content)
	h := s.Handler(edSigner{})

	tokenRequest(t, h, http.MethodPut, "/api/v1/gateway/credentials/openai", `{"credential":"sk-bound"}`, "")
	ingestRequest(t, h, "/api/v1/gateway/ingest/traces", "ctl",
		`{"items":[{"id":"t1","started_at":"2026-11-04T00:00:00Z","content":{"request":"aGVsbG8="}}]}`)
	s.SetKEKs(rotationNewKEK, rotationOldKEK)

	creds.sealed["other"] = creds.sealed["openai"]
	moved := tokenRequest(t, h, http.MethodGet, "/api/v1/gateway/internal/credentials/other", "", "ctl")
	if moved.Code != http.StatusInternalServerError || !strings.Contains(moved.Body.String(), "open_failed") {
		t.Fatalf("轮换后换 provider 解密 = %d %s", moved.Code, moved.Body.String())
	}
	if strings.Contains(moved.Body.String(), "sk-bound") {
		t.Fatal("解密失败时返回了明文凭证")
	}

	content.stored = "t2"
	movedTrace := getBody(t, h, "/api/v1/gateway/traces/t2/content")
	if movedTrace.Code != http.StatusInternalServerError || !strings.Contains(movedTrace.Body.String(), "content_unreadable") {
		t.Fatalf("轮换后换 trace 解密 = %d %s", movedTrace.Code, movedTrace.Body.String())
	}
	if strings.Contains(movedTrace.Body.String(), "hello") {
		t.Fatal("解密失败时返回了 trace 正文")
	}
}

// TestKEKRotationReadsLegacyCiphertextFromPreviousKey covers upgrade-era JSON
// envelopes sealed with the old KEK after the current key changed.
func TestKEKRotationReadsLegacyCiphertextFromPreviousKey(t *testing.T) {
	content := &fakeContentStore{}
	s := newRotationTestStore(rotationNewKEK, rotationOldKEK)
	s.SetContentStore(content)
	h := s.Handler(edSigner{})

	payload, err := json.Marshal(trace.CapturedContent{Request: []byte("legacy-body")})
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := upstream.Seal(rotationOldKEK, payload)
	if err != nil {
		t.Fatal(err)
	}
	content.payload, content.stored, content.ok = legacy, "t-legacy", true

	rec := getBody(t, h, "/api/v1/gateway/traces/t-legacy/content")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "legacy-body") {
		t.Fatalf("旧格式正文在轮换后读取 = %d %s", rec.Code, rec.Body.String())
	}
}
