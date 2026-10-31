package postgres

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func TestSkillArchiveHashAndBytesRoundTrip(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	archive := []byte("fake-gzip-archive-bytes")
	sum := sha256.Sum256(archive)
	sha := hex.EncodeToString(sum[:])

	if exists, err := store.SkillContentExists(ctx, orgID, sha); err != nil || exists {
		t.Fatalf("初始存在性 = %v, err = %v", exists, err)
	}

	content := inventory.SkillContent{SHA256: sha, Archive: archive, Manifest: []byte(`{"files":[]}`), ByteSize: int64(len(archive))}
	if err := store.StoreSkillContent(ctx, orgID, content); err != nil {
		t.Fatalf("StoreSkillContent: %v", err)
	}
	// Idempotent: a second store of the same hash does not create a duplicate.
	if err := store.StoreSkillContent(ctx, orgID, content); err != nil {
		t.Fatalf("重复 StoreSkillContent: %v", err)
	}

	got, err := store.GetSkillContent(ctx, orgID, sha)
	if err != nil {
		t.Fatalf("GetSkillContent: %v", err)
	}
	if !bytes.Equal(got.Archive, archive) {
		t.Fatal("archive 字节与原文不一致")
	}
	if got.ByteSize != int64(len(archive)) {
		t.Fatalf("byte_size = %d，期望 %d", got.ByteSize, len(archive))
	}
	if got.SHA256 != sha {
		t.Fatal("sha256 不一致")
	}
}

func TestAssetSnapshotIdempotencyAndTombstone(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "asset-test-host", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}

	asset := inventory.Asset{ID: "00000000-0000-4000-8000-00000000000b", AssetType: inventory.AssetTypeSkill, Name: "skill-1", Observed: true}
	version := inventory.AssetVersion{Version: "1.0", ContentHash: "hash-1", ContentState: "pending_upload", ByteSize: 10}
	obs := inventory.EndpointAssetObservation{EndpointID: endpoint.ID, SourceScope: "user-settings", SourceKey: "skill-1", SourcePath: "/path/1", PermissionState: "observed"}

	// Idempotent: upserting the same observation twice yields one row.
	if err := store.UpsertAssetObservation(ctx, orgID, asset, version, obs); err != nil {
		t.Fatalf("UpsertAssetObservation: %v", err)
	}
	if err := store.UpsertAssetObservation(ctx, orgID, asset, version, obs); err != nil {
		t.Fatalf("重复 UpsertAssetObservation: %v", err)
	}

	observations, err := store.GetAssetObservations(ctx, orgID, asset.ID)
	if err != nil {
		t.Fatalf("GetAssetObservations: %v", err)
	}
	if len(observations) != 1 {
		t.Fatalf("观测数 = %d，期望 1", len(observations))
	}

	// A second observation with a different source key.
	obs2 := obs
	obs2.SourceKey = "skill-2"
	obs2.SourcePath = "/path/2"
	if err := store.UpsertAssetObservation(ctx, orgID, asset, version, obs2); err != nil {
		t.Fatalf("UpsertAssetObservation(obs2): %v", err)
	}

	// A complete scan that only saw skill-1 tombstones skill-2.
	if err := store.TombstoneAbsentObservations(ctx, orgID, endpoint.ID, "user-settings", []string{"skill-1"}); err != nil {
		t.Fatalf("TombstoneAbsentObservations: %v", err)
	}

	observations, _ = store.GetAssetObservations(ctx, orgID, asset.ID)
	states := map[string]string{}
	for _, o := range observations {
		states[o.SourceKey] = o.State
	}
	if states["skill-1"] != "observed" {
		t.Fatalf("skill-1 状态 = %q，期望 observed", states["skill-1"])
	}
	if states["skill-2"] != "removed" {
		t.Fatalf("skill-2 状态 = %q，期望 removed", states["skill-2"])
	}
}
