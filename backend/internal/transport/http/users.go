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
	cursor := r.URL.Query().Get("cursor")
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
	if req.Username == "" || !identity.RoleExists(req.Role) {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少用户名或角色无效")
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
	if req.Role != nil && !identity.RoleExists(*req.Role) {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "角色无效")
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

func (s *server) handleListRoles(w http.ResponseWriter, r *http.Request) {
	roles, err := s.identity.ListRoles(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询角色失败")
		return
	}
	type roleJSON struct {
		Name        string   `json:"name"`
		DisplayName string   `json:"display_name"`
		Permissions []string `json:"permissions"`
	}
	out := make([]roleJSON, 0, len(roles))
	for _, role := range roles {
		perms := role.Permissions
		if perms == nil {
			perms = []string{}
		}
		out = append(out, roleJSON{Name: role.Name, DisplayName: role.DisplayName, Permissions: perms})
	}
	writeList(w, out, "")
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
