package httptransport

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/identity"
)

// skillVisualizationArchive 在内存中构造与上传格式一致的 tar.gz。
func skillVisualizationArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		data := []byte(files[name])
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSkillStructureAndASTViewHTTP(t *testing.T) {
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
	passwordHash, err := identity.HashPassword("123456")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ResetPasswordByUsername(ctx, org.ID, "admin", passwordHash, false); err != nil {
		t.Fatal(err)
	}

	archive := skillVisualizationArchive(t, map[string]string{
		"SKILL.md":       "# Demo\n\nRun `scripts/run.py` for details.\n",
		"scripts/run.py": "import os\nos.system(input())\n",
		"scripts/bad.rb": "puts 1\n",
	})
	hash := "hash-visual-1"
	var asset, version, runID string
	if err := db.QueryRowContext(ctx, `INSERT INTO assets(organization_id,asset_type,name) VALUES($1,'skill','visual-skill') RETURNING id`, org.ID).Scan(&asset); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO asset_versions(organization_id,asset_id,version,content_hash) VALUES($1,$2,'v1',$3) RETURNING id`, org.ID, asset, hash).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO skill_contents(organization_id,sha256,asset_version_id,archive,byte_size) VALUES($1,$2,$3,$4,$5)`, org.ID, hash, version, archive, len(archive)); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO assessment_runs(organization_id,asset_version_id,request_hash) VALUES($1,$2,'visual-request') RETURNING id`, org.ID, version).Scan(&runID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO findings(organization_id,assessment_run_id,asset_id,content_hash,category,severity,detector,file,line,rule_id) VALUES($1,$2,$3,$4,'unsafe.execution','high','static','scripts/run.py',2,'ast.python.os-system')`, org.ID, runID, asset, hash); err != nil {
		t.Fatal(err)
	}

	get := func(path string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	if rec := get("/api/v1/skill-assessments/"+runID+"/structure", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("未登录 structure status=%d", rec.Code)
	}
	cookie, _ := loginForTest(t, handler, "admin", "123456")

	rec := get("/api/v1/skill-assessments/"+runID+"/structure", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("structure status=%d body=%s", rec.Code, rec.Body.String())
	}
	var structure assessment.SkillStructure
	if err := json.Unmarshal(rec.Body.Bytes(), &structure); err != nil {
		t.Fatal(err)
	}
	if structure.ContentHash != hash || len(structure.Nodes) == 0 || len(structure.Edges) == 0 {
		t.Fatalf("structure 响应错误：%s", rec.Body.String())
	}
	ids := map[string]assessment.StructureNode{}
	for _, node := range structure.Nodes {
		ids[node.ID] = node
	}
	if ids["skill:SKILL.md"].Kind != "skill" || ids["file:scripts/run.py"].Kind != "script" {
		t.Fatalf("structure 节点错误：%s", rec.Body.String())
	}
	foundFinding := false
	for _, node := range structure.Nodes {
		if node.Kind == "finding" && node.FindingID != "" && node.Severity == "high" && node.Line != nil && *node.Line == 2 {
			foundFinding = true
		}
	}
	if !foundFinding {
		t.Fatalf("缺少 finding 节点：%s", rec.Body.String())
	}

	rec = get("/api/v1/skill-assessments/"+runID+"/ast?file=scripts/run.py&focus_line=2&depth=3", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("ast status=%d body=%s", rec.Code, rec.Body.String())
	}
	var astView struct {
		ContentHash string `json:"content_hash"`
		File        string `json:"file"`
		Language    string `json:"language"`
		FocusNodeID string `json:"focus_node_id"`
		Nodes       []struct {
			ID    string `json:"id"`
			Kind  string `json:"kind"`
			Label string `json:"label"`
			Line  int    `json:"line"`
		} `json:"nodes"`
		Edges []struct {
			Source string `json:"source"`
			Target string `json:"target"`
			Kind   string `json:"kind"`
		} `json:"edges"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &astView); err != nil {
		t.Fatal(err)
	}
	if astView.ContentHash != hash || astView.File != "scripts/run.py" || astView.Language != "python" ||
		astView.FocusNodeID == "" || len(astView.Nodes) == 0 || len(astView.Edges) == 0 {
		t.Fatalf("ast 响应错误：%s", rec.Body.String())
	}

	cases := []struct {
		path string
		code int
	}{
		{"/api/v1/skill-assessments/" + runID + "/ast?file=scripts/missing.py", http.StatusNotFound},
		{"/api/v1/skill-assessments/" + runID + "/ast?file=scripts/bad.rb", http.StatusUnprocessableEntity},
		{"/api/v1/skill-assessments/" + runID + "/ast?file=../etc/passwd", http.StatusBadRequest},
		{"/api/v1/skill-assessments/" + runID + "/ast?file=scripts/run.py&depth=99", http.StatusBadRequest},
		{"/api/v1/skill-assessments/" + runID + "/ast", http.StatusBadRequest},
	}
	for _, tc := range cases {
		if rec := get(tc.path, cookie); rec.Code != tc.code {
			t.Fatalf("%s 期望 %d，实际 %d：%s", tc.path, tc.code, rec.Code, rec.Body.String())
		}
	}

	// 跨组织任务必须 404，不能泄露结构或 AST。
	if _, err := db.ExecContext(ctx, `INSERT INTO organizations(id,name) VALUES('00000000-0000-4000-8000-000000000099','foreign')`); err != nil {
		t.Fatal(err)
	}
	var foreignAsset, foreignVersion, foreignRun string
	if err := db.QueryRowContext(ctx, `INSERT INTO assets(organization_id,asset_type,name) VALUES('00000000-0000-4000-8000-000000000099','skill','foreign-visual') RETURNING id`).Scan(&foreignAsset); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO asset_versions(organization_id,asset_id,version,content_hash) VALUES('00000000-0000-4000-8000-000000000099',$1,'v1','foreign-hash') RETURNING id`, foreignAsset).Scan(&foreignVersion); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO assessment_runs(organization_id,asset_version_id,request_hash) VALUES('00000000-0000-4000-8000-000000000099',$1,'foreign-visual') RETURNING id`, foreignVersion).Scan(&foreignRun); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		"/api/v1/skill-assessments/" + foreignRun + "/structure",
		"/api/v1/skill-assessments/" + foreignRun + "/ast?file=run.py",
	} {
		if rec := get(path, cookie); rec.Code != http.StatusNotFound {
			t.Fatalf("跨组织 %s 应 404，实际 %d：%s", path, rec.Code, rec.Body.String())
		}
	}
}
