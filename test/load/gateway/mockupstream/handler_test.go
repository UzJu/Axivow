package mockupstream

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMockUpstreamEmitsSSE(t *testing.T) {
	srv := New(Config{Tokens: 3, Interval: time.Millisecond})
	ts := httptest.NewServer(srv)
	defer ts.Close()
	resp, err := http.Post(ts.URL+"/v1/chat/completions", "application/json", strings.NewReader(`{"stream":true}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if got := strings.Count(string(body), "data: "); got < 4 {
		t.Fatalf("want >=4 data lines, got %d: %s", got, body)
	}
	if !strings.Contains(string(body), "[DONE]") {
		t.Fatal("missing DONE")
	}
}
