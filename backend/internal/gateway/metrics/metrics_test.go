package metrics

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHandlerExposesCounters(t *testing.T) {
	r := New()
	r.IncRequest("openai", 200)
	r.IncRequest("openai", 200)
	r.IncDetect("pii.phone_cn", "redact")
	r.ObserveLatency("openai", 12*time.Millisecond)

	rec := httptest.NewRecorder()
	r.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	body := rec.Body.String()
	for _, want := range []string{
		`gateway_requests_total{route="openai",status="200"} 2`,
		`gateway_detections_total{rule="pii.phone_cn",action="redact"} 1`,
		`gateway_latency_ms_count{route="openai"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in:\n%s", want, body)
		}
	}
}
