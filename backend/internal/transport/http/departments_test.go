package httptransport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// fakeDepartmentStore implements inventory.DepartmentStore on top of an
// embedded inventory.Store (nil), so tests only configure the methods they
// exercise.
type fakeDepartmentStore struct {
	inventory.Store

	listItems      []inventory.Department
	listUnassigned int
	listErr        error

	getResult inventory.Department
	getErr    error

	createResult inventory.Department
	createErr    error
	lastCreate   inventory.DepartmentCreate

	updateResult inventory.Department
	updateErr    error
	lastUpdate   inventory.DepartmentUpdate

	deleteResult       inventory.DepartmentDeleteResult
	deleteErr          error
	lastDeleteStrategy inventory.DepartmentDeleteStrategy
}

func (f *fakeDepartmentStore) ListDepartments(context.Context, string, string) ([]inventory.Department, int, error) {
	return f.listItems, f.listUnassigned, f.listErr
}

func (f *fakeDepartmentStore) GetDepartment(context.Context, string, string) (inventory.Department, error) {
	return f.getResult, f.getErr
}

func (f *fakeDepartmentStore) CreateDepartment(_ context.Context, _ string, in inventory.DepartmentCreate) (inventory.Department, error) {
	f.lastCreate = in
	return f.createResult, f.createErr
}

func (f *fakeDepartmentStore) UpdateDepartment(_ context.Context, _, _ string, in inventory.DepartmentUpdate) (inventory.Department, error) {
	f.lastUpdate = in
	return f.updateResult, f.updateErr
}

func (f *fakeDepartmentStore) DeleteDepartment(_ context.Context, _, _ string, strategy inventory.DepartmentDeleteStrategy) (inventory.DepartmentDeleteResult, error) {
	f.lastDeleteStrategy = strategy
	return f.deleteResult, f.deleteErr
}

func (f *fakeDepartmentStore) AssignEndpointDepartment(context.Context, string, string, *string) error {
	return nil
}

func (f *fakeDepartmentStore) BulkAssignEndpointDepartment(context.Context, string, []string, *string) (int, []inventory.AssignmentFailure, error) {
	return 0, nil, nil
}

func (f *fakeDepartmentStore) AssignEndpointOwner(context.Context, string, string, inventory.EndpointOwner) error {
	return nil
}

func (f *fakeDepartmentStore) BulkAssignEndpointOwner(context.Context, string, []string, inventory.EndpointOwner) (int, []inventory.AssignmentFailure, error) {
	return 0, nil, nil
}

func departmentTestRequest(method, target, body string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	p := principal{User: identity.User{ID: "user-1", OrganizationID: "org-1", Role: identity.RolePlatformAdmin}}
	return req.WithContext(withPrincipal(req.Context(), p))
}

func decodeErrorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是错误 JSON: %v (%s)", err, rec.Body.String())
	}
	return body.Code
}

func TestCreateDepartmentRejectsSiblingNameConflict(t *testing.T) {
	store := &fakeDepartmentStore{createErr: inventory.ErrDepartmentNameConflict}
	s := &server{inventory: store}
	req := departmentTestRequest(http.MethodPost, "/api/v1/departments", `{"name":"平台组","parent_id":"d-1"}`)
	rec := httptest.NewRecorder()
	s.handleCreateDepartment(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeErrorCode(t, rec); code != "department_name_conflict" {
		t.Fatalf("code = %q", code)
	}
}

func TestCreateDepartmentValidatesName(t *testing.T) {
	s := &server{inventory: &fakeDepartmentStore{}}
	req := departmentTestRequest(http.MethodPost, "/api/v1/departments", `{"name":"   "}`)
	rec := httptest.NewRecorder()
	s.handleCreateDepartment(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeErrorCode(t, rec); code != "invalid_request" {
		t.Fatalf("code = %q", code)
	}
}

func TestDeleteDepartmentWithChildrenReturnsConflict(t *testing.T) {
	store := &fakeDepartmentStore{deleteErr: inventory.ErrDepartmentHasChildren}
	s := &server{inventory: store}
	req := departmentTestRequest(http.MethodDelete, "/api/v1/departments/d-1", `{"strategy":"unassign"}`)
	req.SetPathValue("id", "d-1")
	rec := httptest.NewRecorder()
	s.handleDeleteDepartment(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeErrorCode(t, rec); code != "department_has_children" {
		t.Fatalf("code = %q", code)
	}
}

func TestListDepartmentsReturnsUnassignedCount(t *testing.T) {
	store := &fakeDepartmentStore{
		listItems:      []inventory.Department{{ID: "d-1", Name: "研发部"}},
		listUnassigned: 4,
	}
	s := &server{inventory: store}
	req := departmentTestRequest(http.MethodGet, "/api/v1/departments", "")
	rec := httptest.NewRecorder()
	s.handleListDepartments(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Items                   []inventory.Department `json:"items"`
		UnassignedEndpointCount int                    `json:"unassigned_endpoint_count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if resp.UnassignedEndpointCount != 4 || len(resp.Items) != 1 {
		t.Fatalf("resp = %+v", resp)
	}
}

func TestUpdateDepartmentDistinguishesOmittedAndNullParent(t *testing.T) {
	before := inventory.Department{ID: "d-1", Name: "平台组"}
	after := inventory.Department{ID: "d-1", Name: "平台研发组"}
	store := &fakeDepartmentStore{getResult: before, updateResult: after}
	s := &server{inventory: store}

	req := departmentTestRequest(http.MethodPatch, "/api/v1/departments/d-1", `{"name":"平台研发组","parent_id":null}`)
	req.SetPathValue("id", "d-1")
	rec := httptest.NewRecorder()
	s.handleUpdateDepartment(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if !store.lastUpdate.ParentIDSet || store.lastUpdate.ParentID != nil {
		t.Fatalf("parent_id null 应设置 ParentIDSet 且 ParentID=nil，得到 %+v", store.lastUpdate)
	}
	if store.lastUpdate.Name == nil || *store.lastUpdate.Name != "平台研发组" {
		t.Fatalf("name = %+v", store.lastUpdate.Name)
	}
}

func TestUpdateDepartmentRequiresAtLeastOneField(t *testing.T) {
	s := &server{inventory: &fakeDepartmentStore{}}
	req := departmentTestRequest(http.MethodPatch, "/api/v1/departments/d-1", `{}`)
	req.SetPathValue("id", "d-1")
	rec := httptest.NewRecorder()
	s.handleUpdateDepartment(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestDepartmentRoutesReturnNotImplementedForPlainStore(t *testing.T) {
	s := &server{inventory: &targetVersionInventory{}}
	req := departmentTestRequest(http.MethodGet, "/api/v1/departments", "")
	rec := httptest.NewRecorder()
	s.handleListDepartments(rec, req)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
}
