package httptransport

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

// sessionCookieName matches the OpenAPI sessionCookie security scheme.
const sessionCookieName = "axivow_session"

// principal is the authenticated caller placed in the request context.
type principal struct {
	User      identity.User
	TokenHash string
	CSRFHash  string
}

type ctxKey int

const (
	principalKey ctxKey = iota
	requestIDKey
)

func withPrincipal(ctx context.Context, p principal) context.Context {
	return context.WithValue(ctx, principalKey, p)
}

func principalFrom(ctx context.Context) (principal, bool) {
	p, ok := ctx.Value(principalKey).(principal)
	return p, ok
}

func withRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey, id)
}

func requestIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey).(string)
	return id
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type errorBody struct {
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	RequestID string         `json:"request_id"`
	Details   map[string]any `json:"details,omitempty"`
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	writeJSON(w, status, errorBody{Code: code, Message: message, RequestID: requestIDFrom(r.Context())})
}

// writeList writes the cursor-paginated envelope {items, next_cursor}.
func writeList(w http.ResponseWriter, items any, nextCursor string) {
	var cursor any
	if nextCursor != "" {
		cursor = nextCursor
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": cursor})
}

// writeListWithTotal also reports the unpaged match count so cursor-paged
// consoles can show "total" next to prev/next navigation.
func writeListWithTotal(w http.ResponseWriter, items any, nextCursor string, total int) {
	var cursor any
	if nextCursor != "" {
		cursor = nextCursor
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"next_cursor": cursor,
		"total":       total,
	})
}

// decodeJSON decodes a bounded JSON request body, rejecting unknown fields.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}
