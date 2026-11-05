package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/persist"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

type tracePageJSON struct {
	Items      []trace.Trace `json:"items"`
	NextCursor string        `json:"next_cursor"`
	HasMore    bool          `json:"has_more"`
}

func TestHTTPTraceCursorPaginationPG(t *testing.T) {
	s, _, pool := newGatewayTestStore(t)
	store := persist.NewTraces(pool)
	s.SetTraces(store)
	s.SetControlToken([]byte("ctl"))
	h := s.Handler(edSigner{})

	at := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	for i, id := range []string{"a", "b", "c", "d", "e"} {
		body, _ := json.Marshal(map[string]any{
			"id": id, "started_at": at.Add(time.Duration(i) * time.Second).Format(time.RFC3339),
		})
		rec := ingestRequest(t, h, "/api/v1/gateway/ingest/traces", "ctl", `{"items":[`+string(body)+`]}`)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("ingest %s = %d %s", id, rec.Code, rec.Body.String())
		}
	}
	from := at.Add(-time.Hour).Format(time.RFC3339)
	to := at.Add(time.Hour).Format(time.RFC3339)

	var seen []string
	cursor := ""
	for page := 0; page < 10; page++ {
		path := "/api/v1/gateway/traces?from=" + from + "&to=" + to + "&limit=2"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		rec := gatewayRequest(t, h, http.MethodGet, path, "", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("page %d = %d %s", page, rec.Code, rec.Body.String())
		}
		var body tracePageJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode page: %v", err)
		}
		for _, item := range body.Items {
			seen = append(seen, item.ID)
		}
		if !body.HasMore {
			break
		}
		if body.NextCursor == "" {
			t.Fatal("has_more without next_cursor")
		}
		cursor = body.NextCursor
	}
	want := []string{"e", "d", "c", "b", "a"}
	if len(seen) != len(want) {
		t.Fatalf("paged ids = %v, want %v", seen, want)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("paged ids = %v, want %v", seen, want)
		}
	}

	bad := gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/traces?cursor=%21%21%21", "", "")
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("invalid cursor = %d %s", bad.Code, bad.Body.String())
	}
}

func TestHTTPTraceContentReadAuditedPG(t *testing.T) {
	s, _, pool := newGatewayTestStore(t)
	store := persist.NewTraces(pool)
	s.SetTraces(store)
	s.SetContentStore(store)
	s.SetKEK([]byte("0123456789abcdef0123456789abcdef"))
	s.SetControlToken([]byte("ctl"))
	h := s.Handler(edSigner{})

	rec := ingestRequest(t, h, "/api/v1/gateway/ingest/traces", "ctl",
		`{"items":[{"id":"t1","started_at":"2026-11-04T00:00:00Z","content":{"request":"aGVsbG8="}}]}`)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("ingest = %d %s", rec.Code, rec.Body.String())
	}
	got := gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/traces/t1/content", "", "")
	if got.Code != http.StatusOK {
		t.Fatalf("content = %d %s", got.Code, got.Body.String())
	}

	var action, payload string
	err := pool.QueryRow(context.Background(), `
SELECT payload->>'action', payload::text FROM gateway_audit
WHERE payload->>'action' = 'trace_content_read'`).Scan(&action, &payload)
	if err != nil {
		t.Fatalf("read audit row: %v", err)
	}
	var ev struct {
		RequestID string `json:"request_id"`
	}
	if err := json.Unmarshal([]byte(payload), &ev); err != nil {
		t.Fatal(err)
	}
	if ev.RequestID != "t1" {
		t.Fatalf("audit request_id = %q, want trace id t1", ev.RequestID)
	}
	if strings.Contains(payload, "hello") || strings.Contains(payload, "aGVsbG8") {
		t.Fatal("audit payload leaked trace content")
	}
}

func TestHTTPUsageHealthPG(t *testing.T) {
	s, _, pool := newGatewayTestStore(t)
	store := persist.NewTraces(pool)
	s.SetTraces(store)
	h := s.Handler(edSigner{})

	now := time.Now().UTC().Truncate(time.Second)
	for _, row := range []trace.Trace{
		{ID: "t1", Status: "200", StartedAt: now.Add(-2 * time.Minute), LatencyMS: 10,
			Spans: []trace.Span{{Name: "inspect", DurationMS: 3}}},
		{ID: "t2", Status: "blocked", StartedAt: now.Add(-time.Minute), LatencyMS: 20},
	} {
		if err := store.Write(context.Background(), row); err != nil {
			t.Fatal(err)
		}
	}

	rec := gatewayRequest(t, h, http.MethodGet,
		"/api/v1/gateway/usage/health?from="+now.Add(-time.Hour).Format(time.RFC3339), "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("health = %d %s", rec.Code, rec.Body.String())
	}
	var body persist.Health
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Requests != 2 || body.Pipeline.Blocked != 1 || body.Coverage.Inspected != 1 || body.Coverage.Unchecked != 1 {
		t.Fatalf("health = %+v", body)
	}
	if body.Latency.InspectAvgMS != 3 {
		t.Fatalf("inspect_avg_ms = %v", body.Latency.InspectAvgMS)
	}
}
