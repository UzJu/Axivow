package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

// userListIdentity records how the user list handler queried identity.
type userListIdentity struct {
	identity.Store
	filter     identity.UserListFilter
	page       int
	pageSize   int
	users      []identity.User
	total      int
	summary    identity.UserListSummary
	cursorUsed bool
}

func (f *userListIdentity) ListUsersPage(_ context.Context, _ string, filter identity.UserListFilter, page, pageSize int) ([]identity.User, int, identity.UserListSummary, error) {
	f.filter = filter
	f.page = page
	f.pageSize = pageSize
	return f.users, f.total, f.summary, nil
}

func (f *userListIdentity) ListUsers(_ context.Context, _, _ string, _ int) ([]identity.User, string, error) {
	f.cursorUsed = true
	return nil, "", nil
}

func (f *userListIdentity) RoleExists(_ context.Context, _, name string) (bool, error) {
	return identity.RoleExists(name), nil
}

func getUserList(t *testing.T, ident *userListIdentity, target string) *httptest.ResponseRecorder {
	t.Helper()
	s := &server{identity: ident}
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req = req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{ID: "u1", OrganizationID: "org-1"},
	}))
	rec := httptest.NewRecorder()
	s.handleListUsers(rec, req)
	return rec
}

func TestListUsersPageParsesFiltersAndReturnsSummary(t *testing.T) {
	ident := &userListIdentity{
		users:   []identity.User{{ID: "u1", Username: "alice", DisplayName: "Alice", Role: "viewer"}},
		total:   21,
		summary: identity.UserListSummary{Total: 22, Enabled: 20, PendingPassword: 3},
	}
	rec := getUserList(t, ident,
		"/api/v1/users?page=2&page_size=20&query=ali&role=viewer&status=active")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if ident.cursorUsed {
		t.Fatal("page 模式不应走 cursor 查询")
	}
	if ident.filter.Query != "ali" || ident.filter.Role != "viewer" || ident.filter.Status != "active" {
		t.Fatalf("筛选条件解析错误: %+v", ident.filter)
	}
	if ident.page != 2 || ident.pageSize != 20 {
		t.Fatalf("分页参数错误: page=%d page_size=%d", ident.page, ident.pageSize)
	}

	var body struct {
		Items []struct {
			Username string `json:"username"`
		} `json:"items"`
		Total    int `json:"total"`
		Page     int `json:"page"`
		PageSize int `json:"page_size"`
		Summary  struct {
			Total           int `json:"total"`
			Enabled         int `json:"enabled"`
			PendingPassword int `json:"pending_password"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if body.Total != 21 || body.Page != 2 || body.PageSize != 20 {
		t.Fatalf("分页响应错误: %+v", body)
	}
	if body.Summary.Total != 22 || body.Summary.Enabled != 20 || body.Summary.PendingPassword != 3 {
		t.Fatalf("组织统计错误: %+v", body.Summary)
	}
	if len(body.Items) != 1 || body.Items[0].Username != "alice" {
		t.Fatalf("items 错误: %+v", body.Items)
	}
}

func TestListUsersPageDefaultsAndRejectsUnknownStatus(t *testing.T) {
	ident := &userListIdentity{}
	rec := getUserList(t, ident, "/api/v1/users?page=1&page_size=999")
	if rec.Code != http.StatusOK {
		t.Fatalf("非法 page_size 应回退默认值: %d %s", rec.Code, rec.Body.String())
	}
	if ident.pageSize != 20 {
		t.Fatalf("page_size = %d，期望默认 20", ident.pageSize)
	}

	rec = getUserList(t, ident, "/api/v1/users?status=pending")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("未知 status 应返回 400，得到 %d", rec.Code)
	}
}

func TestListUsersWithoutPageParamsKeepsCursorMode(t *testing.T) {
	ident := &userListIdentity{}
	rec := getUserList(t, ident, "/api/v1/users?limit=50")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if !ident.cursorUsed {
		t.Fatal("无分页参数时应保持 cursor 模式")
	}
}
