package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
	"github.com/UzJu/Axivow/backend/internal/gateway/persist"
	"github.com/UzJu/Axivow/backend/internal/gateway/policy"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

func TestHTTPKeysEndpointPG(t *testing.T) {
	ctx := context.Background()
	s, pg, _ := newGatewayTestStore(t)
	h := s.Handler(testEdSigner(t))

	for _, body := range []string{
		`{"tenant_id":"org","app_id":"app-1","models":["gpt-5"],"ttl_seconds":60}`,
		`{"tenant_id":"org","app_id":"app-2","models":[],"ttl_seconds":0}`,
	} {
		rec := gatewayRequest(t, h, http.MethodPost, "/api/v1/gateway/keys", body, "")
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST keys = %d %s", rec.Code, rec.Body.String())
		}
	}

	rec := gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/keys", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET keys = %d %s", rec.Code, rec.Body.String())
	}
	var listed struct {
		Items []policy.Key `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("解析 keys: %v", err)
	}
	if len(listed.Items) != 2 {
		t.Fatalf("GET keys 返回 %d 条", len(listed.Items))
	}
	if !sort.SliceIsSorted(listed.Items, func(i, j int) bool { return listed.Items[i].KeyID < listed.Items[j].KeyID }) {
		t.Fatalf("GET keys 未按 key_id 排序: %+v", listed.Items)
	}
	if listed.Items[0].AppID != "app-1" || listed.Items[0].Disabled {
		t.Fatalf("第一把 key = %+v", listed.Items[0])
	}

	// The PG adapter carries secret_hash in memory, but the HTTP response must
	// never expose it.
	dbKeys, err := pg.ListKeys(ctx)
	if err != nil {
		t.Fatalf("ListKeys: %v", err)
	}
	for _, k := range dbKeys {
		if strings.Contains(rec.Body.String(), k.SecretHash) {
			t.Fatal("GET keys 泄露 secret_hash")
		}
	}
	if strings.Contains(rec.Body.String(), "secret_hash") || strings.Contains(rec.Body.String(), "axg_") {
		t.Fatal("GET keys 泄露敏感字段")
	}
}

func TestHTTPKeysPageFilters(t *testing.T) {
	s, _, _ := newGatewayTestStore(t)
	h := s.Handler(testEdSigner(t))

	for _, body := range []string{
		`{"tenant_id":"org","app_id":"app-a","name":"Alpha","group":"g1","models":[]}`,
		`{"tenant_id":"org","app_id":"app-b","name":"Beta","group":"g1","models":[]}`,
		`{"tenant_id":"org","app_id":"app-c","name":"Gamma","group":"g2","models":[],"ttl_seconds":60}`,
	} {
		rec := gatewayRequest(t, h, http.MethodPost, "/api/v1/gateway/keys", body, "")
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST keys = %d %s", rec.Code, rec.Body.String())
		}
	}

	list := func(t *testing.T, path string) keyPageJSON {
		t.Helper()
		rec := gatewayRequest(t, h, http.MethodGet, path, "", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body.String())
		}
		var page keyPageJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatalf("解析 %s: %v", path, err)
		}
		return page
	}

	defaultPage := list(t, "/api/v1/gateway/keys")
	if defaultPage.Total != 3 || defaultPage.Page != 1 || defaultPage.PageSize != defaultKeyPageSize || len(defaultPage.Items) != 3 {
		t.Fatalf("默认分页 = %+v", defaultPage)
	}

	secondPage := list(t, "/api/v1/gateway/keys?page=2&page_size=2")
	if secondPage.Total != 3 || secondPage.Page != 2 || secondPage.PageSize != 2 || len(secondPage.Items) != 1 {
		t.Fatalf("第 2 页 = %+v", secondPage)
	}
	if !sort.SliceIsSorted(secondPage.Items, func(i, j int) bool { return secondPage.Items[i].KeyID < secondPage.Items[j].KeyID }) {
		t.Fatalf("第 2 页未按 key_id 排序: %+v", secondPage.Items)
	}

	search := list(t, "/api/v1/gateway/keys?q=BETA")
	if search.Total != 1 || len(search.Items) != 1 || search.Items[0].AppID != "app-b" {
		t.Fatalf("q=BETA = %+v", search)
	}

	grouped := list(t, "/api/v1/gateway/keys?group=g1")
	if grouped.Total != 2 || len(grouped.Items) != 2 {
		t.Fatalf("group=g1 = %+v", grouped)
	}

	enabled := list(t, "/api/v1/gateway/keys?status=enabled")
	if enabled.Total != 3 || len(enabled.Items) != 3 {
		t.Fatalf("status=enabled = %+v", enabled)
	}

	capped := list(t, "/api/v1/gateway/keys?page_size=500")
	if capped.PageSize != maxKeyPageSize {
		t.Fatalf("page_size 上限 = %d，期望 %d", capped.PageSize, maxKeyPageSize)
	}

	for _, path := range []string{
		"/api/v1/gateway/keys?status=gone",
		"/api/v1/gateway/keys?page=0",
		"/api/v1/gateway/keys?page_size=abc",
	} {
		rec := gatewayRequest(t, h, http.MethodGet, path, "", "")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("GET %s = %d，期望 400", path, rec.Code)
		}
	}

	// The paginated response must keep the redacted shape.
	raw := gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/keys", "", "")
	if strings.Contains(raw.Body.String(), "secret_hash") || strings.Contains(raw.Body.String(), "axg_") {
		t.Fatal("分页响应泄露敏感字段")
	}
}

func TestFilterKeyPage(t *testing.T) {
	now := time.Now()
	keys := []policy.Key{
		{KeyID: "k1", AppID: "app-a", Name: "Alpha", Group: "g1"},
		{KeyID: "k2", AppID: "app-b", Name: "Beta", Group: "g2", ExpiresAt: now.Add(-time.Minute)},
		{KeyID: "k3", AppID: "app-c", Name: "Gamma", Group: "g2", Disabled: true},
	}
	got, total := filterKeyPage(keys, KeyListFilter{Status: "expired"}, 1, defaultKeyPageSize)
	if total != 1 || len(got) != 1 || got[0].KeyID != "k2" {
		t.Fatalf("过期筛选 = %+v（total %d）", got, total)
	}
	got, total = filterKeyPage(keys, KeyListFilter{Group: "g2", Query: "beta"}, 1, 20)
	if total != 1 || len(got) != 1 || got[0].KeyID != "k2" {
		t.Fatalf("分组+搜索 = %+v（total %d）", got, total)
	}
	got, total = filterKeyPage(keys, KeyListFilter{}, 2, 2)
	if total != 3 || len(got) != 1 || got[0].KeyID != "k3" {
		t.Fatalf("内存分页 = %+v（total %d）", got, total)
	}
}

func TestHTTPAuditEndpointPG(t *testing.T) {
	ctx := context.Background()
	s, pg, _ := newGatewayTestStore(t)
	h := s.Handler(edSigner{})

	base := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Hour)
	// 60 events so the limit=200 path is exercised past the default cap.
	for i := 0; i < 60; i++ {
		decision := "allow"
		if i%2 == 0 {
			decision = "block"
		}
		ev := audit.Event{
			EventID:    fmt.Sprintf("ev-%02d", i),
			OccurredAt: base.Add(time.Duration(i) * time.Second),
			Decision:   decision,
			AppID:      "app",
		}
		if err := pg.RecordAudit(ctx, ev); err != nil {
			t.Fatalf("RecordAudit(%d): %v", i, err)
		}
	}

	decode := func(rec *httptest.ResponseRecorder) ([]audit.Event, bool) {
		t.Helper()
		var resp struct {
			Items   []audit.Event `json:"items"`
			HasMore bool          `json:"has_more"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("解析 audit: %v", err)
		}
		return resp.Items, resp.HasMore
	}

	rec := gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/audit?decision=block&limit=10", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET audit = %d %s", rec.Code, rec.Body.String())
	}
	items, hasMore := decode(rec)
	if len(items) != 10 || !hasMore {
		t.Fatalf("decision 过滤 = %d 条 has_more=%v", len(items), hasMore)
	}
	for _, ev := range items {
		if ev.Decision != "block" {
			t.Fatalf("decision 过滤混入 %+v", ev)
		}
	}

	// limit=200 must be honoured: the handler asks PostgreSQL for limit+1 rows
	// to detect has_more, and that probe must not collapse to the default cap.
	rec = gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/audit?limit=200", "", "")
	items, hasMore = decode(rec)
	if len(items) != 60 || hasMore {
		t.Fatalf("limit=200 返回 %d 条 has_more=%v，期望 60/false", len(items), hasMore)
	}

	rec = gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/audit?limit=500", "", "")
	items, hasMore = decode(rec)
	if len(items) != 50 || !hasMore {
		t.Fatalf("limit=500 应回退到 50 条并标记 has_more，得到 %d/%v", len(items), hasMore)
	}

	from := base.Add(10 * time.Second).Format(time.RFC3339)
	to := base.Add(19 * time.Second).Format(time.RFC3339)
	rec = gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/audit?from="+from+"&to="+to, "", "")
	items, hasMore = decode(rec)
	if len(items) != 10 || hasMore {
		t.Fatalf("from/to 过滤 = %d 条 has_more=%v", len(items), hasMore)
	}
	if items[0].EventID != "ev-19" || items[len(items)-1].EventID != "ev-10" {
		t.Fatalf("from/to 顺序 = %s ... %s", items[0].EventID, items[len(items)-1].EventID)
	}

	rec = gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/audit?limit=5&offset=55", "", "")
	items, _ = decode(rec)
	if len(items) != 5 || items[0].EventID != "ev-04" || items[4].EventID != "ev-00" {
		t.Fatalf("offset 分页 = %+v", eventIDs(items))
	}
}

func TestHTTPTracesAndUsagePG(t *testing.T) {
	s, pg, pool := newGatewayTestStore(t)
	tr := persist.NewTraces(pool)
	s.SetTraces(tr)
	h := s.Handler(edSigner{})

	now := time.Now().UTC().Truncate(time.Second)
	for _, w := range []trace.Trace{
		{ID: "t1", AppID: "app-a", Model: "gpt-5", Status: "allow", StartedAt: now.Add(-10 * time.Minute), TTFTMS: 100, InputTokens: 10, OutputTokens: 5},
		{ID: "t2", AppID: "app-b", Model: "gpt-5", Status: "blocked", StartedAt: now.Add(-5 * time.Minute), TTFTMS: 300, InputTokens: 20},
	} {
		if err := tr.Write(context.Background(), w); err != nil {
			t.Fatalf("写入 trace %s: %v", w.ID, err)
		}
	}

	rec := gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/traces", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET traces = %d %s", rec.Code, rec.Body.String())
	}
	var traces struct {
		Items   []trace.Trace `json:"items"`
		HasMore bool          `json:"has_more"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &traces); err != nil {
		t.Fatalf("解析 traces: %v", err)
	}
	if len(traces.Items) != 2 || traces.Items[0].ID != "t2" {
		t.Fatalf("traces = %+v", traces.Items)
	}

	rec = gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/traces?app=app-a&model=gpt-5", "", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &traces); err != nil {
		t.Fatalf("解析 traces: %v", err)
	}
	if len(traces.Items) != 1 || traces.Items[0].ID != "t1" || traces.HasMore {
		t.Fatalf("traces 过滤 = %+v has_more=%v", traces.Items, traces.HasMore)
	}

	rec = gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/traces?limit=1", "", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &traces); err != nil {
		t.Fatalf("解析 traces: %v", err)
	}
	if len(traces.Items) != 1 || !traces.HasMore {
		t.Fatalf("traces limit=1 = %d 条 has_more=%v", len(traces.Items), traces.HasMore)
	}

	since := now.Add(-24 * time.Hour).Format(time.RFC3339)
	rec = gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/usage?from="+since, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET usage = %d %s", rec.Code, rec.Body.String())
	}
	var usage Usage
	if err := json.Unmarshal(rec.Body.Bytes(), &usage); err != nil {
		t.Fatalf("解析 usage: %v", err)
	}
	if usage != (Usage{Requests: 2, Tokens: 35, TTFTMS: 200, Blocked: 1}) {
		t.Fatalf("usage = %+v", usage)
	}

	rec = gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/usage/models?from="+since, "", "")
	var models struct {
		Items []persist.ModelUsage `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &models); err != nil {
		t.Fatalf("解析 usage/models: %v", err)
	}
	if len(models.Items) != 1 || models.Items[0].Model != "gpt-5" || models.Items[0].Requests != 2 || models.Items[0].Tokens != 35 {
		t.Fatalf("usage/models = %+v", models.Items)
	}

	rec = gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/usage/series?from="+since, "", "")
	var series struct {
		Items []persist.SeriesPoint `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &series); err != nil {
		t.Fatalf("解析 usage/series: %v", err)
	}
	var requests, tokens int64
	for _, p := range series.Items {
		requests += p.Requests
		tokens += p.Tokens
	}
	if requests != 2 || tokens != 35 {
		t.Fatalf("usage/series 汇总 = %d 请求 %d tokens", requests, tokens)
	}

	// PM-side adapter still backs the same table.
	u, err := pg.Usage(context.Background(), now.Add(-time.Hour))
	if err != nil || u.Requests != 2 || u.Tokens != 35 {
		t.Fatalf("PG Usage = %+v, %v", u, err)
	}
}

func TestIngestAuditPG(t *testing.T) {
	ctx := context.Background()
	s, pg, _ := newGatewayTestStore(t)
	s.SetControlToken([]byte("svc-token"))
	h := s.Handler(edSigner{})

	body := `{"items":[
		{"event_id":"ing-1","occurred_at":"2026-11-04T00:00:00Z","decision":"block","app_id":"app-1"},
		{"event_id":"ing-2","occurred_at":"2026-11-04T00:01:00Z","decision":"allow"}
	]}`

	rec := gatewayRequest(t, h, http.MethodPost, "/api/v1/gateway/ingest/audit", body, "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("无令牌 ingest/audit = %d", rec.Code)
	}
	rec = gatewayRequest(t, h, http.MethodPost, "/api/v1/gateway/ingest/audit", body, "wrong-token")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("错误令牌 ingest/audit = %d", rec.Code)
	}

	rec = gatewayRequest(t, h, http.MethodPost, "/api/v1/gateway/ingest/audit", body, "svc-token")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("ingest/audit = %d %s", rec.Code, rec.Body.String())
	}
	var accepted struct {
		Accepted int `json:"accepted"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &accepted); err != nil || accepted.Accepted != 2 {
		t.Fatalf("ingest/audit 响应 = %+v, %v", accepted, err)
	}

	got, err := pg.QueryAudit(ctx, "block", time.Time{}, time.Time{}, 10, 0)
	if err != nil || len(got) != 1 {
		t.Fatalf("ingest 后 QueryAudit = %+v, %v", eventIDs(got), err)
	}
	if got[0].EventID != "ing-1" || got[0].AppID != "app-1" || !got[0].OccurredAt.Equal(time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("ingest 事件 = %+v", got[0])
	}
}

func TestHTTPConfigEndpointsPG(t *testing.T) {
	s, pg, _ := newGatewayTestStore(t)
	h := s.Handler(edSigner{})

	routesBody := `{"items":[{"hosts":["api.openai.com"],"paths":["/v1"],"protocol":"openai","provider":"openai"}]}`
	rec := gatewayRequest(t, h, http.MethodPut, "/api/v1/gateway/routes", routesBody, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT routes = %d %s", rec.Code, rec.Body.String())
	}
	gotRoutes, _, err := pg.LoadConfig(context.Background())
	if err != nil || len(gotRoutes) != 1 || gotRoutes[0].Provider != "openai" || gotRoutes[0].Hosts[0] != "api.openai.com" {
		t.Fatalf("routes 未落库: %+v, %v", gotRoutes, err)
	}
	// Routes saved without an explicit id get a stable derived id, both in
	// storage and in the response the console reads.
	if gotRoutes[0].ID == "" {
		t.Fatalf("route id 未生成: %+v", gotRoutes[0])
	}
	if !jsonContains(rec, `"id":"`+gotRoutes[0].ID+`"`) {
		t.Fatalf("PUT routes 响应缺少 id: %s", rec.Body.String())
	}
	rec = gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/routes", "", "")
	if !jsonContains(rec, "api.openai.com") || !jsonContains(rec, gotRoutes[0].ID) {
		t.Fatalf("GET routes = %d %s", rec.Code, rec.Body.String())
	}

	providersBody := `{"items":[{"id":"openai","base_url":"https://api.openai.com","auth_header":"Authorization"}]}`
	rec = gatewayRequest(t, h, http.MethodPut, "/api/v1/gateway/providers", providersBody, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT providers = %d %s", rec.Code, rec.Body.String())
	}
	gotRoutes, gotProviders, err := pg.LoadConfig(context.Background())
	if err != nil || len(gotProviders) != 1 || gotProviders[0].ID != "openai" || gotProviders[0].BaseURL != "https://api.openai.com" {
		t.Fatalf("providers 未落库: %+v, %v", gotProviders, err)
	}
	if len(gotRoutes) != 1 {
		t.Fatalf("第二次保存覆盖了 routes: %+v", gotRoutes)
	}
	rec = gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/providers", "", "")
	if !jsonContains(rec, "https://api.openai.com") {
		t.Fatalf("GET providers = %d %s", rec.Code, rec.Body.String())
	}

	// Invalid input is rejected before it reaches PostgreSQL.
	rec = gatewayRequest(t, h, http.MethodPut, "/api/v1/gateway/routes", `{"items":[{"hosts":[],"paths":[]}]}`, "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 routes = %d", rec.Code)
	}
	rec = gatewayRequest(t, h, http.MethodPut, "/api/v1/gateway/providers", `{"items":[{"id":"x"}]}`, "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 providers = %d", rec.Code)
	}
}

func TestCredentialsEndpointsPG(t *testing.T) {
	s, pg, _ := newGatewayTestStore(t)
	s.SetControlToken([]byte("ctl"))
	s.SetCredentialStore(pg)
	s.SetKEK(bytes.Repeat([]byte{7}, 32))
	h := s.Handler(edSigner{})

	rec := gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/credentials/openai", "", "")
	var status struct {
		Configured bool `json:"configured"`
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("GET credentials = %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil || status.Configured {
		t.Fatalf("未配置凭证 = %+v, %v", status, err)
	}

	rec = gatewayRequest(t, h, http.MethodPut, "/api/v1/gateway/credentials/openai",
		`{"credential":"sk-upstream-1"}`, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT credentials = %d %s", rec.Code, rec.Body.String())
	}
	rec = gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/credentials/openai", "", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil || !status.Configured {
		t.Fatalf("已配置凭证 = %+v, %v", status, err)
	}

	rec = gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/internal/credentials/openai", "", "ctl")
	if rec.Code != http.StatusOK || !jsonContains(rec, "sk-upstream-1") {
		t.Fatalf("internal credentials = %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "sealed") {
		t.Fatal("internal credentials 泄露 sealed 字节")
	}

	// Overwrite through the API and verify the PG upsert path.
	rec = gatewayRequest(t, h, http.MethodPut, "/api/v1/gateway/credentials/openai",
		`{"credential":"sk-upstream-2"}`, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("PUT credentials 更新 = %d %s", rec.Code, rec.Body.String())
	}
	rec = gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/internal/credentials/openai", "", "ctl")
	if rec.Code != http.StatusOK || !jsonContains(rec, "sk-upstream-2") || jsonContains(rec, "sk-upstream-1") {
		t.Fatalf("internal credentials 更新后 = %d %s", rec.Code, rec.Body.String())
	}

	// Unknown provider is reported as configured=false rather than an error.
	rec = gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/credentials/missing", "", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil || status.Configured {
		t.Fatalf("缺失凭证 = %+v, %v", status, err)
	}
}

func TestHTTPDisableKeyPersistsPG(t *testing.T) {
	ctx := context.Background()
	s, pg, _ := newGatewayTestStore(t)
	h := s.Handler(testEdSigner(t))

	rec := gatewayRequest(t, h, http.MethodPost, "/api/v1/gateway/keys",
		`{"tenant_id":"org","app_id":"app-x","models":[],"ttl_seconds":0}`, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create key = %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Key policy.Key `json:"key"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	keyID := created.Key.KeyID

	rec = gatewayRequest(t, h, http.MethodPost, "/api/v1/gateway/keys/"+keyID+"/disable", "", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("disable = %d %s", rec.Code, rec.Body.String())
	}

	keys, err := pg.ListKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, k := range keys {
		if k.KeyID == keyID {
			found = true
			if !k.Disabled {
				t.Fatal("disabled state not persisted to PostgreSQL")
			}
		}
	}
	if !found {
		t.Fatal("key missing from PostgreSQL")
	}

	// A new Store (restart equivalent) must load the disabled state.
	s2 := New([]byte("server-secret"))
	s2.SetPG(pg)
	s2.SetOrganizationID(testOrgA)
	if err := s2.LoadKeys(ctx); err != nil {
		t.Fatal(err)
	}
	rec = gatewayRequest(t, s2.Handler(edSigner{}), http.MethodGet, "/api/v1/gateway/keys", "", "")
	if !strings.Contains(rec.Body.String(), `"disabled":true`) {
		t.Fatalf("reloaded keys do not show disabled: %s", rec.Body.String())
	}
}
