package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/policy"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
)

func testRoutes(host string) []routing.Route {
	return []routing.Route{{Hosts: []string{host}, Paths: []string{"/v1"}, Protocol: "openai", Provider: "openai"}}
}

// validBundle returns a minimal bundle document that policy.Parse accepts, for
// seeding historical revisions.
func validBundle(t *testing.T, version string) []byte {
	t.Helper()
	raw := []byte("version: \"" + version + "\"\nexpiresAt: " +
		time.Now().Add(time.Hour).UTC().Format(time.RFC3339) +
		"\nroutes: []\nproviders: []\ndetectors: []\nrules: []\nkeys: []\n")
	if _, err := policy.Parse(raw); err != nil {
		t.Fatalf("构造合法 bundle %s: %v", version, err)
	}
	return raw
}

func revisionList(rec *httptest.ResponseRecorder, t *testing.T) []RevisionSummary {
	t.Helper()
	var listed struct {
		Items []RevisionSummary `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("解析 revisions: %v", err)
	}
	return listed.Items
}

// TestRestoreVersionAfterRestartPG verifies that a fresh Store resumes the
// version counter from PostgreSQL instead of republishing version 1.
func TestRestoreVersionAfterRestartPG(t *testing.T) {
	ctx := context.Background()
	s1, _, pool := newGatewayTestStore(t)
	s1.SetControlToken([]byte("ctl-token"))
	if err := s1.UpdateRoutes(ctx, testRoutes("api.openai.com")); err != nil {
		t.Fatalf("UpdateRoutes: %v", err)
	}
	h1 := s1.Handler(newCountingSigner(t))
	rec := gatewayRequest(t, h1, http.MethodPost, "/api/v1/gateway/policy/publish", "", "")
	if rec.Code != http.StatusCreated || !jsonContains(rec, `"version":"1"`) {
		t.Fatalf("首次 publish = %d %s", rec.Code, rec.Body.String())
	}

	// Simulate a Backend restart: a new Store bound to the same database and
	// organization must continue at version 2.
	pg2 := NewPG(pool)
	s2 := New([]byte("server-secret"))
	s2.SetPG(pg2)
	s2.SetOrganizationID(testOrgA)
	if err := s2.SetRoutes(testRoutes("api.openai.com")); err != nil {
		t.Fatalf("SetRoutes: %v", err)
	}
	h2 := s2.Handler(newCountingSigner(t))
	rec = gatewayRequest(t, h2, http.MethodPost, "/api/v1/gateway/policy/publish", "", "")
	if rec.Code != http.StatusCreated || !jsonContains(rec, `"version":"2"`) {
		t.Fatalf("重启后 publish = %d %s，版本必须从持久化值继续", rec.Code, rec.Body.String())
	}
	latest, err := pg2.LatestRevision(ctx)
	if err != nil || latest.Version != "2" {
		t.Fatalf("重启后 LatestRevision = %+v, %v", latest, err)
	}
	items, err := pg2.ListRevisions(ctx, 10)
	if err != nil || len(items) != 2 || items[0].Version != "2" || items[1].Version != "1" {
		t.Fatalf("重启后 revisions = %+v, %v", items, err)
	}
}

// TestUpdateRoutesAndProvidersPersistWholeDocumentPG verifies each PUT saves
// routes and providers together, not just the field that changed.
func TestUpdateRoutesAndProvidersPersistWholeDocumentPG(t *testing.T) {
	ctx := context.Background()
	s, pg, _ := newGatewayTestStore(t)
	h := s.Handler(newCountingSigner(t))

	rec := gatewayRequest(t, h, http.MethodPut, "/api/v1/gateway/routes",
		`{"items":[{"hosts":["api.openai.com"],"paths":["/v1"],"protocol":"openai","provider":"openai"}]}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT routes = %d %s", rec.Code, rec.Body.String())
	}
	rec = gatewayRequest(t, h, http.MethodPut, "/api/v1/gateway/providers",
		`{"items":[{"id":"openai","base_url":"https://api.openai.com"}]}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT providers = %d %s", rec.Code, rec.Body.String())
	}
	routes, providers, err := pg.LoadConfig(ctx)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if len(routes) != 1 || routes[0].Provider != "openai" {
		t.Fatalf("routes 未持久化: %+v", routes)
	}
	if len(providers) != 1 || providers[0].ID != "openai" {
		t.Fatalf("providers 未持久化: %+v", providers)
	}
}

// TestUpdateConfigSaveFailureKeepsMemoryPG verifies a failed persistence write
// returns 500 and leaves both memory and the stored document unchanged.
func TestUpdateConfigSaveFailureKeepsMemoryPG(t *testing.T) {
	ctx := context.Background()
	s, pg, _ := newGatewayTestStore(t)
	h := s.Handler(newCountingSigner(t))
	if err := s.UpdateProviders(ctx, []policy.Provider{{ID: "openai", BaseURL: "https://api.openai.com"}}); err != nil {
		t.Fatalf("初始 UpdateProviders: %v", err)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	req, err := http.NewRequestWithContext(canceled, http.MethodPut, "/api/v1/gateway/providers",
		strings.NewReader(`{"items":[{"id":"anthropic","base_url":"https://api.anthropic.com"}]}`))
	if err != nil {
		t.Fatalf("构造请求: %v", err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("保存失败 PUT providers = %d %s", rec.Code, rec.Body.String())
	}

	_, providers := s.Config()
	if len(providers) != 1 || providers[0].ID != "openai" {
		t.Fatalf("保存失败后内存被修改: %+v", providers)
	}
	storedRoutes, storedProviders, err := pg.LoadConfig(ctx)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if len(storedRoutes) != 0 || len(storedProviders) != 1 || storedProviders[0].ID != "openai" {
		t.Fatalf("保存失败后数据库被修改: %+v / %+v", storedRoutes, storedProviders)
	}
}

// TestUpdateProvidersValidationMemory covers the structural provider checks
// that do not need PostgreSQL.
func TestUpdateProvidersValidationMemory(t *testing.T) {
	s := New([]byte("secret"))
	h := s.Handler(newCountingSigner(t))
	cases := []struct {
		name string
		body string
	}{
		{"空 id", `{"items":[{"id":"","base_url":"https://api.openai.com"}]}`},
		{"重复 id", `{"items":[{"id":"openai","base_url":"https://api.openai.com"},{"id":"openai","base_url":"https://api.anthropic.com"}]}`},
		{"非法 URL", `{"items":[{"id":"openai","base_url":"not a url"}]}`},
		{"非 http/https", `{"items":[{"id":"openai","base_url":"ftp://api.openai.com"}]}`},
		{"缺少 host", `{"items":[{"id":"openai","base_url":"https://"}]}`},
	}
	for _, tc := range cases {
		rec := gatewayRequest(t, h, http.MethodPut, "/api/v1/gateway/providers", tc.body, "")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: code = %d %s", tc.name, rec.Code, rec.Body.String())
		}
	}
	rec := gatewayRequest(t, h, http.MethodPut, "/api/v1/gateway/providers",
		`{"items":[{"id":"openai","base_url":"https://api.openai.com"}]}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("合法 provider = %d %s", rec.Code, rec.Body.String())
	}
}

// TestUpdateProvidersCredentialRefPG verifies credential references must
// resolve inside the bound organization.
func TestUpdateProvidersCredentialRefPG(t *testing.T) {
	ctx := context.Background()
	s, pg, _ := newGatewayTestStore(t)
	h := s.Handler(newCountingSigner(t))

	body := `{"items":[{"id":"openai","base_url":"https://api.openai.com","credential_ref":"openai"}]}`
	rec := gatewayRequest(t, h, http.MethodPut, "/api/v1/gateway/providers", body, "")
	if rec.Code != http.StatusBadRequest || !jsonContains(rec, "credential_ref") {
		t.Fatalf("缺少凭证时 = %d %s", rec.Code, rec.Body.String())
	}
	if err := pg.SaveCredential(ctx, "openai", []byte("sealed")); err != nil {
		t.Fatalf("SaveCredential: %v", err)
	}
	rec = gatewayRequest(t, h, http.MethodPut, "/api/v1/gateway/providers", body, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("凭证存在时 = %d %s", rec.Code, rec.Body.String())
	}
	_, providers, err := pg.LoadConfig(ctx)
	if err != nil || len(providers) != 1 || providers[0].CredentialRef != "openai" {
		t.Fatalf("LoadConfig = %+v, %v", providers, err)
	}
}

// TestRevisionListAndRollbackPG covers listing revisions and re-serving a
// historical signed bundle under a fresh revision label.
func TestRevisionListAndRollbackPG(t *testing.T) {
	ctx := context.Background()
	s, pg, _ := newGatewayTestStore(t)
	s.SetControlToken([]byte("ctl-token"))
	if err := s.UpdateRoutes(ctx, testRoutes("api.openai.com")); err != nil {
		t.Fatalf("UpdateRoutes: %v", err)
	}
	h := s.Handler(newCountingSigner(t))

	if rec := gatewayRequest(t, h, http.MethodPost, "/api/v1/gateway/policy/publish", "", ""); rec.Code != http.StatusCreated {
		t.Fatalf("首次 publish = %d %s", rec.Code, rec.Body.String())
	}
	first := gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/bundles", "", "ctl-token")
	if first.Code != http.StatusOK {
		t.Fatalf("首次 GET bundles = %d", first.Code)
	}
	firstETag := first.Header().Get("ETag")
	firstSig := first.Header().Get("X-Axivow-Signature")
	firstBody := append([]byte(nil), first.Body.Bytes()...)

	if err := s.SetRoutes(testRoutes("api.anthropic.com")); err != nil {
		t.Fatalf("SetRoutes: %v", err)
	}
	if rec := gatewayRequest(t, h, http.MethodPost, "/api/v1/gateway/policy/publish", "", ""); rec.Code != http.StatusCreated {
		t.Fatalf("第二次 publish = %d %s", rec.Code, rec.Body.String())
	}
	second := gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/bundles", "", "ctl-token")
	if second.Header().Get("ETag") == firstETag {
		t.Fatal("内容变化后 ETag 不应相同")
	}

	rec := gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/policy/revisions?limit=10", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET revisions = %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "raw") || strings.Contains(rec.Body.String(), "signature") {
		t.Fatalf("revision 列表不应返回 raw/signature: %s", rec.Body.String())
	}
	items := revisionList(rec, t)
	if len(items) != 2 || items[0].Version != "2" || items[1].Version != "1" {
		t.Fatalf("revisions = %+v", items)
	}

	sourceID := items[1].ID
	rec = gatewayRequest(t, h, http.MethodPost, "/api/v1/gateway/policy/rollback",
		`{"revision_id":`+strconv.Itoa(sourceID)+`}`, "")
	if rec.Code != http.StatusCreated || !jsonContains(rec, `"version":"3"`) {
		t.Fatalf("rollback = %d %s", rec.Code, rec.Body.String())
	}

	latest, err := pg.LatestRevision(ctx)
	if err != nil {
		t.Fatalf("LatestRevision: %v", err)
	}
	if latest.Version != "3" || !bytes.Equal(latest.Raw, firstBody) {
		t.Fatalf("回滚后 latest = version %q，raw 是否相同 %v", latest.Version, bytes.Equal(latest.Raw, firstBody))
	}

	// The data plane receives the exact historical bytes and signature; the
	// content-hash ETag therefore returns to the first publish's value and a
	// request carrying the newer ETag gets a fresh 200.
	rolled := gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/bundles", "", "ctl-token")
	if rolled.Code != http.StatusOK {
		t.Fatalf("回滚后 GET bundles = %d", rolled.Code)
	}
	if !bytes.Equal(rolled.Body.Bytes(), firstBody) {
		t.Fatal("回滚后 bundle 内容与历史 revision 不一致")
	}
	if rolled.Header().Get("ETag") != firstETag || rolled.Header().Get("X-Axivow-Signature") != firstSig {
		t.Fatalf("回滚后 ETag/签名 = %q/%q", rolled.Header().Get("ETag"), rolled.Header().Get("X-Axivow-Signature"))
	}

	rec = gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/policy/revisions?limit=10", "", "")
	if items := revisionList(rec, t); len(items) != 3 || items[0].Version != "3" {
		t.Fatalf("回滚后 revisions = %+v", items)
	}
}

// TestRollbackCrossOrganizationPG verifies another organization cannot roll
// back a revision it does not own.
func TestRollbackCrossOrganizationPG(t *testing.T) {
	ctx := context.Background()
	pool := newGatewayTestPool(t)
	pgA := NewPG(pool)
	pgA.SetOrganizationID(testOrgA)
	sA := New([]byte("secret"))
	sA.SetPG(pgA)
	sA.SetOrganizationID(testOrgA)
	if err := sA.UpdateRoutes(ctx, testRoutes("api.openai.com")); err != nil {
		t.Fatalf("UpdateRoutes: %v", err)
	}
	hA := sA.Handler(newCountingSigner(t))
	if rec := gatewayRequest(t, hA, http.MethodPost, "/api/v1/gateway/policy/publish", "", ""); rec.Code != http.StatusCreated {
		t.Fatalf("组织 A publish = %d %s", rec.Code, rec.Body.String())
	}
	rev, err := pgA.LatestRevision(ctx)
	if err != nil {
		t.Fatalf("LatestRevision: %v", err)
	}

	pgB := NewPG(pool)
	pgB.SetOrganizationID(testOrgB)
	sB := New([]byte("secret"))
	sB.SetPG(pgB)
	sB.SetOrganizationID(testOrgB)
	if _, err := sB.RollbackRevision(ctx, rev.ID); err == nil || !errors.Is(err, ErrRevisionNotFound) {
		t.Fatalf("跨组织 rollback 错误 = %v，期望 ErrRevisionNotFound", err)
	}
	hB := sB.Handler(newCountingSigner(t))
	rec := gatewayRequest(t, hB, http.MethodPost, "/api/v1/gateway/policy/rollback",
		`{"revision_id":`+strconv.Itoa(rev.ID)+`}`, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("跨组织 rollback HTTP = %d %s", rec.Code, rec.Body.String())
	}
}

// TestRestoreVersionNonMonotonicPG covers histories reshaped by the 00083
// dedupe migration: labels have holes and are not monotonic in id. The publish
// baseline must be MAX(version)+1, not the newest row's label, or the publish
// collides with an existing version on the unique index.
func TestRestoreVersionNonMonotonicPG(t *testing.T) {
	ctx := context.Background()
	s, pg, _ := newGatewayTestStore(t)
	s.SetControlToken([]byte("ctl-token"))
	// id order 1,2,3,4,5 -> versions 1,2,8,9,4: holes at 3-7 and a newest row
	// whose label (4) is far below the organization maximum (9).
	for _, v := range []string{"1", "2", "8", "9", "4"} {
		if err := pg.SaveRevision(ctx, Revision{
			Version:   v,
			Raw:       validBundle(t, v),
			Signature: bytes.Repeat([]byte{1}, 64),
		}); err != nil {
			t.Fatalf("SaveRevision(%s): %v", v, err)
		}
	}
	if max, err := pg.MaxVersion(ctx); err != nil || max != 9 {
		t.Fatalf("MaxVersion = %d, %v，期望 9", max, err)
	}

	// Before this process publishes, /policy/status shows the newest row's
	// label; that is display-only and must not drive the baseline.
	if st := s.PublishStatus(ctx); st.Version != "4" {
		t.Fatalf("发布前 status version = %q，期望最新行标签 4", st.Version)
	}

	if err := s.UpdateRoutes(ctx, testRoutes("api.openai.com")); err != nil {
		t.Fatalf("UpdateRoutes: %v", err)
	}
	h := s.Handler(newCountingSigner(t))
	rec := gatewayRequest(t, h, http.MethodPost, "/api/v1/gateway/policy/publish", "", "")
	if rec.Code != http.StatusCreated || !jsonContains(rec, `"version":"10"`) {
		t.Fatalf("非单调历史下 publish = %d %s，期望 version 10", rec.Code, rec.Body.String())
	}
	rec = gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/policy/status", "", "")
	if rec.Code != http.StatusOK || !jsonContains(rec, `"version":"10"`) {
		t.Fatalf("发布后 status = %d %s", rec.Code, rec.Body.String())
	}
	// A second publish keeps increasing monotonically and never reuses 5-9.
	rec = gatewayRequest(t, h, http.MethodPost, "/api/v1/gateway/policy/publish", "", "")
	if rec.Code != http.StatusCreated || !jsonContains(rec, `"version":"11"`) {
		t.Fatalf("第二次 publish = %d %s，期望 version 11", rec.Code, rec.Body.String())
	}
	if max, err := pg.MaxVersion(ctx); err != nil || max != 11 {
		t.Fatalf("发布后 MaxVersion = %d, %v", max, err)
	}
	// Rollback also advances from the numeric maximum, so it cannot collide
	// with a renumbered historical label either.
	rolled, err := s.RollbackRevision(ctx, 3)
	if err != nil {
		t.Fatalf("RollbackRevision: %v", err)
	}
	if rolled.Version != "12" {
		t.Fatalf("非单调历史下 rollback version = %q，期望 12", rolled.Version)
	}
}

// TestRestoreVersionNonNumericPG verifies a non-numeric label is reported
// explicitly instead of being silently treated as zero.
func TestRestoreVersionNonNumericPG(t *testing.T) {
	ctx := context.Background()
	s, pg, _ := newGatewayTestStore(t)
	if err := pg.SaveRevision(ctx, Revision{Version: "legacy-1", Raw: []byte("raw"), Signature: []byte("sig")}); err != nil {
		t.Fatalf("SaveRevision: %v", err)
	}
	if err := s.RestoreVersion(ctx); !errors.Is(err, ErrNonNumericRevisionVersion) {
		t.Fatalf("RestoreVersion 错误 = %v，期望 ErrNonNumericRevisionVersion", err)
	}
	if err := s.UpdateRoutes(ctx, testRoutes("api.openai.com")); err != nil {
		t.Fatalf("UpdateRoutes: %v", err)
	}
	h := s.Handler(newCountingSigner(t))
	rec := gatewayRequest(t, h, http.MethodPost, "/api/v1/gateway/policy/publish", "", "")
	if rec.Code != http.StatusInternalServerError || !jsonContains(rec, "publish_failed") {
		t.Fatalf("非数字 version 下 publish = %d %s，期望 500 publish_failed", rec.Code, rec.Body.String())
	}
	if !jsonContains(rec, "非数字") {
		t.Fatalf("非数字 version 的发布失败应给出明确原因: %s", rec.Body.String())
	}
}

// TestRollbackMemoryMode verifies rollback and revision listing without
// PostgreSQL, where in-memory revision ids double as version labels.
func TestRollbackMemoryMode(t *testing.T) {
	s := New([]byte("secret"))
	s.SetControlToken([]byte("ctl-token"))
	sig := newCountingSigner(t)
	if err := s.SetConfig(testRoutes("api.openai.com"), nil, nil, nil); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	rev1, err := s.Publish(sig, time.Hour)
	if err != nil {
		t.Fatalf("Publish 1: %v", err)
	}
	if _, err := s.Publish(sig, time.Hour); err != nil {
		t.Fatalf("Publish 2: %v", err)
	}
	summaries := s.RevisionSummaries(10)
	if len(summaries) != 2 || summaries[0].Version != "2" || summaries[1].ID != rev1.ID {
		t.Fatalf("RevisionSummaries = %+v", summaries)
	}

	rolled, err := s.RollbackRevision(context.Background(), rev1.ID)
	if err != nil {
		t.Fatalf("RollbackRevision: %v", err)
	}
	if rolled.Version != "3" || !bytes.Equal(rolled.Raw, rev1.Raw) || !bytes.Equal(rolled.Signature, rev1.Signature) {
		t.Fatalf("回滚 revision = %+v", rolled)
	}
	cur, ok := s.CurrentRevision()
	if !ok || cur.ID != rolled.ID || !bytes.Equal(cur.Raw, rev1.Raw) {
		t.Fatalf("CurrentRevision = %+v, %v", cur, ok)
	}
	if st := s.PublishStatus(context.Background()); st.Version != "3" || !st.Dirty {
		t.Fatalf("回滚后 status = %+v", st)
	}
	if _, err := s.RollbackRevision(context.Background(), 99); err == nil || !errors.Is(err, ErrRevisionNotFound) {
		t.Fatalf("未知 revision 错误 = %v", err)
	}
}
