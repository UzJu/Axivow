package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
	"github.com/UzJu/Axivow/backend/internal/gateway/persist"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

func decodeTracePage(t *testing.T, body []byte) trace.Page {
	t.Helper()
	var page trace.Page
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("解析 traces: %v", err)
	}
	return page
}

// insertOrgBAudit writes an audit row owned by the other test organization so
// cross-organization isolation is exercised through the HTTP listing.
func insertOrgBAudit(t *testing.T, pool *pgxpool.Pool, ev audit.Event) {
	t.Helper()
	payload, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(context.Background(), `INSERT INTO gateway_audit (organization_id, event_id, occurred_at, decision, payload)
VALUES ($1,$2,$3,$4,$5)`, testOrgB, ev.EventID, ev.OccurredAt, ev.Decision, payload); err != nil {
		t.Fatalf("插入组织 B audit: %v", err)
	}
}

func TestGatewayAuditSearchHTTP(t *testing.T) {
	s, pg, pool := newGatewayTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	events := []audit.Event{
		{EventID: "e1", AppID: "app-a", Model: "gpt", KeyID: "k1", RouteID: "route-a", Decision: "allow", OccurredAt: now.Add(-3 * time.Hour)},
		{EventID: "e2", AppID: "app-b", Model: "claude", KeyID: "k2", RouteID: "route-b", Decision: "deny", OccurredAt: now.Add(-2 * time.Hour)},
		{EventID: "e3", AppID: "app-a", Model: "claude", KeyID: "k3", RouteID: "route-a", Decision: "deny", OccurredAt: now.Add(-time.Hour)},
	}
	for _, ev := range events {
		if err := pg.RecordAudit(ctx, ev); err != nil {
			t.Fatalf("写入 audit %s: %v", ev.EventID, err)
		}
	}
	insertOrgBAudit(t, pool, audit.Event{
		EventID: "e4", AppID: "app-a", Model: "claude", KeyID: "k1",
		Decision: "deny", OccurredAt: now.Add(-30 * time.Minute),
	})
	h := s.Handler(edSigner{})

	type auditPage struct {
		Items   []audit.Event `json:"items"`
		HasMore bool          `json:"has_more"`
	}
	get := func(t *testing.T, path string) auditPage {
		t.Helper()
		rec := gatewayRequest(t, h, http.MethodGet, path, "", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body.String())
		}
		var page auditPage
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatalf("解析 audit: %v", err)
		}
		return page
	}
	ids := func(items []audit.Event) []string {
		out := make([]string, len(items))
		for i, ev := range items {
			out[i] = ev.EventID
		}
		return out
	}

	page := get(t, "/api/v1/gateway/audit?q=claude")
	if got := ids(page.Items); len(got) != 2 || got[0] != "e3" || got[1] != "e2" {
		t.Fatalf("q=claude 结果 = %v（组织 B 的 e4 不应出现）", got)
	}

	page = get(t, "/api/v1/gateway/audit?q=claude&decision=deny&limit=1")
	if got := ids(page.Items); len(got) != 1 || got[0] != "e3" || !page.HasMore {
		t.Fatalf("q+decision 第一页 = %v has_more=%v", got, page.HasMore)
	}

	since := now.Add(-90 * time.Minute).Format(time.RFC3339)
	page = get(t, "/api/v1/gateway/audit?q=app-a&from="+since)
	if got := ids(page.Items); len(got) != 1 || got[0] != "e3" {
		t.Fatalf("q+from 结果 = %v", got)
	}

	page = get(t, "/api/v1/gateway/audit?q=no-such-event")
	if len(page.Items) != 0 || page.HasMore {
		t.Fatalf("不命中 q 应返回空列表: %+v", page.Items)
	}

	// event_id 前缀（模糊匹配）仍然命中。
	page = get(t, "/api/v1/gateway/audit?q=e2")
	if got := ids(page.Items); len(got) != 1 || got[0] != "e2" {
		t.Fatalf("q=e2 结果 = %v", got)
	}

	// route_id 是精确匹配：只返回该路由的事件，组织 B 的 e4 不出现。
	page = get(t, "/api/v1/gateway/audit?route_id=route-a")
	if got := ids(page.Items); len(got) != 2 || got[0] != "e3" || got[1] != "e1" {
		t.Fatalf("route_id 结果 = %v", got)
	}
	page = get(t, "/api/v1/gateway/audit?route_id=route-a&decision=allow")
	if got := ids(page.Items); len(got) != 1 || got[0] != "e1" {
		t.Fatalf("route_id+decision 结果 = %v", got)
	}
}

func TestGatewayTracesSearchHTTP(t *testing.T) {
	s, _, pool := newGatewayTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	tr := persist.NewTraces(pool)
	s.SetTraces(tr)
	for _, row := range []trace.Trace{
		{ID: "t1", SessionID: "sess-a", AppID: "app-a", Model: "gpt", Status: "200", StartedAt: now.Add(-3 * time.Hour)},
		{ID: "t2", SessionID: "sess-b", AppID: "app-b", Model: "claude", Status: "blocked", StartedAt: now.Add(-2 * time.Hour)},
		{ID: "t3", SessionID: "sess-c", AppID: "app-a", Model: "gpt", Status: "502", StartedAt: now.Add(-time.Hour)},
	} {
		if err := tr.Write(ctx, row); err != nil {
			t.Fatalf("写入 trace %s: %v", row.ID, err)
		}
	}
	otherOrg := persist.NewTraces(pool)
	otherOrg.SetOrganizationID(testOrgB)
	if err := otherOrg.Write(ctx, trace.Trace{
		ID: "t4", SessionID: "sess-d", AppID: "app-a", Model: "claude",
		Status: "500", StartedAt: now.Add(-30 * time.Minute),
	}); err != nil {
		t.Fatalf("写入组织 B trace: %v", err)
	}
	h := s.Handler(edSigner{})

	get := func(t *testing.T, path string) trace.Page {
		t.Helper()
		rec := gatewayRequest(t, h, http.MethodGet, path, "", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body.String())
		}
		return decodeTracePage(t, rec.Body.Bytes())
	}
	traceIDs := func(page trace.Page) []string {
		out := make([]string, len(page.Items))
		for i, item := range page.Items {
			out[i] = item.ID
		}
		return out
	}

	page := get(t, "/api/v1/gateway/traces?q=claude")
	if got := traceIDs(page); len(got) != 1 || got[0] != "t2" {
		t.Fatalf("q=claude 结果 = %v", got)
	}

	page = get(t, "/api/v1/gateway/traces?q=sess-c")
	if got := traceIDs(page); len(got) != 1 || got[0] != "t3" {
		t.Fatalf("q=session 结果 = %v", got)
	}

	page = get(t, "/api/v1/gateway/traces?status=blocked")
	if got := traceIDs(page); len(got) != 1 || got[0] != "t2" {
		t.Fatalf("status=blocked 结果 = %v", got)
	}

	page = get(t, "/api/v1/gateway/traces?status=error")
	if got := traceIDs(page); len(got) != 1 || got[0] != "t3" {
		t.Fatalf("status=error 结果 = %v（blocked 与 2xx 都不应出现）", got)
	}

	// 搜索条件与时间窗口组合。
	since := now.Add(-2 * time.Hour).Format(time.RFC3339)
	page = get(t, "/api/v1/gateway/traces?q=app-a&from="+since)
	if got := traceIDs(page); len(got) != 1 || got[0] != "t3" {
		t.Fatalf("q+from 结果 = %v", got)
	}

	// 搜索不命中且组织隔离生效。
	page = get(t, "/api/v1/gateway/traces?q=t4")
	if len(page.Items) != 0 {
		t.Fatalf("组织 A 不应看到组织 B trace: %v", traceIDs(page))
	}

	// 带搜索条件的 keyset 分页保持排序与 has_more。
	page = get(t, "/api/v1/gateway/traces?q=app-a&limit=1")
	if got := traceIDs(page); len(got) != 1 || got[0] != "t3" || !page.HasMore || page.NextCursor == "" {
		t.Fatalf("q 第一页 = %v has_more=%v cursor=%q", got, page.HasMore, page.NextCursor)
	}
	next := get(t, "/api/v1/gateway/traces?q=app-a&limit=1&cursor="+page.NextCursor)
	if got := traceIDs(next); len(got) != 1 || got[0] != "t1" || next.HasMore {
		t.Fatalf("q 第二页 = %v has_more=%v", got, next.HasMore)
	}

	// 未知 status 必须显式报错，不能退化为全部。
	rec := gatewayRequest(t, h, http.MethodGet, "/api/v1/gateway/traces?status=weird", "", "")
	if rec.Code != http.StatusBadRequest || !jsonContains(rec, "invalid_status") {
		t.Fatalf("非法 status = %d %s", rec.Code, rec.Body.String())
	}
}
