package proxy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/gateway/config"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
)

func TestStrictModeBuffersAndRedacts(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"content":"call 13800138000"}`))
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	rt, _ := routing.New([]routing.Route{{
		Hosts: []string{"gw.local"}, Paths: []string{"/v1"}, Provider: "p", StreamingProfile: "strict",
	}})
	c := redactCompiled(t)
	h := HandlerWithOptions(rt, func(string) (*url.URL, bool) { return u, true }, NewTransport(config.Timeouts{}, config.Limits{}), Options{
		StrictMax: 1 << 20,
		Strict: func(b []byte) ([]byte, bool, error) {
			s := string(b)
			return []byte(c.Redact(s, c.ScanText(s, "response"))), false, nil
		},
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://gw.local/v1/chat", nil))
	body, _ := io.ReadAll(rec.Result().Body)
	if strings.Contains(string(body), "13800138000") {
		t.Fatalf("strict leaked: %s", body)
	}
	if !strings.Contains(string(body), "[[PII_PHONE_CN]]") {
		t.Fatalf("strict not redacted: %s", body)
	}
}
