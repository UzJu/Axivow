package httptransport

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

// roleJSON is the OpenAPI Role schema.
type roleJSON struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name"`
	IsBuiltin   bool     `json:"is_builtin"`
	UserCount   int      `json:"user_count"`
	Permissions []string `json:"permissions"`
}

func toRoleJSON(role identity.Role) roleJSON {
	perms := role.Permissions
	if perms == nil {
		perms = []string{}
	}
	return roleJSON{
		ID:          role.ID,
		Name:        role.Name,
		DisplayName: role.DisplayName,
		IsBuiltin:   role.IsBuiltin,
		UserCount:   role.UserCount,
		Permissions: perms,
	}
}

// roleNamePattern constrains custom role codes to the same shape as the
// built-in seeds. Names are immutable after creation.
var roleNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{1,63}$`)

// parseRolePageSize bounds the roles page size: default 20, hard cap 200.
func parseRolePageSize(raw string) int {
	size := parsePositiveInt(raw, 20)
	if size > 200 {
		size = 200
	}
	return size
}

func (s *server) handleListRoles(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	page := parsePage(r)
	pageSize := parseRolePageSize(r.URL.Query().Get("page_size"))
	roles, total, err := s.identity.ListRolesPage(r.Context(), p.User.OrganizationID, page, pageSize)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询角色失败")
		return
	}
	out := make([]roleJSON, 0, len(roles))
	for _, role := range roles {
		out = append(out, toRoleJSON(role))
	}
	// available_permissions 是角色编辑器可选的权限目录；具体授予仍受调用方
	// 自身权限约束。
	writeJSON(w, http.StatusOK, map[string]any{
		"items":                 out,
		"total":                 total,
		"page":                  page,
		"page_size":             pageSize,
		"available_permissions": identity.AllPermissions(),
	})
}

type roleCreateRequest struct {
	Name        string   `json:"name"`
	DisplayName string   `json:"display_name"`
	Permissions []string `json:"permissions"`
}

type rolePatchRequest struct {
	DisplayName *string   `json:"display_name"`
	Permissions *[]string `json:"permissions"`
}

// normalizePermissions trims and dedupes codes, rejecting unknown ones. It
// returns the clean list plus a stable error code/message for the handler.
func normalizePermissions(raw []string) ([]string, string, string) {
	registered := make(map[string]bool, len(identity.AllPermissions()))
	for _, code := range identity.AllPermissions() {
		registered[code] = true
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, value := range raw {
		code := strings.TrimSpace(value)
		if !registered[code] {
			return nil, "invalid_permission", "包含未注册的权限码: " + code
		}
		if seen[code] {
			continue
		}
		seen[code] = true
		out = append(out, code)
	}
	if len(out) == 0 {
		return nil, "permissions_required", "角色至少需要一项权限"
	}
	return out, "", ""
}

// ensureGrantable rejects permission sets that exceed the caller's own
// permissions. A role manager can never mint a role stronger than itself.
func ensureGrantable(w http.ResponseWriter, r *http.Request, p principal, permissions []string) bool {
	grantable := make(map[string]bool, len(p.Permissions))
	for _, code := range effectivePermissions(p) {
		grantable[code] = true
	}
	for _, code := range permissions {
		if !grantable[code] {
			writeError(w, r, http.StatusForbidden, "permission_escalation",
				"不能授予调用方自身不具备的权限: "+code)
			return false
		}
	}
	return true
}

// ensureRoleAssignable validates that roleName exists in the caller's
// organization and that the caller holds every permission it grants. It
// writes the HTTP error itself and reports whether the handler may continue.
func (s *server) ensureRoleAssignable(ctx context.Context, w http.ResponseWriter, r *http.Request, p principal, roleName string) bool {
	exists, err := s.identity.RoleExists(ctx, p.User.OrganizationID, roleName)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询角色失败")
		return false
	}
	if !exists {
		writeError(w, r, http.StatusBadRequest, "invalid_role", "角色无效")
		return false
	}
	permissions, err := s.identity.PermissionsForRole(ctx, p.User.OrganizationID, roleName)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询角色权限失败")
		return false
	}
	return ensureGrantable(w, r, p, permissions)
}

// ensureRoleManageable loads a custom role and verifies the caller holds every
// permission it currently grants. Without this, a lower-privileged role
// manager could rename or delete a role stronger than itself.
func (s *server) ensureRoleManageable(ctx context.Context, w http.ResponseWriter, r *http.Request, p principal, roleID string) (identity.Role, bool) {
	role, err := s.identity.GetRole(ctx, p.User.OrganizationID, roleID)
	if err != nil {
		if errors.Is(err, identity.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "角色不存在")
		} else {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "查询角色失败")
		}
		return identity.Role{}, false
	}
	if role.IsBuiltin {
		writeError(w, r, http.StatusForbidden, "builtin_role_immutable", "内置角色不可修改或删除")
		return identity.Role{}, false
	}
	grantable := make(map[string]bool, len(p.Permissions))
	for _, code := range effectivePermissions(p) {
		grantable[code] = true
	}
	for _, code := range role.Permissions {
		if !grantable[code] {
			writeError(w, r, http.StatusForbidden, "permission_escalation",
				"不能管理包含调用方不具备权限的角色: "+code)
			return identity.Role{}, false
		}
	}
	return role, true
}

func (s *server) handleCreateRole(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req roleCreateRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	name := strings.TrimSpace(req.Name)
	displayName := strings.TrimSpace(req.DisplayName)
	if !roleNamePattern.MatchString(name) {
		writeError(w, r, http.StatusBadRequest, "invalid_role_name",
			"角色标识只能包含小写字母、数字和下划线，且以字母开头，长度 2-64")
		return
	}
	if displayName == "" || len([]rune(displayName)) > 64 {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "角色名称不能为空且不超过 64 个字符")
		return
	}
	permissions, code, message := normalizePermissions(req.Permissions)
	if code != "" {
		writeError(w, r, http.StatusBadRequest, code, message)
		return
	}
	if !ensureGrantable(w, r, p, permissions) {
		return
	}
	role, err := s.identity.CreateRole(r.Context(), p.User.OrganizationID, identity.RoleInput{
		Name:        name,
		DisplayName: displayName,
		Permissions: permissions,
	})
	if err != nil {
		switch {
		case errors.Is(err, identity.ErrRoleNameTaken):
			writeError(w, r, http.StatusConflict, "role_name_taken", "角色标识已存在")
		case errors.Is(err, identity.ErrInvalidPermission):
			writeError(w, r, http.StatusBadRequest, "invalid_permission", "包含未注册的权限码")
		default:
			writeError(w, r, http.StatusInternalServerError, "internal_error", "创建角色失败")
		}
		return
	}
	writeJSON(w, http.StatusCreated, toRoleJSON(role))
	s.recordAudit(r, "role.create", "role", role.ID, "success", map[string]any{
		"name": role.Name, "permissions": len(role.Permissions),
	})
}

func (s *server) handleUpdateRole(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	roleID := r.PathValue("id")
	if _, ok := s.ensureRoleManageable(r.Context(), w, r, p, roleID); !ok {
		return
	}
	var req rolePatchRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if req.DisplayName == nil && req.Permissions == nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "没有需要更新的字段")
		return
	}
	patch := identity.RolePatch{}
	if req.DisplayName != nil {
		displayName := strings.TrimSpace(*req.DisplayName)
		if displayName == "" || len([]rune(displayName)) > 64 {
			writeError(w, r, http.StatusBadRequest, "invalid_request", "角色名称不能为空且不超过 64 个字符")
			return
		}
		patch.DisplayName = &displayName
	}
	if req.Permissions != nil {
		permissions, code, message := normalizePermissions(*req.Permissions)
		if code != "" {
			writeError(w, r, http.StatusBadRequest, code, message)
			return
		}
		if !ensureGrantable(w, r, p, permissions) {
			return
		}
		patch.Permissions = &permissions
	}
	role, err := s.identity.UpdateRole(r.Context(), p.User.OrganizationID, roleID, patch)
	if err != nil {
		switch {
		case errors.Is(err, identity.ErrNotFound):
			writeError(w, r, http.StatusNotFound, "not_found", "角色不存在")
		case errors.Is(err, identity.ErrBuiltinRole):
			writeError(w, r, http.StatusForbidden, "builtin_role_immutable", "内置角色不可修改")
		case errors.Is(err, identity.ErrInvalidPermission):
			writeError(w, r, http.StatusBadRequest, "invalid_permission", "包含未注册的权限码")
		default:
			writeError(w, r, http.StatusInternalServerError, "internal_error", "更新角色失败")
		}
		return
	}
	writeJSON(w, http.StatusOK, toRoleJSON(role))
	s.recordAudit(r, "role.update", "role", role.ID, "success", map[string]any{
		"name": role.Name, "permissions": len(role.Permissions),
	})
}

func (s *server) handleDeleteRole(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	roleID := r.PathValue("id")
	if _, ok := s.ensureRoleManageable(r.Context(), w, r, p, roleID); !ok {
		return
	}
	err := s.identity.DeleteRole(r.Context(), p.User.OrganizationID, roleID)
	if err != nil {
		switch {
		case errors.Is(err, identity.ErrNotFound):
			writeError(w, r, http.StatusNotFound, "not_found", "角色不存在")
		case errors.Is(err, identity.ErrBuiltinRole):
			writeError(w, r, http.StatusForbidden, "builtin_role_immutable", "内置角色不可删除")
		case errors.Is(err, identity.ErrRoleInUse):
			writeError(w, r, http.StatusConflict, "role_in_use", "角色仍有用户使用，不能删除")
		default:
			writeError(w, r, http.StatusInternalServerError, "internal_error", "删除角色失败")
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
	s.recordAudit(r, "role.delete", "role", roleID, "success", nil)
}
