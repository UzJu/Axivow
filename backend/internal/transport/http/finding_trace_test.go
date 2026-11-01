package httptransport

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

func TestFindingTraceHTTPAuthScopeAndEmptyGraph(t *testing.T) {
	handler, store, cfg := newTestServer(t)
	ctx := context.Background()
	db, err := sql.Open("pgx", cfg.DSN())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	org, err := store.GetOrganization(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := identity.HashPassword("123456")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ResetPasswordByUsername(ctx, org.ID, "admin", hash, false); err != nil {
		t.Fatal(err)
	}
	var asset, version, runID, findingID, emptyID string
	if err := db.QueryRowContext(ctx, `INSERT INTO assets(organization_id,asset_type,name) VALUES($1,'skill','trace-http') RETURNING id`, org.ID).Scan(&asset); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO asset_versions(organization_id,asset_id,version,content_hash) VALUES($1,$2,'v1','hash-http') RETURNING id`, org.ID, asset).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO assessment_runs(organization_id,asset_version_id,request_hash) VALUES($1,$2,'trace-http') RETURNING id`, org.ID, version).Scan(&runID); err != nil {
		t.Fatal(err)
	}
	traceJSON := `{"content_hash":"hash-http","truncated":false,"nodes":[{"id":"n0","kind":"source","file":"run.py","line":5,"label":"argv"},{"id":"n1","kind":"sink","file":"run.py","line":3,"column":1,"label":"os.system","severity":"high"}],"edges":[{"source":"n0","target":"n1","kind":"flow"}]}`
	if err := db.QueryRowContext(ctx, `INSERT INTO findings(organization_id,assessment_run_id,asset_id,content_hash,category,severity,detector,file,line,rule_id,trace) VALUES($1,$2,$3,'hash-http','unsafe.execution','high','static','run.py',3,'ast.python.os-system',$4) RETURNING id`, org.ID, runID, asset, traceJSON).Scan(&findingID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO findings(organization_id,assessment_run_id,asset_id,content_hash,category,severity,detector,file,line,rule_id) VALUES($1,$2,$3,'hash-http','instruction.injection','medium','static','SKILL.md',2,'instruction.ignore-safety') RETURNING id`, org.ID, runID, asset).Scan(&emptyID); err != nil {
		t.Fatal(err)
	}

	// 未登录必须 401，不能泄露 trace。
	unauth := httptest.NewRequest(http.MethodGet, "/api/v1/findings/"+findingID+"/trace", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, unauth)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("未登录 status=%d", rec.Code)
	}

	cookie, _ := loginForTest(t, handler, "admin", "123456")
	get := func(id string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/findings/"+id+"/trace", nil)
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	rec = get(findingID)
	if rec.Code != http.StatusOK {
		t.Fatalf("trace status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		FindingID   string `json:"finding_id"`
		ContentHash string `json:"content_hash"`
		Truncated   bool   `json:"truncated"`
		Nodes       []struct {
			ID       string `json:"id"`
			Kind     string `json:"kind"`
			File     string `json:"file"`
			Line     int    `json:"line"`
			Label    string `json:"label"`
			Severity string `json:"severity"`
		} `json:"nodes"`
		Edges []struct {
			Source string `json:"source"`
			Target string `json:"target"`
			Kind   string `json:"kind"`
		} `json:"edges"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.FindingID != findingID || body.ContentHash != "hash-http" || body.Truncated || len(body.Nodes) != 2 || len(body.Edges) != 1 {
		t.Fatalf("trace 响应错误：%s", rec.Body.String())
	}
	if body.Nodes[0].Kind != "source" || body.Nodes[1].Severity != "high" || body.Edges[0].Source != "n0" || body.Edges[0].Kind != "flow" {
		t.Fatalf("trace 节点错误：%s", rec.Body.String())
	}

	// 没有 AST 数据流的 finding 返回合成的证据链路，而不是 500 或空图。
	rec = get(emptyID)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"origin":"evidence"`) ||
		!strings.Contains(rec.Body.String(), `"kind":"evidence"`) ||
		!strings.Contains(rec.Body.String(), `"kind":"conclusion"`) {
		t.Fatalf("无 AST trace 的 finding 应返回证据链路：%d %s", rec.Code, rec.Body.String())
	}

	// 其他组织的 finding 不可见。
	if _, err := db.ExecContext(ctx, `INSERT INTO organizations(id,name) VALUES('00000000-0000-4000-8000-000000000099','foreign')`); err != nil {
		t.Fatal(err)
	}
	var foreignAsset, foreignVersion, foreignRun, foreignFinding string
	if err := db.QueryRowContext(ctx, `INSERT INTO assets(organization_id,asset_type,name) VALUES('00000000-0000-4000-8000-000000000099','skill','foreign') RETURNING id`).Scan(&foreignAsset); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO asset_versions(organization_id,asset_id,version,content_hash) VALUES('00000000-0000-4000-8000-000000000099',$1,'v1','foreign-hash') RETURNING id`, foreignAsset).Scan(&foreignVersion); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO assessment_runs(organization_id,asset_version_id,request_hash) VALUES('00000000-0000-4000-8000-000000000099',$1,'foreign-trace') RETURNING id`, foreignVersion).Scan(&foreignRun); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO findings(organization_id,assessment_run_id,asset_id,content_hash,category,severity,detector,file,rule_id,trace) VALUES('00000000-0000-4000-8000-000000000099',$1,$2,'foreign-hash','unsafe.execution','high','static','x.py','ast.python.os-system','{"content_hash":"foreign-hash","nodes":[],"edges":[]}') RETURNING id`, foreignRun, foreignAsset).Scan(&foreignFinding); err != nil {
		t.Fatal(err)
	}
	if rec := get(foreignFinding); rec.Code != http.StatusNotFound {
		t.Fatalf("跨组织 trace 应 404，实际 %d", rec.Code)
	}
	if rec := get("00000000-0000-4000-8000-0000000000ff"); rec.Code != http.StatusNotFound {
		t.Fatalf("不存在 finding 应 404，实际 %d", rec.Code)
	}
}
