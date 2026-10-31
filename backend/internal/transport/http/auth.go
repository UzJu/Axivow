package httptransport

import (
	"net/http"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type loginResponse struct {
	User               userJSON `json:"user"`
	MustChangePassword bool     `json:"must_change_password"`
	CSRFToken          string   `json:"csrf_token"`
}

// issueSession creates a fresh session and returns the raw session token
// (for Set-Cookie) and the raw CSRF token (for the response).
func (s *server) issueSession(r *http.Request, user identity.User) (token, csrf string, err error) {
	ctx := r.Context()
	token, tokenHash, err := identity.NewSessionToken()
	if err != nil {
		return "", "", err
	}
	csrf, csrfHash, err := identity.NewCSRFToken()
	if err != nil {
		return "", "", err
	}
	now := time.Now()
	sess := identity.Session{
		TokenHash:   tokenHash,
		UserID:      user.ID,
		OrgID:       user.OrganizationID,
		CSRFHash:    csrfHash,
		CreatedAt:   now,
		LastSeenAt:  now,
		ExpiresAt:   now.Add(s.sessionAbsolute),
		IdleTimeout: s.sessionIdle,
	}
	if err := s.identity.CreateSession(ctx, sess); err != nil {
		return "", "", err
	}
	return token, csrf, nil
}

func (s *server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if req.Username == "" || req.Password == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少用户名或密码")
		return
	}

	key := loginKey(req.Username, clientIP(r))
	if s.limiter.locked(key, time.Now()) {
		writeError(w, r, http.StatusLocked, "account_locked", "尝试次数过多，请稍后重试")
		return
	}

	org, err := s.identity.GetOrganization(r.Context())
	if err != nil {
		writeError(w, r, http.StatusUnauthorized, "invalid_credentials", "用户名或密码错误")
		return
	}
	user, err := s.identity.GetUserByUsername(r.Context(), org.ID, req.Username)
	if err != nil || user.Disabled || !identity.VerifyPassword(user.PasswordHash, req.Password) {
		s.limiter.recordFailure(key, time.Now())
		writeError(w, r, http.StatusUnauthorized, "invalid_credentials", "用户名或密码错误")
		return
	}

	s.limiter.clear(key)
	token, csrf, err := s.issueSession(r, user)
	if err != nil {
		s.logger.Error("创建会话失败", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "登录失败")
		return
	}
	s.setSessionCookie(w, token, s.sessionAbsolute)
	writeJSON(w, http.StatusOK, loginResponse{
		User:               toUserJSON(user),
		MustChangePassword: user.MustChangePassword,
		CSRFToken:          csrf,
	})
}

func (s *server) handleLogout(w http.ResponseWriter, r *http.Request) {
	p, ok := principalFrom(r.Context())
	if ok {
		_ = s.identity.RevokeSession(r.Context(), p.TokenHash)
	}
	s.clearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
}

type meResponse struct {
	User               userJSON `json:"user"`
	Organization       orgJSON  `json:"organization"`
	Roles              []string `json:"roles"`
	Permissions        []string `json:"permissions"`
	MustChangePassword bool     `json:"must_change_password"`
	CSRFToken          string   `json:"csrf_token"`
}

type orgJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s *server) handleMe(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())

	csrf, csrfHash, err := identity.NewCSRFToken()
	if err == nil {
		if err := s.identity.SetSessionCSRF(r.Context(), p.TokenHash, csrfHash); err != nil {
			s.logger.Warn("轮换 CSRF 失败", "error", err)
		}
	} else {
		csrf = ""
	}

	org, err := s.identity.GetOrganization(r.Context())
	if err != nil {
		org = identity.Organization{}
	}

	writeJSON(w, http.StatusOK, meResponse{
		User:               toUserJSON(p.User),
		Organization:       orgJSON{ID: org.ID, Name: org.Name},
		Roles:              []string{p.User.Role},
		Permissions:        identity.PermissionsFor(p.User.Role),
		MustChangePassword: p.User.MustChangePassword,
		CSRFToken:          csrf,
	})
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (s *server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())

	var req changePasswordRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if err := identity.ValidateNewPassword(req.NewPassword); err != nil {
		writeError(w, r, http.StatusBadRequest, "weak_password", err.Error())
		return
	}
	if req.NewPassword == req.CurrentPassword {
		writeError(w, r, http.StatusBadRequest, "weak_password", "新密码不能与当前密码相同")
		return
	}
	if !identity.VerifyPassword(p.User.PasswordHash, req.CurrentPassword) {
		writeError(w, r, http.StatusUnauthorized, "invalid_credentials", "当前密码错误")
		return
	}

	newHash, err := identity.HashPassword(req.NewPassword)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "修改密码失败")
		return
	}
	if err := s.identity.SetPassword(r.Context(), p.User.OrganizationID, p.User.ID, newHash, false); err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "修改密码失败")
		return
	}
	// Revoke all existing sessions (including this one) and issue a fresh one.
	_ = s.identity.RevokeUserSessions(r.Context(), p.User.OrganizationID, p.User.ID)

	user := p.User
	user.MustChangePassword = false
	token, _, err := s.issueSession(r, user)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "修改密码失败")
		return
	}
	s.setSessionCookie(w, token, s.sessionAbsolute)
	w.WriteHeader(http.StatusNoContent)
}
