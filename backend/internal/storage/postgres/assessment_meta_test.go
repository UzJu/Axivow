package postgres

import (
	"context"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

func TestListAssetVersionIDsByHashReturnsOnlySkillVersions(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	org := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, org, "hash-skill", "admin")
	var skillAsset, mcpAsset, skillVersion, mcpVersion string
	if err := store.pool.QueryRow(ctx, `INSERT INTO assets(organization_id,asset_type,name) VALUES($1,'skill','hash-skill') RETURNING id`, org).Scan(&skillAsset); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, `INSERT INTO assets(organization_id,asset_type,name) VALUES($1,'mcp','hash-mcp') RETURNING id`, org).Scan(&mcpAsset); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, `INSERT INTO asset_versions(organization_id,asset_id,version,content_hash,content_state) VALUES($1,$2,'v1','shared-hash','uploaded') RETURNING id`, org, skillAsset).Scan(&skillVersion); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, `INSERT INTO asset_versions(organization_id,asset_id,version,content_hash,content_state) VALUES($1,$2,'v1','shared-hash','uploaded') RETURNING id`, org, mcpAsset).Scan(&mcpVersion); err != nil {
		t.Fatal(err)
	}

	ids, err := store.ListAssetVersionIDsByHash(ctx, org, "shared-hash")
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 1 || ids[0] != skillVersion {
		t.Fatalf("ids = %v, want only skill version %s (mcp %s excluded)", ids, skillVersion, mcpVersion)
	}
}

func TestCreateRunWithMetaPersistsPolicyRevisionAndSandboxBinding(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	org := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, org, "manual-meta", "admin")
	var asset, version string
	if err := store.pool.QueryRow(ctx, `INSERT INTO assets(organization_id,asset_type,name) VALUES($1,'skill','manual-meta') RETURNING id`, org).Scan(&asset); err != nil {
		t.Fatal(err)
	}
	if err := store.pool.QueryRow(ctx, `INSERT INTO asset_versions(organization_id,asset_id,version,content_hash,content_state) VALUES($1,$2,'v1','h-meta','uploaded') RETURNING id`, org, asset).Scan(&version); err != nil {
		t.Fatal(err)
	}

	run, err := store.CreateRunWithMeta(ctx, org, version, "request-meta", "policy-1", []string{"static", "sandbox"},
		assessment.RequestConfig{SandboxPolicyRevision: "sandbox-policy-1"})
	if err != nil {
		t.Fatal(err)
	}
	if run.PolicyRevision != "policy-1" || run.Origin != "manual" {
		t.Fatalf("run origin/policy = %q / %q", run.Origin, run.PolicyRevision)
	}
	if run.RequestConfig.SandboxPolicyRevision != "sandbox-policy-1" {
		t.Fatalf("sandbox policy = %q", run.RequestConfig.SandboxPolicyRevision)
	}

	// A repeat submission with the same version and request hash reuses the
	// same run instead of creating a duplicate.
	again, err := store.CreateRunWithMeta(ctx, org, version, "request-meta", "policy-1", []string{"static", "sandbox"}, assessment.RequestConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != run.ID {
		t.Fatalf("idempotent create returned %q, want %q", again.ID, run.ID)
	}
}
