package productversion

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAntigravityAndHarnessPublicManifests(t *testing.T) {
	cases := []struct{ kind, body, version string }{
		{"agy-manifest", `{"version":"1.5.25","url":"https://example.test/agy.exe","sha512":"` + strings.Repeat("a", 128) + `"}`, "1.5.25"},
		{"electron-manifest", "version: 0.2.2-rc.5\npath: https://example.test/dsh.exe\nsha512: " + base64.StdEncoding.EncodeToString(make([]byte, 64)), "0.2.2-rc.5"},
		{"electron-manifest", "version: 0.2.2\nversion: 9.9.9\n", ""},
		{"agy-manifest", `{"version":"1.5.25"}`, ""},
		{"electron-manifest", "<html>unauthorized</html>", ""},
	}
	for _, test := range cases {
		t.Run(test.kind+"/"+test.version+"/"+test.body[:8], func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/manifest" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL)
				}
				_, _ = w.Write([]byte(test.body))
			}))
			defer server.Close()
			got := NewCatalog().channel(context.Background(), source{"test", "desktop", "official", test.kind, server.URL + "/manifest"})
			if got.Version != test.version || (test.version != "" && got.Status != "confirmed") ||
				(test.version == "" && (got.Status != "unknown" || got.StatusReason != "upstream_invalid_manifest")) {
				t.Fatalf("unexpected channel %+v", got)
			}
		})
	}
	for _, c := range NewCatalog().Channels(context.Background(), "unsupported", "amd64", map[string]bool{"antigravity": true}) {
		if c.Version != "" || c.Status != "unknown" || c.StatusReason == "" {
			t.Fatalf("unexpected unverified channel: %+v", c)
		}
	}
}
