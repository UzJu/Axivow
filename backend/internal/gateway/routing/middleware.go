package routing

import (
	"context"
	"net/http"
)

type ctxKey struct{}

// WithRoute stores the matched route in the request context.
func WithRoute(ctx context.Context, r Route) context.Context {
	return context.WithValue(ctx, ctxKey{}, r)
}

// FromContext returns the matched route, if any.
func FromContext(ctx context.Context) (Route, bool) {
	r, ok := ctx.Value(ctxKey{}).(Route)
	return r, ok
}

// Matcher resolves a route for a request.
type Matcher interface {
	Match(host, path string) (Route, bool)
}

// Middleware resolves the route before authentication so per-route auth modes
// (virtual key vs pass-through) can be applied. Unmatched requests continue
// without a route and are rejected downstream as usual.
func Middleware(m Matcher, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if route, ok := m.Match(r.Host, r.URL.Path); ok {
			r = r.WithContext(WithRoute(r.Context(), route))
		}
		next.ServeHTTP(w, r)
	})
}
