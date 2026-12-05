package httptransport

import (
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

// routesAllowedBeforePasswordChange are the only endpoints reachable while a
// user still has must_change_password set.
var routesAllowedBeforePasswordChange = map[string]bool{
	"POST /api/v1/auth/change-password": true,
	"GET /api/v1/auth/me":               true,
	"POST /api/v1/auth/logout":          true,
}

func (s *server) requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 8)
		_, _ = rand.Read(buf)
		id := hex.EncodeToString(buf)
		next.ServeHTTP(w, r.WithContext(withRequestID(r.Context(), id)))
	})
}

// authenticate loads the session and user from the cookie and enforces the
// forced password-change gate. It is applied to every protected route.
//
// 带 `Authorization: Bearer axo_...` 的请求按 OpenAPI 密钥鉴权：密钥存在但
// 无效时直接 401，不回落到 Cookie；密钥请求天然跳过强制改密门槛。
func (s *server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if raw, ok := bearerToken(r.Header.Get("Authorization")); ok && strings.HasPrefix(raw, "axo_") {
			key, err := s.identity.AuthenticateOpenAPIKey(r.Context(), raw)
			if err != nil {
				writeError(w, r, http.StatusUnauthorized, "invalid_api_key", "OpenAPI 密钥无效或已失效")
				return
			}
			// last_used_at 尽力更新并节流：为空或早于 1 分钟才写库。
			now := time.Now()
			if key.LastUsedAt == nil || now.Sub(*key.LastUsedAt) > time.Minute {
				_ = s.identity.TouchOpenAPIKey(r.Context(), key.ID, now)
			}
			// 复制到独立变量后再取地址，principal 持有稳定指针。
			authenticated := key
			next.ServeHTTP(w, r.WithContext(withPrincipal(r.Context(), principal{
				User:        identity.User{OrganizationID: authenticated.OrganizationID},
				APIKey:      &authenticated,
				Permissions: append([]string(nil), authenticated.Scopes...),
			})))
			return
		}

		cookie, err := r.Cookie(sessionCookieName)
		if err != nil {
			writeError(w, r, http.StatusUnauthorized, "unauthenticated", "未登录或会话已失效")
			return
		}
		tokenHash := identity.HashToken(cookie.Value)
		sess, err := s.identity.GetSession(r.Context(), tokenHash)
		if err != nil || !sess.IsActive(time.Now()) {
			s.clearSessionCookie(w)
			writeError(w, r, http.StatusUnauthorized, "unauthenticated", "未登录或会话已失效")
			return
		}
		user, err := s.identity.GetUser(r.Context(), sess.OrgID, sess.UserID)
		if err != nil || user.Disabled {
			s.clearSessionCookie(w)
			writeError(w, r, http.StatusUnauthorized, "unauthenticated", "账号不可用")
			return
		}
		if user.MustChangePassword {
			key := r.Method + " " + r.URL.Path
			if !routesAllowedBeforePasswordChange[key] {
				writeError(w, r, http.StatusForbidden, "password_change_required", "首次登录必须先修改密码")
				return
			}
		}
		// Idle-session touch is best-effort; it must not fail the request.
		_ = s.identity.TouchSession(r.Context(), tokenHash, time.Now())

		permissions, err := s.identity.PermissionsForRole(r.Context(), sess.OrgID, user.Role)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "加载角色权限失败")
			return
		}
		if permissions == nil {
			permissions = []string{}
		}

		next.ServeHTTP(w, r.WithContext(withPrincipal(r.Context(), principal{
			User:        user,
			TokenHash:   tokenHash,
			CSRFHash:    sess.CSRFHash,
			Permissions: permissions,
		})))
	})
}

// requirePermission enforces a single permission code for the route.
func (s *server) requirePermission(perm string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := principalFrom(r.Context())
		if !ok {
			writeError(w, r, http.StatusUnauthorized, "unauthenticated", "未登录")
			return
		}
		if !p.hasPermission(perm) {
			writeError(w, r, http.StatusForbidden, "forbidden", "没有执行该操作的权限")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// rejectAPIKey forbids OpenAPI keys on routes without a permission code.
// 这些路由面向控制台会话（/auth/me、logout、change-password 等），
// 必须放在 authenticate 内层，保证 principal 已经就绪。
func (s *server) rejectAPIKey(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p, ok := principalFrom(r.Context()); ok && p.APIKey != nil {
			writeError(w, r, http.StatusForbidden, "api_key_not_allowed", "该接口仅允许控制台会话访问")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// csrfProtect verifies the X-CSRF-Token header against the session's stored
// CSRF hash for mutating requests.
func (s *server) csrfProtect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isMutatingMethod(r.Method) {
			p, ok := principalFrom(r.Context())
			if !ok {
				writeError(w, r, http.StatusUnauthorized, "unauthenticated", "未登录")
				return
			}
			// OpenAPI 密钥请求不携带 Cookie 与 X-CSRF-Token，不做 CSRF 校验。
			if p.APIKey == nil && identity.HashToken(r.Header.Get("X-CSRF-Token")) != p.CSRFHash {
				writeError(w, r, http.StatusForbidden, "invalid_csrf", "CSRF 校验失败")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func (s *server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secureCookies,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
	})
}

func (s *server) setSessionCookie(w http.ResponseWriter, token string, absolute time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secureCookies,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   int(absolute.Seconds()),
	})
}

// loginRateLimiter tracks failures per (username + source) to lock accounts
// after too many attempts within a window. State is transient and in-memory;
// it is not a persistence layer.
type loginRateLimiter struct {
	mu       sync.Mutex
	maxFail  int
	window   time.Duration
	lockFor  time.Duration
	failures map[string][]time.Time
	locks    map[string]time.Time
}

func newLoginRateLimiter(maxFail int, window, lockFor time.Duration) *loginRateLimiter {
	return &loginRateLimiter{
		maxFail:  maxFail,
		window:   window,
		lockFor:  lockFor,
		failures: make(map[string][]time.Time),
		locks:    make(map[string]time.Time),
	}
}

func (l *loginRateLimiter) locked(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	until, ok := l.locks[key]
	if !ok {
		return false
	}
	if now.After(until) {
		delete(l.locks, key)
		delete(l.failures, key)
		return false
	}
	return true
}

func (l *loginRateLimiter) recordFailure(key string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := now.Add(-l.window)
	kept := l.failures[key][:0]
	for _, ts := range l.failures[key] {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	kept = append(kept, now)
	l.failures[key] = kept
	if len(kept) >= l.maxFail {
		l.locks[key] = now.Add(l.lockFor)
		delete(l.failures, key)
	}
}

func (l *loginRateLimiter) clear(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.failures, key)
	delete(l.locks, key)
}

func loginKey(username, source string) string {
	return username + "|" + source
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
