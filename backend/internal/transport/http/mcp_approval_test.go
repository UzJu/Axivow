package httptransport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

type fakeRuntimeToolStore struct {
	inventory.AssetStore

	refreshOrg   string
	refreshCalls int
	refreshErr   error

	listOrg    string
	listFilter inventory.RuntimeToolFilter
	listLimit  int
	listOffset int
	listItems  []inventory.RuntimeToolDefinition
	listTotal  int64
	listErr    error

	approveArgs []string
	revokeArgs  []string
	approval    inventory.AssetHashApproval
	writeErr    error
}

func (f *fakeRuntimeToolStore) RefreshRuntimeToolDefinitions(_ context.Context, orgID string) (int64, error) {
	f.refreshOrg = orgID
	f.refreshCalls++
	return int64(len(f.listItems)), f.refreshErr
}

func (f *fakeRuntimeToolStore) ListRuntimeToolDefinitions(_ context.Context, orgID string, filter inventory.RuntimeToolFilter, limit, offset int) ([]inventory.RuntimeToolDefinition, int64, error) {
	f.listOrg = orgID
	f.listFilter = filter
	f.listLimit = limit
	f.listOffset = offset
	return f.listItems, f.listTotal, f.listErr
}

func (f *fakeRuntimeToolStore) ApproveAssetHash(_ context.Context, orgID, assetID, hashKind, hash, note, actorID string) (inventory.AssetHashApproval, error) {
	f.approveArgs = []string{orgID, assetID, hashKind, hash, note, actorID}
	return f.approval, f.writeErr
}

func (f *fakeRuntimeToolStore) RevokeAssetHash(_ context.Context, orgID, assetID, hashKind, hash, actorID string) (inventory.AssetHashApproval, error) {
	f.revokeArgs = []string{orgID, assetID, hashKind, hash, actorID}
	return f.approval, f.writeErr
}

func runtimeToolRequest(method, target, body string) *http.Request {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	return req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{ID: "user-1", OrganizationID: "org-1"},
	}))
}

func TestListRuntimeToolDefinitionsRefreshesAndParsesFilters(t *testing.T) {
	store := &fakeRuntimeToolStore{
		listItems: []inventory.RuntimeToolDefinition{{
			AssetID: "asset-1", Server: "filesystem", Tool: "read_file", Scope: "model_visible",
			ContentHash: "hash-a", DriftStatus: inventory.MCPToolApprovalUnapproved,
		}},
		listTotal: 1,
	}
	s := &server{assets: store}
	rec := httptest.NewRecorder()
	s.handleListRuntimeToolDefinitions(rec, runtimeToolRequest(http.MethodGet,
		"/api/v1/mcp-tools/definitions?server=filesystem&tool=read_file&scope=model_visible&status=unapproved&limit=25&offset=5", ""))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if store.refreshOrg != "org-1" || store.refreshCalls != 1 {
		t.Fatalf("刷新调用 = %q/%d，期望 org-1/1", store.refreshOrg, store.refreshCalls)
	}
	if store.listOrg != "org-1" {
		t.Fatalf("列表组织 = %q", store.listOrg)
	}
	want := inventory.RuntimeToolFilter{Server: "filesystem", Tool: "read_file", Scope: "model_visible", Status: "unapproved"}
	if store.listFilter != want {
		t.Fatalf("filter = %+v，期望 %+v", store.listFilter, want)
	}
	if store.listLimit != 25 || store.listOffset != 5 {
		t.Fatalf("分页 = %d/%d", store.listLimit, store.listOffset)
	}
	var body struct {
		Items  []inventory.RuntimeToolDefinition `json:"items"`
		Total  int64                             `json:"total"`
		Limit  int                               `json:"limit"`
		Offset int                               `json:"offset"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	if len(body.Items) != 1 || body.Items[0].DriftStatus != inventory.MCPToolApprovalUnapproved {
		t.Fatalf("items = %+v", body.Items)
	}
	if body.Total != 1 || body.Limit != 25 || body.Offset != 5 {
		t.Fatalf("分页响应 = %+v", body)
	}
}

func TestListRuntimeToolDefinitionsRejectsUnknownStatusAndMissingStore(t *testing.T) {
	store := &fakeRuntimeToolStore{}
	s := &server{assets: store}
	rec := httptest.NewRecorder()
	s.handleListRuntimeToolDefinitions(rec, runtimeToolRequest(http.MethodGet, "/api/v1/mcp-tools/definitions?status=bogus", ""))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 status = %d，期望 400", rec.Code)
	}
	if store.refreshCalls != 0 {
		t.Fatal("非法筛选不应触发刷新")
	}

	rec = httptest.NewRecorder()
	(&server{}).handleListRuntimeToolDefinitions(rec, runtimeToolRequest(http.MethodGet, "/api/v1/mcp-tools/definitions", ""))
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("无 store 时 status = %d，期望 501", rec.Code)
	}
}

func TestApproveMCPToolHashWritesAudit(t *testing.T) {
	store := &fakeRuntimeToolStore{approval: inventory.AssetHashApproval{
		AssetID: "asset-1", HashKind: inventory.MCPHashKindContent, Hash: "hash-a",
		Status: inventory.MCPHashApprovalApproved, ApprovedBy: "user-1",
	}}
	ident := &recordingIdentity{}
	s := &server{assets: store, identity: ident}
	rec := httptest.NewRecorder()
	s.handleApproveMCPToolHash(rec, runtimeToolRequest(http.MethodPost, "/api/v1/mcp-tools/definitions/approve",
		`{"asset_id":"asset-1","hash_kind":"content","hash":" hash-a ","note":"首次审批"}`))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	want := []string{"org-1", "asset-1", "content", "hash-a", "首次审批", "user-1"}
	if len(store.approveArgs) != len(want) {
		t.Fatalf("审批参数 = %+v", store.approveArgs)
	}
	for i := range want {
		if store.approveArgs[i] != want[i] {
			t.Fatalf("审批参数[%d] = %q，期望 %q", i, store.approveArgs[i], want[i])
		}
	}
	if len(ident.records) != 1 {
		t.Fatalf("审计记录数 = %d，期望 1", len(ident.records))
	}
	got := ident.records[0]
	if got.Action != "asset.hash.approve" || got.TargetType != "asset" || got.TargetID != "asset-1" || got.ActorID != "user-1" {
		t.Fatalf("审计记录 = %+v", got)
	}
	if got.Diff["hash_kind"] != "content" || got.Diff["hash"] != "hash-a" {
		t.Fatalf("审计 diff = %+v", got.Diff)
	}
}

func TestRevokeMCPToolHashMapsNotFound(t *testing.T) {
	store := &fakeRuntimeToolStore{writeErr: inventory.ErrNotFound}
	ident := &recordingIdentity{}
	s := &server{assets: store, identity: ident}
	rec := httptest.NewRecorder()
	s.handleRevokeMCPToolHash(rec, runtimeToolRequest(http.MethodPost, "/api/v1/mcp-tools/definitions/revoke",
		`{"asset_id":"asset-1","hash_kind":"source","hash":"src-a"}`))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d，期望 404: %s", rec.Code, rec.Body.String())
	}
	if store.revokeArgs[3] != "src-a" {
		t.Fatalf("撤销参数 = %+v", store.revokeArgs)
	}
	if len(ident.records) != 0 {
		t.Fatalf("失败请求不应写成功审计: %+v", ident.records)
	}
}

func TestHashApprovalRejectsInvalidRequest(t *testing.T) {
	store := &fakeRuntimeToolStore{writeErr: errors.New("不应调用")}
	s := &server{assets: store}
	for _, body := range []string{
		`{"asset_id":"","hash_kind":"content","hash":"hash-a"}`,
		`{"asset_id":"asset-1","hash_kind":"bogus","hash":"hash-a"}`,
		`{"asset_id":"asset-1","hash_kind":"content","hash":""}`,
		`{"asset_id":"asset-1","hash_kind":"content","hash":"hash-a","unexpected":true}`,
	} {
		rec := httptest.NewRecorder()
		s.handleApproveMCPToolHash(rec, runtimeToolRequest(http.MethodPost, "/api/v1/mcp-tools/definitions/approve", body))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("body %s status = %d，期望 400: %s", body, rec.Code, rec.Body.String())
		}
	}
	if len(store.approveArgs) != 0 {
		t.Fatalf("非法请求不应调用存储: %+v", store.approveArgs)
	}
}
