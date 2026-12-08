package admin

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"
)

// Request-log availability states reported by the metadata endpoint and used
// to explain a content-read 404. A stored row is "available"; a request whose
// audit is older than the log retention is "expired"; a recent request without
// a stored row was "not_captured"; an id with no audit evidence at all is
// "not_found".
const (
	RequestLogStateAvailable   = "available"
	RequestLogStateExpired     = "expired"
	RequestLogStateNotCaptured = "not_captured"
	RequestLogStateNotFound    = "not_found"
)

// errRequestLogDisabled reports that the deployment has no request-log store
// configured, matching the content endpoint's 503 request_log_disabled.
var errRequestLogDisabled = errors.New("request_log_disabled")

// requestLogAvailability is the metadata response. It never carries captured
// content and never writes a body-read audit.
type requestLogAvailability struct {
	RequestID     string `json:"request_id"`
	State         string `json:"state"`
	RetentionDays int    `json:"retention_days"`
	// Readable reports whether a stored row can be decrypted: content exists
	// but the gateway KEK is not configured.
	Readable bool `json:"readable"`
}

// handleRequestLogMetadata reports whether a request log can be read without
// returning it. The console calls it when a detail drawer opens so it can show
// the actual state before offering a body read.
func (s *Store) handleRequestLogMetadata(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if s.requestLogs == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "request_log_disabled"})
		return
	}
	_, stored, err := s.requestLogs.Get(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "read_failed"})
		return
	}
	state := RequestLogStateAvailable
	if !stored {
		state = s.requestLogMissState(r.Context(), id)
	}
	writeJSON(w, http.StatusOK, requestLogAvailability{
		RequestID:     id,
		State:         state,
		RetentionDays: int(s.requestLogRetention() / (24 * time.Hour)),
		Readable:      stored && len(s.kek) == 32,
	})
}

// requestLogMissReason is the error code for a content read whose row is
// missing: expired, never captured, or no evidence of the request at all.
func (s *Store) requestLogMissReason(ctx context.Context, id string) string {
	switch s.requestLogMissState(ctx, id) {
	case RequestLogStateExpired:
		return "request_log_expired"
	case RequestLogStateNotCaptured:
		return "request_log_not_captured"
	}
	return "request_log_not_found"
}

// requestLogMissState classifies a missing request log by comparing the
// request's audit time with the configured retention. Without audit evidence
// the state stays not_found instead of guessing.
func (s *Store) requestLogMissState(ctx context.Context, id string) string {
	at, found := s.requestOccurredAt(ctx, id)
	if !found {
		return RequestLogStateNotFound
	}
	if time.Since(at) > s.requestLogRetention() {
		return RequestLogStateExpired
	}
	return RequestLogStateNotCaptured
}

// requestOccurredAt returns the newest audit time associated with the request.
// PostgreSQL is consulted when configured; tests and degraded deployments fall
// back to the bounded in-memory audit ring.
func (s *Store) requestOccurredAt(ctx context.Context, id string) (time.Time, bool) {
	if s.pg != nil {
		at, found, err := s.pg.AuditOccurredAt(ctx, id)
		if err != nil {
			slog.Warn("gateway audit lookup failed", "request_id", id, "error", err)
			return time.Time{}, false
		}
		return at, found
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := len(s.audit) - 1; i >= 0; i-- {
		ev := s.audit[i]
		if ev.EventID == id || ev.RequestID == id {
			return ev.OccurredAt, true
		}
	}
	return time.Time{}, false
}
