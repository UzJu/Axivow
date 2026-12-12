package httptransport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/audit"
	"github.com/UzJu/Axivow/backend/internal/identity"
)

type roleTestStore struct {
	identity.Store
	roles         []identity.Role
	rolePerms     map[string][]string
	createErr     error
	updateErr     error
	deleteErr     error
	getErr        error
	getRole       identity.Role
	createdInput  identity.RoleInput
	updatedPatch  identity.RolePatch
	createCalled  bool
	updateCalled  bool
	deleteCalled  bool
	userUpdateHit bool
	rolesPage     int
	rolesPageSize int
}

func (f *roleTestStore) AppendAudit(context.Context, string, audit.Record) error { return nil }

func (f *roleTestStore) ListRolesPage(_ context.Context, _ string, page, pageSize int) ([]identity.Role, int, error) {
	f.rolesPage = page
	f.rolesPageSize = pageSize
	return f.roles, len(f.roles), nil
}

func (f *roleTestStore) RoleExists(_ context.Context, _, name string) (bool, error) {
	_, ok := f.rolePerms[name]
	return ok, nil
}

func (f *roleTestStore) PermissionsForRole(_ context.Context, _, name string) ([]string, error) {
	return f.rolePerms[name], nil
}

func (f *roleTestStore) GetRole(_ context.Context, _, roleID string) (identity.Role, error) {
	if f.getErr != nil {
		return identity.Role{}, f.getErr
	}
	role := f.getRole
	if role.ID == "" {
		role = identity.Role{ID: roleID, Name: "custom"}
	}
	return role, nil
}

func (f *roleTestStore) CreateRole(_ context.Context, _ string, input identity.RoleInput) (identity.Role, error) {
	f.createCalled = true
	f.createdInput = input
	if f.createErr != nil {
		return identity.Role{}, f.createErr
	}
	return identity.Role{
		ID: "role-new", Name: input.Name, DisplayName: input.DisplayName,
		Permissions: input.Permissions,
	}, nil
}

func (f *roleTestStore) UpdateRole(_ context.Context, _, roleID string, patch identity.RolePatch) (identity.Role, error) {
	f.updateCalled = true
	f.updatedPatch = patch
	if f.updateErr != nil {
		return identity.Role{}, f.updateErr
	}
	return identity.Role{ID: roleID, Name: "custom", DisplayName: "更新后"}, nil
}

func (f *roleTestStore) DeleteRole(_ context.Context, _, _ string) error {
	f.deleteCalled = true
	return f.deleteErr
}

func (f *roleTestStore) GetUser(_ context.Context, orgID, userID string) (identity.User, error) {
	return identity.User{ID: userID, OrganizationID: orgID, Role: "viewer"}, nil
}

func (f *roleTestStore) UpdateUser(_ context.Context, _, userID string, _ identity.UserPatch) (identity.User, error) {
	f.userUpdateHit = true
	return identity.User{ID: userID}, nil
}

func roleTestRequest(t *testing.T, method, target, body string, permissions []string) *http.Request {
	t.Helper()
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	req = req.WithContext(withPrincipal(req.Context(), principal{
		User:        identity.User{ID: "u1", OrganizationID: "org-1", Role: "custom_manager"},
		Permissions: permissions,
	}))
	return req
}

func TestListRolesReturnsPagedCatalogAndCounts(t *testing.T) {
	store := &roleTestStore{roles: []identity.Role{{
		ID: "r1", Name: "platform_admin", DisplayName: "平台管理员",
		IsBuiltin: true, UserCount: 2, Permissions: []string{identity.PermRolesWrite},
	}}}
	s := &server{identity: store}
	rec := httptest.NewRecorder()
	s.handleListRoles(rec, roleTestRequest(t, http.MethodGet, "/api/v1/roles?page=2&page_size=50", "", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if store.rolesPage != 2 || store.rolesPageSize != 50 {
		t.Fatalf("分页参数 = page %d / page_size %d", store.rolesPage, store.rolesPageSize)
	}
	var body struct {
		Items []struct {
			ID        string `json:"id"`
			IsBuiltin bool   `json:"is_builtin"`
			UserCount int    `json:"user_count"`
		} `json:"items"`
		Total     int      `json:"total"`
		Page      int      `json:"page"`
		PageSize  int      `json:"page_size"`
		Available []string `json:"available_permissions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if len(body.Items) != 1 || !body.Items[0].IsBuiltin || body.Items[0].UserCount != 2 {
		t.Fatalf("角色条目错误: %+v", body.Items)
	}
	if body.Total != 1 || body.Page != 2 || body.PageSize != 50 {
		t.Fatalf("分页响应错误: total=%d page=%d page_size=%d", body.Total, body.Page, body.PageSize)
	}
	if !hasCode(body.Available, identity.PermRolesWrite) {
		t.Fatal("available_permissions 缺少 roles:write")
	}
	// 旧契约的 next_cursor 字段不再返回。
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("解析原始响应: %v", err)
	}
	if _, ok := raw["next_cursor"]; ok {
		t.Fatal("角色列表不应再返回 next_cursor")
	}
}

func TestListRolesPageSizeBounds(t *testing.T) {
	store := &roleTestStore{}
	s := &server{identity: store}
	rec := httptest.NewRecorder()
	s.handleListRoles(rec, roleTestRequest(t, http.MethodGet, "/api/v1/roles?page_size=999", "", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if store.rolesPage != 1 || store.rolesPageSize != 200 {
		t.Fatalf("越界 page_size 应回退 200，实际 %d（page %d）", store.rolesPageSize, store.rolesPage)
	}
}

func hasCode(codes []string, want string) bool {
	for _, code := range codes {
		if code == want {
			return true
		}
	}
	return false
}

func TestCreateRoleRejectsPermissionEscalation(t *testing.T) {
	store := &roleTestStore{}
	s := &server{identity: store}
	body := `{"name":"power","display_name":"强角色","permissions":["gateway:body_read"]}`
	rec := httptest.NewRecorder()
	s.handleCreateRole(rec, roleTestRequest(t, http.MethodPost, "/api/v1/roles", body,
		[]string{identity.PermUsersRead, identity.PermRolesWrite}))

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "permission_escalation") {
		t.Fatalf("错误码不正确: %s", rec.Body.String())
	}
	if store.createCalled {
		t.Fatal("越权请求不应写入角色")
	}
}

func TestCreateRoleValidatesInputAndConflicts(t *testing.T) {
	store := &roleTestStore{}
	s := &server{identity: store}
	perms := []string{identity.PermAuditRead}

	cases := []struct {
		name string
		body string
		want int
	}{
		{"bad name", `{"name":"Bad-Name","display_name":"x","permissions":["audit:read"]}`, http.StatusBadRequest},
		{"empty perms", `{"name":"ok_name","display_name":"x","permissions":[]}`, http.StatusBadRequest},
		{"unknown perm", `{"name":"ok_name","display_name":"x","permissions":["nope"]}`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		s.handleCreateRole(rec, roleTestRequest(t, http.MethodPost, "/api/v1/roles", tc.body, perms))
		if rec.Code != tc.want {
			t.Fatalf("%s: status = %d: %s", tc.name, rec.Code, rec.Body.String())
		}
	}

	store.createErr = identity.ErrRoleNameTaken
	rec := httptest.NewRecorder()
	s.handleCreateRole(rec, roleTestRequest(t, http.MethodPost, "/api/v1/roles",
		`{"name":"ok_name","display_name":"x","permissions":["audit:read"]}`, perms))
	if rec.Code != http.StatusConflict {
		t.Fatalf("冲突 status = %d: %s", rec.Code, rec.Body.String())
	}
	if !store.createCalled || store.createdInput.Name != "ok_name" {
		t.Fatalf("CreateRole 调用参数错误: %+v", store.createdInput)
	}
}

func TestUpdateAndDeleteRoleGuards(t *testing.T) {
	store := &roleTestStore{getRole: identity.Role{ID: "r1", IsBuiltin: true}}
	s := &server{identity: store}
	rec := httptest.NewRecorder()
	s.handleUpdateRole(rec, roleTestRequest(t, http.MethodPatch, "/api/v1/roles/r1",
		`{"display_name":"新名字"}`, []string{identity.PermUsersWrite, identity.PermRolesWrite}))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "builtin_role_immutable") {
		t.Fatalf("内置角色更新 = %d: %s", rec.Code, rec.Body.String())
	}
	if store.updateCalled {
		t.Fatal("内置角色不应进入存储层更新")
	}

	store.getErr = identity.ErrNotFound
	rec = httptest.NewRecorder()
	s.handleUpdateRole(rec, roleTestRequest(t, http.MethodPatch, "/api/v1/roles/r1",
		`{"display_name":"新名字"}`, []string{identity.PermUsersWrite, identity.PermRolesWrite}))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("不存在角色 = %d: %s", rec.Code, rec.Body.String())
	}

	store.getErr = nil
	store.getRole = identity.Role{ID: "r1", Name: "custom"}
	store.deleteErr = identity.ErrRoleInUse
	rec = httptest.NewRecorder()
	s.handleDeleteRole(rec, roleTestRequest(t, http.MethodDelete, "/api/v1/roles/r1", "",
		[]string{identity.PermUsersWrite, identity.PermRolesWrite}))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "role_in_use") {
		t.Fatalf("占用角色删除 = %d: %s", rec.Code, rec.Body.String())
	}

	store.deleteErr = nil
	rec = httptest.NewRecorder()
	s.handleDeleteRole(rec, roleTestRequest(t, http.MethodDelete, "/api/v1/roles/r1", "",
		[]string{identity.PermUsersWrite, identity.PermRolesWrite}))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("删除角色 = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestManageRoleRejectsStrongerRole(t *testing.T) {
	store := &roleTestStore{getRole: identity.Role{
		ID: "r1", Name: "powerful", Permissions: []string{identity.PermGatewayBodyRead},
	}}
	s := &server{identity: store}
	rec := httptest.NewRecorder()
	s.handleUpdateRole(rec, roleTestRequest(t, http.MethodPatch, "/api/v1/roles/r1",
		`{"display_name":"改名"}`, []string{identity.PermUsersWrite, identity.PermRolesWrite}))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "permission_escalation") {
		t.Fatalf("管理更强角色 = %d: %s", rec.Code, rec.Body.String())
	}
	if store.updateCalled {
		t.Fatal("越权管理不应更新角色")
	}

	rec = httptest.NewRecorder()
	s.handleDeleteRole(rec, roleTestRequest(t, http.MethodDelete, "/api/v1/roles/r1", "",
		[]string{identity.PermUsersWrite, identity.PermRolesWrite}))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "permission_escalation") {
		t.Fatalf("删除更强角色 = %d: %s", rec.Code, rec.Body.String())
	}
	if store.deleteCalled {
		t.Fatal("越权删除不应进入存储层")
	}
}

func TestAssignRoleRejectsEscalation(t *testing.T) {
	store := &roleTestStore{rolePerms: map[string][]string{
		"powerful": {identity.PermGatewayBodyRead},
	}}
	s := &server{identity: store}
	rec := httptest.NewRecorder()
	req := roleTestRequest(t, http.MethodPatch, "/api/v1/users/u2",
		`{"role":"powerful"}`, []string{identity.PermUsersRead, identity.PermUsersWrite})
	req.SetPathValue("id", "u2")
	s.handleUpdateUser(rec, req)

	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "permission_escalation") {
		t.Fatalf("分配越权角色 = %d: %s", rec.Code, rec.Body.String())
	}
	if store.userUpdateHit {
		t.Fatal("越权分配不应更新用户")
	}
}

func TestRoleStoreErrorsMapToServerError(t *testing.T) {
	store := &roleTestStore{createErr: errors.New("boom")}
	s := &server{identity: store}
	rec := httptest.NewRecorder()
	s.handleCreateRole(rec, roleTestRequest(t, http.MethodPost, "/api/v1/roles",
		`{"name":"ok_name","display_name":"x","permissions":["audit:read"]}`,
		[]string{identity.PermAuditRead, identity.PermRolesWrite}))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
}
