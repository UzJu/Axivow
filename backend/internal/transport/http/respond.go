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
// APIKey 非空表示调用方是 OpenAPI 密钥；此时 User 只填充 OrganizationID，
// 权限判定必须使用 Permissions 精确匹配，不能回落到角色。
type principal struct {
	User        identity.User
	TokenHash   string
	CSRFHash    string
	APIKey      *identity.OpenAPIKey
	Permissions []string
}

// hasPermission 按调用方类型判定权限：API key 用 scope 精确匹配，
// 会话用户使用内置角色矩阵。
func (p principal) hasPermission(perm string) bool {
	if p.APIKey != nil {
		return p.APIKey.HasScope(perm)
	}
	return identity.HasPermission(p.User.Role, perm)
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
