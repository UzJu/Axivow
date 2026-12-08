package httptransport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// fakeOwnershipStore combines the department fake with endpoint mutations.
// Assign calls mutate endpoint so the handler's post-update GetEndpoint sees
// the same state a real store would return.
type fakeOwnershipStore struct {
	*fakeDepartmentStore

	endpoint   inventory.Endpoint
	getErr     error
	endpoints  []inventory.Endpoint
	lastFilter inventory.EndpointFilter

	assigned    *string
	assignErr   error
	owner       inventory.EndpointOwner
	ownerErr    error
	bulkUpdated int
	bulkFailed  []inventory.AssignmentFailure
	bulkErr     error
}

func (f *fakeOwnershipStore) GetEndpoint(context.Context, string, string) (inventory.Endpoint, error) {
	return f.endpoint, f.getErr
}

func (f *fakeOwnershipStore) ListEndpoints(_ context.Context, _ string, _ string, _ int, filter inventory.EndpointFilter) ([]inventory.Endpoint, string, error) {
	f.lastFilter = filter
	return f.endpoints, "", nil
}

func (f *fakeOwnershipStore) CountEndpoints(context.Context, string, inventory.EndpointFilter) (int, error) {
	return len(f.endpoints), nil
}

func (f *fakeOwnershipStore) AssignEndpointDepartment(_ context.Context, _, _ string, departmentID *string) error {
	if f.assignErr != nil {
		return f.assignErr
	}
	f.assigned = departmentID
	f.endpoint.GroupID = departmentID
	return nil
}

func (f *fakeOwnershipStore) AssignEndpointOwner(_ context.Context, _, _ string, owner inventory.EndpointOwner) error {
	if f.ownerErr != nil {
		return f.ownerErr
	}
	f.owner = owner
	if owner.Name == "" {
		f.endpoint.Owner = nil
	} else {
		f.endpoint.Owner = &inventory.EndpointOwner{Name: owner.Name, Account: owner.Account}
	}
	return nil
}

func (f *fakeOwnershipStore) BulkAssignEndpointDepartment(context.Context, string, []string, *string) (int, []inventory.AssignmentFailure, error) {
	return f.bulkUpdated, f.bulkFailed, f.bulkErr
}

func (f *fakeOwnershipStore) BulkAssignEndpointOwner(context.Context, string, []string, inventory.EndpointOwner) (int, []inventory.AssignmentFailure, error) {
	return f.bulkUpdated, f.bulkFailed, f.bulkErr
}

func fullDepartment(id, name string) inventory.Department {
	return inventory.Department{
		ID:   id,
		Name: name,
		Path: []inventory.DepartmentPathNode{{ID: id, Name: name}},
	}
}

func TestUpdateEndpointSetsDepartmentAndOwner(t *testing.T) {
	store := &fakeOwnershipStore{
		fakeDepartmentStore: &fakeDepartmentStore{listItems: []inventory.Department{fullDepartment("d-1", "研发部")}},
		endpoint:            inventory.Endpoint{ID: "ep-1", Hostname: "host-a"},
	}
	s := &server{inventory: store}
	req := departmentTestRequest(http.MethodPatch, "/api/v1/endpoints/ep-1",
		`{"department_id":"d-1","owner_name":"李晨","owner_account":"lichen"}`)
	req.SetPathValue("id", "ep-1")
	rec := httptest.NewRecorder()
	s.handleUpdateEndpoint(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var got inventory.Endpoint
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if got.Department == nil || got.Department.ID != "d-1" || got.Department.Path[0].Name != "研发部" {
		t.Fatalf("department = %+v", got.Department)
	}
	if got.Owner == nil || got.Owner.Name != "李晨" || got.Owner.Account != "lichen" {
		t.Fatalf("owner = %+v", got.Owner)
	}
	if store.assigned == nil || *store.assigned != "d-1" {
		t.Fatalf("assigned = %+v", store.assigned)
	}
}

func TestUpdateEndpointClearsDepartmentAndOwner(t *testing.T) {
	groupID := "d-1"
	store := &fakeOwnershipStore{
		fakeDepartmentStore: &fakeDepartmentStore{},
		endpoint: inventory.Endpoint{
			ID:      "ep-1",
			GroupID: &groupID,
			Owner:   &inventory.EndpointOwner{Name: "李晨", Account: "lichen"},
		},
	}
	s := &server{inventory: store}
	req := departmentTestRequest(http.MethodPatch, "/api/v1/endpoints/ep-1",
		`{"department_id":null,"owner_name":""}`)
	req.SetPathValue("id", "ep-1")
	rec := httptest.NewRecorder()
	s.handleUpdateEndpoint(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var got inventory.Endpoint
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if got.Department != nil || got.Owner != nil || got.GroupID != nil {
		t.Fatalf("清空后 = %+v", got)
	}
}

func TestUpdateEndpointRejectsEmptyBodyFields(t *testing.T) {
	s := &server{inventory: &fakeOwnershipStore{fakeDepartmentStore: &fakeDepartmentStore{}}}
	req := departmentTestRequest(http.MethodPatch, "/api/v1/endpoints/ep-1", `{}`)
	req.SetPathValue("id", "ep-1")
	rec := httptest.NewRecorder()
	s.handleUpdateEndpoint(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestBulkAssignDepartmentsRejectsTooManyEndpoints(t *testing.T) {
	s := &server{inventory: &fakeOwnershipStore{fakeDepartmentStore: &fakeDepartmentStore{}}}
	ids := make([]string, 201)
	for i := range ids {
		ids[i] = fmt.Sprintf("ep-%d", i)
	}
	body, _ := json.Marshal(map[string]any{"endpoint_ids": ids, "department_id": "d-1"})
	req := departmentTestRequest(http.MethodPost, "/api/v1/endpoints/department-assignments", string(body))
	rec := httptest.NewRecorder()
	s.handleBulkAssignDepartments(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeErrorCode(t, rec); code != "too_many_endpoints" {
		t.Fatalf("code = %q", code)
	}
}

func TestBulkAssignDepartmentsReturnsPartialFailure(t *testing.T) {
	store := &fakeOwnershipStore{
		fakeDepartmentStore: &fakeDepartmentStore{listItems: []inventory.Department{fullDepartment("d-1", "研发部")}},
		bulkUpdated:         1,
		bulkFailed: []inventory.AssignmentFailure{
			{EndpointID: "ep-2", Code: "endpoint_not_found", Message: "终端不存在或已不属于当前组织"},
		},
	}
	s := &server{inventory: store}
	req := departmentTestRequest(http.MethodPost, "/api/v1/endpoints/department-assignments",
		`{"endpoint_ids":["ep-1","ep-2"],"department_id":"d-1"}`)
	rec := httptest.NewRecorder()
	s.handleBulkAssignDepartments(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Updated int                           `json:"updated"`
		Failed  []inventory.AssignmentFailure `json:"failed"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if got.Updated != 1 || len(got.Failed) != 1 || got.Failed[0].Code != "endpoint_not_found" {
		t.Fatalf("resp = %+v", got)
	}
}

func TestBulkAssignOwnersRejectsEmptyNameWithAccount(t *testing.T) {
	s := &server{inventory: &fakeOwnershipStore{fakeDepartmentStore: &fakeDepartmentStore{}}}
	req := departmentTestRequest(http.MethodPost, "/api/v1/endpoints/owner-assignments",
		`{"endpoint_ids":["ep-1"],"owner_name":"","owner_account":"lichen"}`)
	rec := httptest.NewRecorder()
	s.handleBulkAssignOwners(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestListEndpointsDecoratesDepartmentAndFilters(t *testing.T) {
	groupID := "d-1"
	store := &fakeOwnershipStore{
		fakeDepartmentStore: &fakeDepartmentStore{listItems: []inventory.Department{fullDepartment("d-1", "研发部")}},
		endpoints: []inventory.Endpoint{
			{ID: "ep-1", GroupID: &groupID},
			{ID: "ep-2"},
		},
	}
	s := &server{inventory: store}
	req := departmentTestRequest(http.MethodGet, "/api/v1/endpoints?department_id=d-1&include_descendants=true", "")
	rec := httptest.NewRecorder()
	s.handleListEndpoints(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if store.lastFilter.DepartmentID != "d-1" || !store.lastFilter.IncludeDescendants {
		t.Fatalf("filter = %+v", store.lastFilter)
	}
	var got struct {
		Items []inventory.Endpoint `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if len(got.Items) != 2 {
		t.Fatalf("items = %+v", got.Items)
	}
	if got.Items[0].Department == nil || got.Items[0].Department.Path[0].Name != "研发部" {
		t.Fatalf("ep1 department = %+v", got.Items[0].Department)
	}
	if got.Items[1].Department != nil {
		t.Fatalf("未归属终端 department 应为 null，得到 %+v", got.Items[1].Department)
	}
}

func TestListEndpointsRejectsMutuallyExclusiveFilters(t *testing.T) {
	s := &server{inventory: &fakeOwnershipStore{fakeDepartmentStore: &fakeDepartmentStore{}}}
	req := departmentTestRequest(http.MethodGet, "/api/v1/endpoints?department_id=d-1&unassigned=true", "")
	rec := httptest.NewRecorder()
	s.handleListEndpoints(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if code := decodeErrorCode(t, rec); code != "invalid_filter" {
		t.Fatalf("code = %q", code)
	}
}

func TestBulkAssignOwnersParsesTrimmedValues(t *testing.T) {
	store := &fakeOwnershipStore{fakeDepartmentStore: &fakeDepartmentStore{}, bulkUpdated: 2}
	// Record the owner passed to the bulk method.
	var captured inventory.EndpointOwner
	storeWrapper := &ownerCaptureStore{fakeOwnershipStore: store, captured: &captured}
	s := &server{inventory: storeWrapper}
	req := departmentTestRequest(http.MethodPost, "/api/v1/endpoints/owner-assignments",
		`{"endpoint_ids":["ep-1","ep-2"],"owner_name":" 李晨 ","owner_account":" lichen "}`)
	rec := httptest.NewRecorder()
	s.handleBulkAssignOwners(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if captured.Name != "李晨" || captured.Account != "lichen" {
		t.Fatalf("captured = %+v", captured)
	}
}

type ownerCaptureStore struct {
	*fakeOwnershipStore
	captured *inventory.EndpointOwner
}

func (o *ownerCaptureStore) BulkAssignEndpointOwner(ctx context.Context, orgID string, ids []string, owner inventory.EndpointOwner) (int, []inventory.AssignmentFailure, error) {
	*o.captured = owner
	return o.fakeOwnershipStore.BulkAssignEndpointOwner(ctx, orgID, ids, owner)
}

func TestUpdateEndpointRequiresDepartmentStore(t *testing.T) {
	s := &server{inventory: &targetVersionInventory{}}
	req := departmentTestRequest(http.MethodPatch, "/api/v1/endpoints/ep-1", `{"owner_name":"李晨"}`)
	req.SetPathValue("id", "ep-1")
	rec := httptest.NewRecorder()
	s.handleUpdateEndpoint(rec, req)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
}
