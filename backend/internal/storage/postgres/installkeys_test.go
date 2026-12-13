package postgres

import (
	"context"
	"errors"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func TestInstallKeyScopedByDepartment(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")
	deptID := "00000000-0000-4000-8000-0000000000aa"
	// created_by 是 uuid 列：生产调用方总是传真实用户 ID，空串会被
	// PostgreSQL 拒绝（22P02）。
	const actor = "00000000-0000-4000-8000-000000000002"

	orgKey, err := store.EnsureInstallKey(ctx, orgID, nil, "org", "p1", "hash-org", "cipher-org", actor)
	if err != nil || orgKey.DepartmentID != nil {
		t.Fatalf("组织级密钥: key=%+v err=%v", orgKey, err)
	}
	deptKey, err := store.EnsureInstallKey(ctx, orgID, &deptID, "dept", "p2", "hash-dept", "cipher-dept", actor)
	if err != nil || deptKey.DepartmentID == nil || *deptKey.DepartmentID != deptID {
		t.Fatalf("部门密钥: key=%+v err=%v", deptKey, err)
	}

	// 同范围重复 Ensure 返回同一条。
	again, err := store.EnsureInstallKey(ctx, orgID, &deptID, "dept", "p3", "hash-dept-2", "cipher-2", actor)
	if err != nil || again.ID != deptKey.ID {
		t.Fatalf("Ensure 应幂等: %+v err=%v", again, err)
	}

	// 轮换部门密钥不得吊销组织级密钥。
	if _, err := store.RotateInstallKey(ctx, orgID, &deptID, "dept", "p4", "hash-dept-new", "cipher-new", actor); err != nil {
		t.Fatalf("轮换部门密钥: %v", err)
	}
	if _, err := store.GetActiveInstallKey(ctx, orgID, nil); err != nil {
		t.Fatalf("组织级密钥应仍有效: %v", err)
	}

	// 吊销部门密钥后组织级密钥仍在。
	if err := store.RevokeInstallKey(ctx, orgID, &deptID); err != nil {
		t.Fatalf("吊销部门密钥: %v", err)
	}
	if _, err := store.GetActiveInstallKey(ctx, orgID, &deptID); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("部门密钥应已吊销，得到 %v", err)
	}
	if _, err := store.GetActiveInstallKey(ctx, orgID, nil); err != nil {
		t.Fatalf("组织级密钥不受影响: %v", err)
	}
}

func TestDeleteDepartmentRevokesScopedInstallKeys(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	dept, err := store.CreateDepartment(ctx, orgID, inventory.DepartmentCreate{Name: "研发部"})
	if err != nil {
		t.Fatalf("CreateDepartment: %v", err)
	}
	if _, err := store.EnsureInstallKey(ctx, orgID, &dept.ID, "dept", "p1", "hash-1", "cipher-1", "00000000-0000-4000-8000-000000000002"); err != nil {
		t.Fatalf("EnsureInstallKey: %v", err)
	}
	if _, err := store.DeleteDepartment(ctx, orgID, dept.ID, inventory.DepartmentUnassign); err != nil {
		t.Fatalf("DeleteDepartment: %v", err)
	}
	if _, err := store.GetActiveInstallKey(ctx, orgID, &dept.ID); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("部门删除后密钥应吊销，得到 %v", err)
	}
}
