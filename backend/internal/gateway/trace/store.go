// Package trace stores trace metadata and spans for observability.
package trace

import (
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"time"
)

type Trace struct {
	ID           string    `json:"id"`
	SessionID    string    `json:"session_id"`
	AppID        string    `json:"app_id"`
	KeyID        string    `json:"key_id"`
	Provider     string    `json:"provider"`
	RouteID      string    `json:"route_id"`
	Model        string    `json:"model"`
	Status       string    `json:"status"`
	StartedAt    time.Time `json:"started_at"`
	LatencyMS    int       `json:"latency_ms"`
	TTFTMS       int       `json:"ttft_ms"`
	InputTokens  int       `json:"input_tokens"`
	OutputTokens int       `json:"output_tokens"`
	Spans        []Span    `json:"spans,omitempty"`
	Findings     []Finding `json:"findings,omitempty"`
	// Content is only populated when capture is enabled. Bodies are stored
	// redacted in gateway_trace_content, never in the trace row.
	Content *CapturedContent `json:"content,omitempty"`
}

// Finding is the detection summary attached to a trace.
type Finding struct {
	RuleID    string `json:"rule_id"`
	Detector  string `json:"detector"`
	Action    string `json:"action"`
	FieldPath string `json:"field_path,omitempty"`
	Count     int    `json:"count"`
}

// CapturedContent carries the redacted request/response bodies for a sampled
// trace. Both fields are optional.
type CapturedContent struct {
	Request  []byte `json:"request,omitempty"`
	Response []byte `json:"response,omitempty"`
}

type Span struct {
	Name       string `json:"name"`
	StartMS    int    `json:"start_ms"`
	DurationMS int    `json:"duration_ms"`
	Status     string `json:"status"`
}

type Query struct {
	From, To time.Time
	AppID    string
	Model    string
	Limit    int
	// Offset is the legacy page offset. The HTTP handler prefers Cursor when
	// both are provided; cursors avoid deep OFFSET scans on partitioned tables.
	Offset int
	// Cursor is an opaque keyset position returned as Page.NextCursor.
	Cursor string
}

// Page is one keyset-paginated result page.
type Page struct {
	Items      []Trace `json:"items"`
	NextCursor string  `json:"next_cursor"`
	HasMore    bool    `json:"has_more"`
}

// ErrInvalidCursor reports a malformed or undecodable pagination cursor.
var ErrInvalidCursor = errors.New("invalid cursor")

const cursorSeparator = "|"

// EncodeCursor serializes a keyset position (newest-first on started_at, id).
// The encoding is opaque to clients; base64url keeps it header/query safe.
func EncodeCursor(startedAt time.Time, id string) string {
	raw := startedAt.UTC().Format(time.RFC3339Nano) + cursorSeparator + id
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// DecodeCursor parses a cursor produced by EncodeCursor.
func DecodeCursor(cursor string) (time.Time, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, "", ErrInvalidCursor
	}
	at, id, ok := strings.Cut(string(raw), cursorSeparator)
	if !ok || id == "" {
		return time.Time{}, "", ErrInvalidCursor
	}
	startedAt, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return time.Time{}, "", ErrInvalidCursor
	}
	return startedAt.UTC(), id, nil
}

// maxStoreSize bounds the in-memory fallback so a deployment without
// trace.storage cannot grow without limit.
const maxStoreSize = 2000

type Store struct {
	mu     sync.RWMutex
	traces []Trace
	byID   map[string]Trace
}

func NewStore() *Store { return &Store{byID: map[string]Trace{}} }

func (s *Store) Write(t Trace) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.traces) >= maxStoreSize {
		delete(s.byID, s.traces[0].ID)
		s.traces = s.traces[1:]
	}
	s.traces = append(s.traces, t)
	s.byID[t.ID] = t
}

func (s *Store) Get(id string) (Trace, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.byID[id]
	return t, ok
}

// Query returns newest-first traces matching the filter, capped at Limit.
func (s *Store) Query(q Query) []Trace {
	limit := q.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Trace, 0, limit)
	for i := len(s.traces) - 1; i >= 0 && len(out) < limit; i-- {
		t := s.traces[i]
		if !q.From.IsZero() && t.StartedAt.Before(q.From) {
			continue
		}
		if !q.To.IsZero() && t.StartedAt.After(q.To) {
			continue
		}
		if q.AppID != "" && t.AppID != q.AppID {
			continue
		}
		if q.Model != "" && t.Model != q.Model {
			continue
		}
		out = append(out, t)
	}
	return out
}
