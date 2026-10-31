package httptransport

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Neither a forged proxy header nor an unverified peer certificate can supply
// the device identity. These checks deliberately run without any database.
func TestSkillUploadRequiresVerifiedClientCertificate(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state *tls.ConnectionState
	}{
		{name: "plain HTTP"},
		{name: "unverified peer", state: &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPut, "/api/v1/agent/skill-contents/"+strings.Repeat("a", 64), strings.NewReader("untrusted"))
			req.Header.Set("Idempotency-Key", "test")
			req.Header.Set("X-Forwarded-Client-Cert", "forged")
			req.TLS = tc.state
			rec := httptest.NewRecorder()
			NewRouter(Options{}).ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("未验证客户端证书应返回 401，实际为 %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
}
