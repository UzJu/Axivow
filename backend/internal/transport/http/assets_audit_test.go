package httptransport

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/audit"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// fakeContentAssets serves one version with downloadable content.
type fakeContentAssets struct {
	inventory.AssetStore
	versions []inventory.AssetVersion
	content  inventory.SkillContent
}

func (f *fakeContentAssets) GetAssetVersions(_ context.Context, _, _ string) ([]inventory.AssetVersion, error) {
	return f.versions, nil
}

func (f *fakeContentAssets) GetSkillContent(_ context.Context, _, _ string) (inventory.SkillContent, error) {
	return f.content, nil
}

// recordingIdentity captures audit records so the handler's audit trail can be
// asserted without a database.
type recordingIdentity struct {
	identity.Store
	records []audit.Record
}

func (r *recordingIdentity) AppendAudit(_ context.Context, _ string, rec audit.Record) error {
	r.records = append(r.records, rec)
	return nil
}

func TestAssetContentDownloadIsAudited(t *testing.T) {
	assets := &fakeContentAssets{
		versions: []inventory.AssetVersion{{
			AssetID: "a1", Version: "1", ContentHash: "sha-1", ContentState: "uploaded",
		}},
		content: inventory.SkillContent{SHA256: "sha-1", Archive: []byte("archive-bytes")},
	}
	ident := &recordingIdentity{}
	s := &server{assets: assets, identity: ident}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/assets/a1/content", nil)
	req.SetPathValue("id", "a1")
	req = req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{ID: "u1", OrganizationID: "org-1"},
	}))
	rec := httptest.NewRecorder()

	s.handleGetAssetContent(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if len(ident.records) != 1 {
		t.Fatalf("审计记录数 = %d，期望 1", len(ident.records))
	}
	got := ident.records[0]
	if got.Action != "asset.content.read" {
		t.Fatalf("审计动作 = %q，期望 asset.content.read", got.Action)
	}
	if got.TargetID != "a1" || got.ActorID != "u1" {
		t.Fatalf("审计目标/主体 = %+v", got)
	}
	if got.Diff["sha256"] != "sha-1" {
		t.Fatalf("审计未记录内容哈希: %+v", got.Diff)
	}
}
