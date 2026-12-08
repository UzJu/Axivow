package inventory_test

import (
	"errors"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func TestBuildDepartmentForestComputesPathAndTotals(t *testing.T) {
	rd := "d-rd"
	rows := []inventory.Department{
		{ID: "d-rd", Name: "研发部", DirectEndpointCount: 0},
		{ID: "d-platform", ParentID: &rd, Name: "平台组", DirectEndpointCount: 2},
		{ID: "d-app", ParentID: &rd, Name: "应用组", DirectEndpointCount: 1},
	}
	got, err := inventory.BuildDepartmentForest(rows)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("nodes = %d", len(got))
	}
	if got[0].ID != "d-rd" || got[0].TotalEndpointCount != 3 {
		t.Fatalf("研发部 = %+v", got[0])
	}
	if got[1].ID != "d-platform" || got[1].TotalEndpointCount != 2 {
		t.Fatalf("平台组 = %+v", got[1])
	}
	if len(got[1].Path) != 2 || got[1].Path[0].Name != "研发部" || got[1].Path[1].Name != "平台组" {
		t.Fatalf("平台组 path = %+v", got[1].Path)
	}
	if got[2].ID != "d-app" || got[2].TotalEndpointCount != 1 {
		t.Fatalf("应用组 = %+v", got[2])
	}
}

func TestBuildDepartmentForestSupportsMultipleRootsSortedByName(t *testing.T) {
	rows := []inventory.Department{
		{ID: "d-z", Name: "财务部", DirectEndpointCount: 1},
		{ID: "d-a", Name: "研发部", DirectEndpointCount: 2},
	}
	got, err := inventory.BuildDepartmentForest(rows)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "研发部" || got[1].Name != "财务部" {
		t.Fatalf("order = %+v", got)
	}
}

func TestBuildDepartmentForestRejectsOrphan(t *testing.T) {
	missing := "d-missing"
	_, err := inventory.BuildDepartmentForest([]inventory.Department{
		{ID: "d-a", ParentID: &missing, Name: "孤儿"},
	})
	if err == nil {
		t.Fatal("期望孤儿节点报错")
	}
}

func TestBuildDepartmentForestRejectsCycle(t *testing.T) {
	a := "d-a"
	b := "d-b"
	_, err := inventory.BuildDepartmentForest([]inventory.Department{
		{ID: "d-a", ParentID: &b, Name: "A"},
		{ID: "d-b", ParentID: &a, Name: "B"},
	})
	if !errors.Is(err, inventory.ErrDepartmentCycle) {
		t.Fatalf("期望 cycle 错误，得到 %v", err)
	}
}
