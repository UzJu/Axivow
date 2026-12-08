package postgres

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

const testOrgID = "00000000-0000-4000-8000-000000000001"

func insertTestEndpoint(t *testing.T, store *Store, orgID, id, hostname, departmentID string) {
	t.Helper()
	var group any
	if departmentID != "" {
		group = departmentID
	}
	if _, err := store.pool.Exec(context.Background(), `
INSERT INTO endpoints (id, organization_id, hostname, os, architecture, group_id)
VALUES ($1, $2, $3, 'darwin', 'arm64', $4)`, id, orgID, hostname, group); err != nil {
		t.Fatalf("插入终端 %s: %v", id, err)
	}
}

func TestDepartmentListIncludesDirectCounts(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, testOrgID, "org-a", "admin")

	rd, err := store.CreateDepartment(ctx, testOrgID, inventory.DepartmentCreate{Name: "研发部"})
	if err != nil {
		t.Fatalf("CreateDepartment(研发部): %v", err)
	}
	platform, err := store.CreateDepartment(ctx, testOrgID, inventory.DepartmentCreate{Name: "平台组", ParentID: &rd.ID})
	if err != nil {
		t.Fatalf("CreateDepartment(平台组): %v", err)
	}

	insertTestEndpoint(t, store, testOrgID, "00000000-0000-4000-8000-000000000101", "host-a", rd.ID)
	insertTestEndpoint(t, store, testOrgID, "00000000-0000-4000-8000-000000000102", "host-b", rd.ID)
	insertTestEndpoint(t, store, testOrgID, "00000000-0000-4000-8000-000000000103", "host-c", platform.ID)
	insertTestEndpoint(t, store, testOrgID, "00000000-0000-4000-8000-000000000104", "host-d", "")

	items, unassigned, err := store.ListDepartments(ctx, testOrgID, "")
	if err != nil {
		t.Fatalf("ListDepartments: %v", err)
	}
	if unassigned != 1 {
		t.Fatalf("unassigned = %d，期望 1", unassigned)
	}
	byID := map[string]inventory.Department{}
	for _, d := range items {
		byID[d.ID] = d
	}
	if got := byID[rd.ID]; got.DirectEndpointCount != 2 || got.TotalEndpointCount != 3 {
		t.Fatalf("研发部 counts = %+v", got)
	}
	if got := byID[platform.ID]; got.DirectEndpointCount != 1 || got.TotalEndpointCount != 1 {
		t.Fatalf("平台组 counts = %+v", got)
	}
	if got := byID[platform.ID]; len(got.Path) != 2 || got.Path[0].ID != rd.ID {
		t.Fatalf("平台组 path = %+v", got.Path)
	}

	// q keeps the matched node and its ancestors so the console can render the
	// full path.
	filtered, _, err := store.ListDepartments(ctx, testOrgID, "平台")
	if err != nil {
		t.Fatalf("ListDepartments(q): %v", err)
	}
	if len(filtered) != 2 || filtered[0].ID != rd.ID || filtered[1].ID != platform.ID {
		t.Fatalf("filtered = %+v", filtered)
	}
}

func TestUpdateDepartmentRejectsCycle(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, testOrgID, "org-a", "admin")

	a, err := store.CreateDepartment(ctx, testOrgID, inventory.DepartmentCreate{Name: "A"})
	if err != nil {
		t.Fatalf("CreateDepartment(A): %v", err)
	}
	b, err := store.CreateDepartment(ctx, testOrgID, inventory.DepartmentCreate{Name: "B", ParentID: &a.ID})
	if err != nil {
		t.Fatalf("CreateDepartment(B): %v", err)
	}
	c, err := store.CreateDepartment(ctx, testOrgID, inventory.DepartmentCreate{Name: "C", ParentID: &b.ID})
	if err != nil {
		t.Fatalf("CreateDepartment(C): %v", err)
	}

	if _, err := store.UpdateDepartment(ctx, testOrgID, a.ID, inventory.DepartmentUpdate{
		ParentID: &c.ID, ParentIDSet: true,
	}); !errors.Is(err, inventory.ErrDepartmentCycle) {
		t.Fatalf("移动到后代应报 cycle，得到 %v", err)
	}
	if _, err := store.UpdateDepartment(ctx, testOrgID, a.ID, inventory.DepartmentUpdate{
		ParentID: &a.ID, ParentIDSet: true,
	}); !errors.Is(err, inventory.ErrDepartmentCycle) {
		t.Fatalf("移动到自身应报 cycle，得到 %v", err)
	}
}

func TestDepartmentDepthIsNotLimited(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, testOrgID, "org-a", "admin")

	// 不同公司的组织层级差异很大，创建与移动都不设层级上限。
	var parentID *string
	var chain []inventory.Department
	for i := 0; i < 12; i++ {
		dept, err := store.CreateDepartment(ctx, testOrgID, inventory.DepartmentCreate{
			Name:     fmt.Sprintf("部门-%02d", i+1),
			ParentID: parentID,
		})
		if err != nil {
			t.Fatalf("CreateDepartment(第 %d 层): %v", i+1, err)
		}
		chain = append(chain, dept)
		parentID = &dept.ID
	}
	if got := len(chain[11].Path); got != 12 {
		t.Fatalf("第 12 层部门 path 长度 = %d，期望 12", got)
	}

	// 带子树的部门移动到深处时同样不限层级。
	extra, err := store.CreateDepartment(ctx, testOrgID, inventory.DepartmentCreate{Name: "独立组"})
	if err != nil {
		t.Fatalf("CreateDepartment(独立组): %v", err)
	}
	child, err := store.CreateDepartment(ctx, testOrgID, inventory.DepartmentCreate{Name: "独立子组", ParentID: &extra.ID})
	if err != nil {
		t.Fatalf("CreateDepartment(独立子组): %v", err)
	}
	moved, err := store.UpdateDepartment(ctx, testOrgID, extra.ID, inventory.DepartmentUpdate{
		ParentID: &chain[10].ID, ParentIDSet: true,
	})
	if err != nil {
		t.Fatalf("移动带子树部门到第 12 层: %v", err)
	}
	if got := len(moved.Path); got != 12 {
		t.Fatalf("移动后部门 path 长度 = %d，期望 12", got)
	}
	movedChild, err := store.GetDepartment(ctx, testOrgID, child.ID)
	if err != nil {
		t.Fatalf("GetDepartment(独立子组): %v", err)
	}
	if got := len(movedChild.Path); got != 13 {
		t.Fatalf("移动后子部门 path 长度 = %d，期望 13", got)
	}
}

func TestDeleteDepartmentRequiresStrategyForAssignedEndpoints(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, testOrgID, "org-a", "admin")

	root, err := store.CreateDepartment(ctx, testOrgID, inventory.DepartmentCreate{Name: "研发部"})
	if err != nil {
		t.Fatalf("CreateDepartment: %v", err)
	}
	child, err := store.CreateDepartment(ctx, testOrgID, inventory.DepartmentCreate{Name: "平台组", ParentID: &root.ID})
	if err != nil {
		t.Fatalf("CreateDepartment(child): %v", err)
	}
	insertTestEndpoint(t, store, testOrgID, "00000000-0000-4000-8000-000000000111", "host-a", child.ID)

	for _, strategy := range []inventory.DepartmentDeleteStrategy{"", "bogus"} {
		if _, err := store.DeleteDepartment(ctx, testOrgID, child.ID, strategy); !errors.Is(err, inventory.ErrDepartmentDeleteStrategyRequired) {
			t.Fatalf("strategy %q 应报 required，得到 %v", strategy, err)
		}
	}

	// A root department cannot reassign its endpoints to a parent. Use a
	// separate root without children so has_children does not short-circuit.
	rootOnly, err := store.CreateDepartment(ctx, testOrgID, inventory.DepartmentCreate{Name: "财务部"})
	if err != nil {
		t.Fatalf("CreateDepartment(rootOnly): %v", err)
	}
	insertTestEndpoint(t, store, testOrgID, "00000000-0000-4000-8000-000000000112", "host-b", rootOnly.ID)
	if _, err := store.DeleteDepartment(ctx, testOrgID, rootOnly.ID, inventory.DepartmentReassignParent); !errors.Is(err, inventory.ErrDepartmentNoParent) {
		t.Fatalf("根部门 reassign 应报 no_parent，得到 %v", err)
	}
}

func TestDeleteDepartmentReassignParentMovesEndpoints(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, testOrgID, "org-a", "admin")

	root, err := store.CreateDepartment(ctx, testOrgID, inventory.DepartmentCreate{Name: "研发部"})
	if err != nil {
		t.Fatalf("CreateDepartment(root): %v", err)
	}
	child, err := store.CreateDepartment(ctx, testOrgID, inventory.DepartmentCreate{Name: "平台组", ParentID: &root.ID})
	if err != nil {
		t.Fatalf("CreateDepartment(child): %v", err)
	}
	endpointID := "00000000-0000-4000-8000-000000000121"
	insertTestEndpoint(t, store, testOrgID, endpointID, "host-a", child.ID)

	result, err := store.DeleteDepartment(ctx, testOrgID, child.ID, inventory.DepartmentReassignParent)
	if err != nil {
		t.Fatalf("DeleteDepartment: %v", err)
	}
	if result.AffectedCount != 1 || result.Department.ID != child.ID {
		t.Fatalf("结果 = %+v", result)
	}

	ep, err := store.GetEndpoint(ctx, testOrgID, endpointID)
	if err != nil {
		t.Fatalf("GetEndpoint: %v", err)
	}
	if ep.GroupID == nil || *ep.GroupID != root.ID {
		t.Fatalf("终端应迁移到父部门 %s，得到 %+v", root.ID, ep.GroupID)
	}
	if _, err := store.GetDepartment(ctx, testOrgID, child.ID); !errors.Is(err, inventory.ErrDepartmentNotFound) {
		t.Fatalf("删除后查询应 not_found，得到 %v", err)
	}
}

func TestBulkAssignOwnerPartialFailure(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, testOrgID, "org-a", "admin")

	epID := "00000000-0000-4000-8000-000000000131"
	missingID := "00000000-0000-4000-8000-00000000dead"
	insertTestEndpoint(t, store, testOrgID, epID, "host-a", "")

	updated, failed, err := store.BulkAssignEndpointOwner(ctx, testOrgID, []string{epID, missingID},
		inventory.EndpointOwner{Name: "李晨", Account: "lichen"})
	if err != nil {
		t.Fatalf("BulkAssignEndpointOwner: %v", err)
	}
	if updated != 1 {
		t.Fatalf("updated = %d，期望 1", updated)
	}
	if len(failed) != 1 || failed[0].EndpointID != missingID || failed[0].Code != "endpoint_not_found" {
		t.Fatalf("failed = %+v", failed)
	}

	ep, err := store.GetEndpoint(ctx, testOrgID, epID)
	if err != nil {
		t.Fatalf("GetEndpoint: %v", err)
	}
	if ep.Owner == nil || ep.Owner.Name != "李晨" || ep.Owner.Account != "lichen" {
		t.Fatalf("owner = %+v", ep.Owner)
	}
}

func TestListEndpointsDepartmentFilters(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, testOrgID, "org-a", "admin")

	root, err := store.CreateDepartment(ctx, testOrgID, inventory.DepartmentCreate{Name: "研发部"})
	if err != nil {
		t.Fatalf("CreateDepartment(root): %v", err)
	}
	child, err := store.CreateDepartment(ctx, testOrgID, inventory.DepartmentCreate{Name: "平台组", ParentID: &root.ID})
	if err != nil {
		t.Fatalf("CreateDepartment(child): %v", err)
	}
	rootEp := "00000000-0000-4000-8000-000000000151"
	childEp := "00000000-0000-4000-8000-000000000152"
	unassignedEp := "00000000-0000-4000-8000-000000000153"
	insertTestEndpoint(t, store, testOrgID, rootEp, "host-root", root.ID)
	insertTestEndpoint(t, store, testOrgID, childEp, "host-child", child.ID)
	insertTestEndpoint(t, store, testOrgID, unassignedEp, "host-free", "")
	if err := store.AssignEndpointOwner(ctx, testOrgID, childEp, inventory.EndpointOwner{Name: "李晨", Account: "lichen"}); err != nil {
		t.Fatalf("AssignEndpointOwner: %v", err)
	}

	tests := []struct {
		name   string
		filter inventory.EndpointFilter
		want   int
	}{
		{"direct", inventory.EndpointFilter{DepartmentID: root.ID}, 1},
		{"descendants", inventory.EndpointFilter{DepartmentID: root.ID, IncludeDescendants: true}, 2},
		{"unassigned", inventory.EndpointFilter{Unassigned: true}, 1},
		{"owner search", inventory.EndpointFilter{Query: "李晨"}, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			eps, _, err := store.ListEndpoints(ctx, testOrgID, "", 50, tc.filter)
			if err != nil {
				t.Fatalf("ListEndpoints: %v", err)
			}
			if len(eps) != tc.want {
				t.Fatalf("got %d endpoints，期望 %d: %+v", len(eps), tc.want, eps)
			}
		})
	}
}

func TestBulkAssignDepartmentMovesEndpoints(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, testOrgID, "org-a", "admin")

	dept, err := store.CreateDepartment(ctx, testOrgID, inventory.DepartmentCreate{Name: "研发部"})
	if err != nil {
		t.Fatalf("CreateDepartment: %v", err)
	}
	ep1 := "00000000-0000-4000-8000-000000000141"
	ep2 := "00000000-0000-4000-8000-000000000142"
	missingID := "00000000-0000-4000-8000-00000000beef"
	insertTestEndpoint(t, store, testOrgID, ep1, "host-a", "")
	insertTestEndpoint(t, store, testOrgID, ep2, "host-b", "")

	updated, failed, err := store.BulkAssignEndpointDepartment(ctx, testOrgID, []string{ep1, ep2, missingID}, &dept.ID)
	if err != nil {
		t.Fatalf("BulkAssignEndpointDepartment: %v", err)
	}
	if updated != 2 {
		t.Fatalf("updated = %d", updated)
	}
	if len(failed) != 1 || failed[0].Code != "endpoint_not_found" {
		t.Fatalf("failed = %+v", failed)
	}

	items, _, err := store.ListDepartments(ctx, testOrgID, "")
	if err != nil {
		t.Fatalf("ListDepartments: %v", err)
	}
	if len(items) != 1 || items[0].DirectEndpointCount != 2 {
		t.Fatalf("部门计数 = %+v", items)
	}
}
