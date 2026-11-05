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

func TestQueueDroppedGauge(t *testing.T) {
	r := New()
	r.IncRequest("openai", 200)
	r.SetQueueDropped(QueueCapture, 3)
	r.SetQueueDropped(QueueAudit, 7)
	r.SetQueueDropped(QueueCapture, 9) // last sample wins

	rec := httptest.NewRecorder()
	r.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	body := rec.Body.String()
	for _, want := range []string{
		"# HELP gateway_queue_dropped_total",
		"# TYPE gateway_queue_dropped_total gauge",
		`gateway_queue_dropped_total{queue="capture"} 9`,
		`gateway_queue_dropped_total{queue="trace"} 0`,
		`gateway_queue_dropped_total{queue="events"} 0`,
		`gateway_queue_dropped_total{queue="audit"} 7`,
		`gateway_requests_total{route="openai",status="200"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in:\n%s", want, body)
		}
	}
}

func TestQueueDroppedIncludesUnknownQueue(t *testing.T) {
	r := New()
	r.SetQueueDropped("custom", 5)

	rec := httptest.NewRecorder()
	r.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	if body := rec.Body.String(); !strings.Contains(body, `gateway_queue_dropped_total{queue="custom"} 5`) {
		t.Fatalf("missing custom queue in:\n%s", body)
	}
}
