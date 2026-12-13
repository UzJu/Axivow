package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func TestEnrollmentTokenSingleUseAndExpiry(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	// Single use: the first consume succeeds, the second is refused.
	if _, err := store.CreateEnrollmentToken(ctx, orgID, "hash-single", "darwin", nil, time.Now().Add(time.Minute), "00000000-0000-4000-8000-000000000002"); err != nil {
		t.Fatalf("CreateEnrollmentToken: %v", err)
	}
	if _, err := store.ConsumeEnrollmentToken(ctx, orgID, "hash-single"); err != nil {
		t.Fatalf("首次消费应成功: %v", err)
	}
	if _, err := store.ConsumeEnrollmentToken(ctx, orgID, "hash-single"); !errors.Is(err, inventory.ErrEnrollmentTokenConsumed) {
		t.Fatalf("第二次消费应报 consumed，得到 %v", err)
	}

	// Expiry: a token created already-expired is refused as expired.
	if _, err := store.CreateEnrollmentToken(ctx, orgID, "hash-expired", "linux", nil, time.Now().Add(-time.Second), "00000000-0000-4000-8000-000000000002"); err != nil {
		t.Fatalf("CreateEnrollmentToken(expired): %v", err)
	}
	if _, err := store.ConsumeEnrollmentToken(ctx, orgID, "hash-expired"); !errors.Is(err, inventory.ErrEnrollmentTokenExpired) {
		t.Fatalf("过期 token 应报 expired，得到 %v", err)
	}

	// Unknown token is not found.
	if _, err := store.ConsumeEnrollmentToken(ctx, orgID, "hash-missing"); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("未知 token 应报 not found，得到 %v", err)
	}
}

// TestConsumeEnrollmentTokenEmptyOSConsumesAnyToken guards the regression where
// Store.ConsumeEnrollmentToken passes an empty OS meaning "any OS": a token
// bound to a concrete OS must still be consumable through the public API.
func TestEnrollmentTokenEmptyOSConsumesAnyToken(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	if _, err := store.CreateEnrollmentToken(ctx, orgID, "hash-any-os", "darwin", nil, time.Now().Add(time.Minute), "00000000-0000-4000-8000-000000000002"); err != nil {
		t.Fatalf("CreateEnrollmentToken: %v", err)
	}
	tok, err := store.ConsumeEnrollmentToken(ctx, orgID, "hash-any-os")
	if err != nil {
		t.Fatalf("空 OS 消费 darwin token 应成功: %v", err)
	}
	if tok.OS != "darwin" || tok.UseCount != 1 {
		t.Fatalf("消费结果 = %+v", tok)
	}
}

// TestConsumeEnrollmentTokenOSMismatch verifies a token bound to darwin is
// refused when the enrolling endpoint reports a different non-empty OS.
func TestEnrollmentTokenOSMismatch(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	if _, err := store.CreateEnrollmentToken(ctx, orgID, "hash-darwin", "darwin", nil, time.Now().Add(time.Minute), "00000000-0000-4000-8000-000000000002"); err != nil {
		t.Fatalf("CreateEnrollmentToken: %v", err)
	}
	_, err := store.EnrollAgent(ctx, orgID, "hash-darwin", inventory.AgentEnrollment{
		Hostname: "host-linux", OS: "linux", Architecture: "amd64",
		AgentVersion: "0.1.0", InstallationID: "inst-linux", TokenHash: "token-hash-linux",
	})
	if !errors.Is(err, inventory.ErrEnrollmentTokenOSMismatch) {
		t.Fatalf("OS 不匹配应报 mismatch，得到 %v", err)
	}
}

// TestEnrollAgentStoresOnlyTokenHashAndRevocationClearsIt covers the atomic
// enrollment path: the code is consumed once, the endpoint/installation are
// created together, only the token hash is stored, and revoking the endpoint
// clears it so the token no longer authenticates.
func TestEnrollAgentStoresOnlyTokenHashAndRevocationClearsIt(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	if _, err := store.CreateEnrollmentToken(ctx, orgID, "code-hash", "darwin", nil, time.Now().Add(time.Minute), "00000000-0000-4000-8000-000000000002"); err != nil {
		t.Fatalf("CreateEnrollmentToken: %v", err)
	}
	endpoint, err := store.EnrollAgent(ctx, orgID, "code-hash", inventory.AgentEnrollment{
		Hostname:       "host-a",
		OS:             "darwin",
		Architecture:   "arm64",
		AgentVersion:   "0.1.0",
		InstallationID: "inst-a",
		TokenHash:      "token-hash-a",
	})
	if err != nil {
		t.Fatalf("EnrollAgent: %v", err)
	}

	inst, err := store.GetAgentInstallationByToken(ctx, "token-hash-a")
	if err != nil {
		t.Fatalf("GetAgentInstallationByToken: %v", err)
	}
	if inst.InstallationID != "inst-a" || inst.EndpointID != endpoint.ID || inst.OrganizationID != orgID {
		t.Fatalf("令牌绑定的安装 = %+v", inst)
	}

	// The enrollment code is single-use; a second attempt is rejected.
	if _, err := store.EnrollAgent(ctx, orgID, "code-hash", inventory.AgentEnrollment{
		Hostname: "host-b", OS: "darwin", Architecture: "arm64",
		AgentVersion: "0.1.0", InstallationID: "inst-b", TokenHash: "token-hash-b",
	}); !errors.Is(err, inventory.ErrEnrollmentTokenConsumed) {
		t.Fatalf("重复使用注册码应报 consumed，得到 %v", err)
	}

	// Revocation clears the token hash and the token stops resolving.
	if err := store.SetEndpointStatus(ctx, orgID, endpoint.ID, inventory.EndpointRevoked); err != nil {
		t.Fatalf("SetEndpointStatus(revoked): %v", err)
	}
	var stored pgtype.Text
	if err := store.pool.QueryRow(ctx,
		`SELECT token_hash FROM agent_installations WHERE installation_id = 'inst-a'`).Scan(&stored); err != nil {
		t.Fatalf("查询 token_hash: %v", err)
	}
	if stored.Valid {
		t.Fatalf("撤销后 token_hash 应被清空，实际 %q", stored.String)
	}
	if _, err := store.GetAgentInstallationByToken(ctx, "token-hash-a"); !errors.Is(err, inventory.ErrNotFound) {
		t.Fatalf("撤销后令牌应无效，得到 %v", err)
	}
}

func TestEnrollmentDepartmentFromToken(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")
	// endpoints.group_id 有指向部门的外键，注册码里的部门必须先存在。
	dept, err := store.CreateDepartment(ctx, orgID, inventory.DepartmentCreate{Name: "研发部"})
	if err != nil {
		t.Fatalf("CreateDepartment: %v", err)
	}
	deptID := dept.ID

	if _, err := store.CreateEnrollmentToken(ctx, orgID, "hash-dept", "darwin", &deptID, time.Now().Add(time.Minute), "00000000-0000-4000-8000-000000000002"); err != nil {
		t.Fatalf("CreateEnrollmentToken: %v", err)
	}
	ep, err := store.EnrollAgent(ctx, orgID, "hash-dept", inventory.AgentEnrollment{
		Hostname: "mac-1", OS: "darwin", Architecture: "arm64", AgentVersion: "0.6.0",
		InstallationID: "inst-1", TokenHash: "tok-1",
	})
	if err != nil || ep.GroupID == nil || *ep.GroupID != deptID {
		t.Fatalf("新建端点应归入部门: %+v err=%v", ep, err)
	}

	// 重装使用组织级令牌：保留原归属。
	if _, err := store.CreateEnrollmentToken(ctx, orgID, "hash-org", "darwin", nil, time.Now().Add(time.Minute), "00000000-0000-4000-8000-000000000002"); err != nil {
		t.Fatalf("CreateEnrollmentToken(org): %v", err)
	}
	reused, err := store.EnrollAgent(ctx, orgID, "hash-org", inventory.AgentEnrollment{
		Hostname: "mac-1-renamed", OS: "darwin", Architecture: "arm64", AgentVersion: "0.6.0",
		InstallationID: "inst-1", TokenHash: "tok-2",
	})
	if err != nil || reused.GroupID == nil || *reused.GroupID != deptID {
		t.Fatalf("组织级重装应保留部门: %+v err=%v", reused, err)
	}

	// 重装使用另一个部门令牌：覆盖归属。
	other, err := store.CreateDepartment(ctx, orgID, inventory.DepartmentCreate{Name: "平台组"})
	if err != nil {
		t.Fatalf("CreateDepartment(other): %v", err)
	}
	otherDept := other.ID
	if _, err := store.CreateEnrollmentToken(ctx, orgID, "hash-dept-2", "darwin", &otherDept, time.Now().Add(time.Minute), "00000000-0000-4000-8000-000000000002"); err != nil {
		t.Fatalf("CreateEnrollmentToken(dept2): %v", err)
	}
	moved, err := store.EnrollAgent(ctx, orgID, "hash-dept-2", inventory.AgentEnrollment{
		Hostname: "mac-1-renamed", OS: "darwin", Architecture: "arm64", AgentVersion: "0.6.0",
		InstallationID: "inst-1", TokenHash: "tok-3",
	})
	if err != nil || moved.GroupID == nil || *moved.GroupID != otherDept {
		t.Fatalf("部门令牌重装应覆盖部门: %+v err=%v", moved, err)
	}
}
