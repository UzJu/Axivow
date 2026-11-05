package httptransport

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/audit"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/sandbox"
)

// noSandboxEvidenceStore implements assessment.Store but not the optional
// evidence reader, so the endpoint must report unavailable instead of 404.
type noSandboxEvidenceStore struct{ assessment.Store }

func TestSkillSandboxEvidenceUnavailableWithoutStore(t *testing.T) {
	s := &server{assessments: noSandboxEvidenceStore{}}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/skill-assessments/run-1/sandbox", nil)
	req.SetPathValue("id", "run-1")
	req = req.WithContext(withPrincipal(req.Context(), principal{
		User: identity.User{ID: "u1", OrganizationID: "org-1"},
	}))
	rec := httptest.NewRecorder()
	s.handleSkillSandboxEvidence(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("缺少证据存储应 503，实际 %d：%s", rec.Code, rec.Body.String())
	}
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Code != "unavailable" {
		t.Fatalf("503 错误码错误：%s", rec.Body.String())
	}
}

func TestSkillSandboxEvidenceHTTP(t *testing.T) {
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
	newAssessmentSettingsUser(t, store, "sandbox-reader", identity.RolePlatformAdmin)

	contentHash := "hash-sandbox-evidence"
	archive := skillVisualizationArchive(t, map[string]string{"SKILL.md": "# Demo\n"})
	var asset, version string
	if err := db.QueryRowContext(ctx, `INSERT INTO assets(organization_id,asset_type,name) VALUES($1,'skill','sandbox-evidence') RETURNING id`, org.ID).Scan(&asset); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `INSERT INTO asset_versions(organization_id,asset_id,version,content_hash) VALUES($1,$2,'v1',$3) RETURNING id`, org.ID, asset, contentHash).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO skill_contents(organization_id,sha256,asset_version_id,archive,byte_size) VALUES($1,$2,$3,$4,$5)`, org.ID, contentHash, version, archive, len(archive)); err != nil {
		t.Fatal(err)
	}
	run, err := store.CreateRun(ctx, org.ID, version, "sandbox-evidence-request", []string{"static", "sandbox"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `UPDATE assessment_runs SET state='sandbox_pending' WHERE id=$1`, run.ID); err != nil {
		t.Fatal(err)
	}
	task, err := store.CreateSandboxTask(ctx, assessment.SandboxTaskSpec{
		OrganizationID: org.ID, AssessmentRunID: run.ID, ContentHash: contentHash,
		PolicyRevision: "1", TriggerMode: "all", Origin: "manual", Priority: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := store.ClaimSandboxTask(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if claimed.ID != task.ID {
		t.Fatalf("领取到其他任务：%s != %s", claimed.ID, task.ID)
	}
	if err := store.FinishSandboxTask(ctx, claimed, sandbox.Observation{
		State: "completed", Activation: "performed", ContentHash: contentHash,
		ScenarioID: "scenario-1", ScenarioRevision: "1", HarnessProduct: "claude-code",
		HarnessVersion: "0.1.0", DurationMS: 42, EvidenceHash: "hash-1",
	}, nil, "completed", map[string]any{}); err != nil {
		t.Fatal(err)
	}

	// 同组织的另一个 run 没有沙箱证据，用于 404 与跨租户隔离。
	emptyRun, err := store.CreateRun(ctx, org.ID, version, "sandbox-evidence-empty", []string{"static"})
	if err != nil {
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
	base := "/api/v1/skill-assessments/"
	if rec := get(base+run.ID+"/sandbox", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("未登录应 401，实际 %d", rec.Code)
	}

	cookie, _ := loginForTest(t, handler, "sandbox-reader", "123456")

	rec := get(base+run.ID+"/sandbox", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("sandbox status=%d body=%s", rec.Code, rec.Body.String())
	}
	var evidence assessment.SandboxEvidence
	if err := json.Unmarshal(rec.Body.Bytes(), &evidence); err != nil {
		t.Fatal(err)
	}
	if evidence.RunID != run.ID || evidence.Attempt != 1 || evidence.State != "completed" ||
		evidence.ContentHash != contentHash || evidence.DurationMS != 42 {
		t.Fatalf("沙箱证据响应错误：%s", rec.Body.String())
	}

	rec = get(base+run.ID+"/sandbox?attempt=1", cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("attempt=1 status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = get(base+run.ID+"/sandbox?attempt=2", cookie)
	assertErrorCode(t, rec, http.StatusNotFound, "sandbox_not_run")
	rec = get(base+emptyRun.ID+"/sandbox", cookie)
	assertErrorCode(t, rec, http.StatusNotFound, "sandbox_not_run")

	// 伪造外组织证据行：按 principal 组织查询必须仍然 404。
	if _, err := db.ExecContext(ctx, `INSERT INTO organizations(id,name) VALUES('00000000-0000-4000-8000-000000000099','foreign')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO sandbox_runs(organization_id,assessment_run_id,content_hash,policy_revision,attempt,state,activation) VALUES('00000000-0000-4000-8000-000000000099',$1,$2,'foreign',9,'completed','performed')`, emptyRun.ID, contentHash); err != nil {
		t.Fatal(err)
	}
	rec = get(base+emptyRun.ID+"/sandbox", cookie)
	assertErrorCode(t, rec, http.StatusNotFound, "sandbox_not_run")

	// @sandbox/ 伪路径不是归档文件，AST 端点仍按文件不存在返回 404。
	rec = get(base+run.ID+"/ast?file=@sandbox/transcript", cookie)
	assertErrorCode(t, rec, http.StatusNotFound, "file_not_found")

	records, _, err := store.ListAuditRecords(ctx, org.ID, audit.Filter{Action: "assessment.sandbox_evidence.read", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 {
		t.Fatalf("证据读取审计数 = %d，期望 2", len(records))
	}
	for _, record := range records {
		if record.TargetID != run.ID || record.TargetType != "assessment" || record.Result != "success" {
			t.Fatalf("审计记录错误：%+v", record)
		}
		if record.Diff["attempt"] != float64(1) {
			t.Fatalf("审计未记录 attempt：%+v", record.Diff)
		}
	}
}

func assertErrorCode(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status=%d，期望 %d：%s", rec.Code, status, rec.Body.String())
	}
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Code != code {
		t.Fatalf("错误码 = %q，期望 %q：%s", body.Code, code, rec.Body.String())
	}
}
