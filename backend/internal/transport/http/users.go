package httptransport

import (
	"crypto/rand"
	"errors"
	"math/big"
	"net/http"
	"strconv"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

// userJSON is the OpenAPI User schema (password hash never serialized).
type userJSON struct {
	ID                 string     `json:"id"`
	Username           string     `json:"username"`
	DisplayName        string     `json:"display_name"`
	Role               string     `json:"role"`
	Disabled           bool       `json:"disabled"`
	MustChangePassword bool       `json:"must_change_password"`
	LastLoginAt        *time.Time `json:"last_login_at"`
	CreatedAt          time.Time  `json:"created_at"`
}

func toUserJSON(u identity.User) userJSON {
	return userJSON{
		ID:                 u.ID,
		Username:           u.Username,
		DisplayName:        u.DisplayName,
		Role:               u.Role,
		Disabled:           u.Disabled,
		MustChangePassword: u.MustChangePassword,
		LastLoginAt:        u.LastLoginAt,
		CreatedAt:          u.CreatedAt,
	}
}

func (s *server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	query := r.URL.Query()
	if query.Has("page") || query.Has("page_size") || query.Has("query") ||
		query.Has("role") || query.Has("status") {
		s.listUsersPage(w, r, p.User.OrganizationID)
		return
	}
	// Legacy cursor mode keeps references and older clients working.
	cursor := query.Get("cursor")
	limit := parseLimit(r)
	users, next, err := s.identity.ListUsers(r.Context(), p.User.OrganizationID, cursor, limit)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询用户失败")
		return
	}
	out := make([]userJSON, 0, len(users))
	for _, u := range users {
		out = append(out, toUserJSON(u))
	}
	writeList(w, out, next)
}

type userSummaryJSON struct {
	Total           int `json:"total"`
	Enabled         int `json:"enabled"`
	PendingPassword int `json:"pending_password"`
}

type userPageJSON struct {
	Items    []userJSON      `json:"items"`
	Total    int             `json:"total"`
	Page     int             `json:"page"`
	PageSize int             `json:"page_size"`
	Summary  userSummaryJSON `json:"summary"`
}

// parseUserPageSize accepts the console's page sizes; anything else falls
// back to the default 20.
func parseUserPageSize(raw string) int {
	switch raw {
	case "50":
		return 50
	case "100":
		return 100
	default:
		return 20
	}
}

func (s *server) listUsersPage(w http.ResponseWriter, r *http.Request, orgID string) {
	query := r.URL.Query()
	status := query.Get("status")
	if status != "" && status != "active" && status != "disabled" {
		writeError(w, r, http.StatusBadRequest, "invalid_status", "status 只允许 active 或 disabled")
		return
	}
	role := query.Get("role")
	if role != "" {
		exists, err := s.identity.RoleExists(r.Context(), orgID, role)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "查询角色失败")
			return
		}
		if !exists {
			writeError(w, r, http.StatusBadRequest, "invalid_role", "角色无效")
			return
		}
	}
	page := parsePage(r)
	pageSize := parseUserPageSize(query.Get("page_size"))
	users, total, summary, err := s.identity.ListUsersPage(r.Context(), orgID, identity.UserListFilter{
		Query:  query.Get("query"),
		Role:   role,
		Status: status,
	}, page, pageSize)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询用户失败")
		return
	}
	out := make([]userJSON, 0, len(users))
	for _, u := range users {
		out = append(out, toUserJSON(u))
	}
	writeJSON(w, http.StatusOK, userPageJSON{
		Items:    out,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
		Summary: userSummaryJSON{
			Total:           summary.Total,
			Enabled:         summary.Enabled,
			PendingPassword: summary.PendingPassword,
		},
	})
}

func (s *server) handleGetUser(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	user, err := s.identity.GetUser(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		if errors.Is(err, identity.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "用户不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询用户失败")
		return
	}
	writeJSON(w, http.StatusOK, toUserJSON(user))
}

type userCreateRequest struct {
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
}

type userCreateResponse struct {
	User            userJSON `json:"user"`
	InitialPassword string   `json:"initial_password"`
}

func (s *server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())

	var req userCreateRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if req.Username == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少用户名")
		return
	}
	if !s.ensureRoleAssignable(r.Context(), w, r, p, req.Role) {
		return
	}

	initial, err := generateInitialPassword()
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "生成初始密码失败")
		return
	}
	hash, err := identity.HashPassword(initial)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "生成初始密码失败")
		return
	}

	user, err := s.identity.CreateUser(r.Context(), p.User.OrganizationID, identity.CreateUser{
		Username:           req.Username,
		DisplayName:        req.DisplayName,
		Role:               req.Role,
		PasswordHash:       hash,
		MustChangePassword: true,
	})
	if err != nil {
		if errors.Is(err, identity.ErrUsernameTaken) {
			writeError(w, r, http.StatusConflict, "username_taken", "用户名已存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "创建用户失败")
		return
	}
	writeJSON(w, http.StatusCreated, userCreateResponse{User: toUserJSON(user), InitialPassword: initial})
	s.recordAudit(r, "user.create", "user", user.ID, "success", map[string]any{"username": user.Username, "role": user.Role})
}

type userPatchRequest struct {
	DisplayName *string `json:"display_name"`
	Role        *string `json:"role"`
	Disabled    *bool   `json:"disabled"`
}

func (s *server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	userID := r.PathValue("id")

	var req userPatchRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if req.Role != nil && !s.ensureRoleAssignable(r.Context(), w, r, p, *req.Role) {
		return
	}

	target, err := s.identity.GetUser(r.Context(), p.User.OrganizationID, userID)
	if err != nil {
		if errors.Is(err, identity.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "用户不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询用户失败")
		return
	}

	// The last enabled platform_admin must not be disabled or demoted.
	if target.Role == identity.RolePlatformAdmin && !target.Disabled {
		downgrades := (req.Disabled != nil && *req.Disabled) || (req.Role != nil && *req.Role != identity.RolePlatformAdmin)
		if downgrades {
			count, err := s.identity.CountEnabledUsersWithRole(r.Context(), p.User.OrganizationID, identity.RolePlatformAdmin)
			if err == nil && count <= 1 {
				writeError(w, r, http.StatusBadRequest, "last_admin", "不能禁用或降级最后一个启用的平台管理员")
				return
			}
		}
	}

	patch := identity.UserPatch{
		DisplayName: req.DisplayName,
		Role:        req.Role,
		Disabled:    req.Disabled,
	}
	updated, err := s.identity.UpdateUser(r.Context(), p.User.OrganizationID, userID, patch)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "更新用户失败")
		return
	}
	writeJSON(w, http.StatusOK, toUserJSON(updated))
	s.recordAudit(r, "user.update", "user", userID, "success", nil)
}

func parseLimit(r *http.Request) int {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return 50
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 50
	}
	if n > 200 {
		return 200
	}
	return n
}

const initialPasswordAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnpqrstuvwxyz23456789"

func generateInitialPassword() (string, error) {
	buf := make([]byte, 16)
	for i := range buf {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(initialPasswordAlphabet))))
		if err != nil {
			return "", err
		}
		buf[i] = initialPasswordAlphabet[n.Int64()]
	}
	return string(buf), nil
}
