package postgres

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

type sensitiveFixture struct {
	store      *Store
	ctx        context.Context
	orgID      string
	endpointID string
	sessionID  string
}

func newSensitiveFixture(t *testing.T) sensitiveFixture {
	t.Helper()
	store := newTestStore(t)
	ctx := context.Background()
	f := sensitiveFixture{store: store, ctx: ctx}
	if err := store.pool.QueryRow(ctx,
		`INSERT INTO organizations (name) VALUES ('org-sensitive-fixture') RETURNING id`).Scan(&f.orgID); err != nil {
		t.Fatalf("插入组织: %v", err)
	}
	if err := store.pool.QueryRow(ctx,
		`INSERT INTO endpoints (organization_id, hostname, os, architecture)
		 VALUES ($1, 'host-a', 'darwin', 'arm64') RETURNING id`, f.orgID).Scan(&f.endpointID); err != nil {
		t.Fatalf("插入 endpoint: %v", err)
	}
	if err := store.pool.QueryRow(ctx,
		`INSERT INTO agent_sessions
		   (organization_id, endpoint_id, os_user_id, agent_instance_id, agent_product, native_session_id)
		 VALUES ($1, $2, '501', 'inst-1', 'claude-code', 'sess-1') RETURNING id`,
		f.orgID, f.endpointID).Scan(&f.sessionID); err != nil {
		t.Fatalf("插入 session: %v", err)
	}
	return f
}

func (f sensitiveFixture) insert(t *testing.T, eventID string, observedAt time.Time, nativeName, fieldsJSON string) {
	t.Helper()
	f.insertScoped(t, f.orgID, f.endpointID, f.sessionID, eventID, observedAt, nativeName, fieldsJSON)
}

func (f sensitiveFixture) insertScoped(t *testing.T, orgID, endpointID, sessionID, eventID string, observedAt time.Time, nativeName, fieldsJSON string) {
	t.Helper()
	var endpointArg, sessionArg any
	if endpointID != "" {
		endpointArg = endpointID
	}
	if sessionID != "" {
		sessionArg = sessionID
	}
	if _, err := f.store.pool.Exec(f.ctx, `
INSERT INTO runtime_events
  (organization_id, installation_id, endpoint_id, session_id, event_id, sequence, agent_product,
   surface, native_event_name, normalized_fields, observed_at)
VALUES ($1, 'inst-1', $2, $3, $4, 1, 'claude-code', 'hook', $5, $6::jsonb, $7)`,
		orgID, endpointArg, sessionArg, eventID, nativeName, fieldsJSON, observedAt); err != nil {
		t.Fatalf("插入事件 %s: %v", eventID, err)
	}
	// 敏感信息页只读 runtime_dlp_events；直接写原始行后按生产投影函数维护读模型，
	// 与 IngestEvents 的写入路径保持一致。
	projectTestDlpEvent(t, f.store, orgID, "inst-1", eventID, endpointID, sessionID, "claude-code", nativeName, fieldsJSON, "", observedAt)
}

func facetCounts(items []runtime.SensitiveFacet) map[string]int {
	out := make(map[string]int, len(items))
	for _, item := range items {
		out[item.Value] = item.Count
	}
	return out
}

func TestListSensitiveEventsFacetsAndTotal(t *testing.T) {
	f := newSensitiveFixture(t)
	base := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	f.insert(t, "evt-a", base.Add(3*time.Second), "claude.tool",
		`{"_axivow_dlp":{"categories":["pii.email","pii.phone"],"applied":true}}`)
	f.insert(t, "evt-b", base.Add(2*time.Second), "claude.tool",
		`{"_axivow_dlp":{"categories":["pii.email"],"applied":false}}`)
	f.insert(t, "evt-c", base.Add(time.Second), "claude.prompt",
		`{"_axivow_dlp":{"categories":["secret.api_key"]}}`)
	f.insert(t, "evt-d", base, "claude.prompt", `{"prompt":"no dlp metadata"}`)
	f.insert(t, "evt-e", base.Add(-time.Second), "claude.tool",
		`{"_axivow_dlp":{"categories":["pii.email","pii.email"],"applied":true}}`)
	// 其他组织的事件不能进入当前组织的聚合与列表。
	var otherOrg string
	if err := f.store.pool.QueryRow(f.ctx,
		`INSERT INTO organizations (name) VALUES ('org-other') RETURNING id`).Scan(&otherOrg); err != nil {
		t.Fatalf("插入其他组织: %v", err)
	}
	// 其他组织的事件不能进入当前组织的聚合与列表（复用端点/会话只是为了让
	// CHECK 约束允许 agent 事件；租户过滤只看 organization_id）。
	f.insertScoped(t, otherOrg, f.endpointID, f.sessionID, "evt-other", base.Add(4*time.Second), "claude.tool",
		`{"_axivow_dlp":{"categories":["pii.email"],"applied":true}}`)

	page, err := f.store.ListSensitiveEvents(f.ctx, f.orgID, runtime.SensitiveEventFilter{})
	if err != nil {
		t.Fatalf("ListSensitiveEvents: %v", err)
	}
	if page.Total != 4 {
		t.Fatalf("Total 应为 4（含重复类别的 evt-e，不含无 DLP 与其他组织事件），得到 %d", page.Total)
	}
	if len(page.Items) != 4 {
		t.Fatalf("应返回 4 条，得到 %d", len(page.Items))
	}
	wantOrder := []string{"evt-a", "evt-b", "evt-c", "evt-e"}
	for i, want := range wantOrder {
		if page.Items[i].EventID != want {
			t.Fatalf("第 %d 条应为 %s，得到 %s", i, want, page.Items[i].EventID)
		}
	}
	// evt-e 的 categories 数组有重复项；旧实现逐元素展开计数，这里保持一致。
	wantCategories := map[string]int{"pii.email": 4, "pii.phone": 1, "secret.api_key": 1}
	gotCategories := facetCounts(page.Facets.Categories)
	if len(gotCategories) != len(wantCategories) {
		t.Fatalf("类别 facets 不符: %#v", page.Facets.Categories)
	}
	for k, v := range wantCategories {
		if gotCategories[k] != v {
			t.Fatalf("类别 %s 应为 %d，得到 %d: %#v", k, v, gotCategories[k], page.Facets.Categories)
		}
	}
	if page.Facets.Categories[0].Value != "pii.email" || page.Facets.Categories[0].Count != 4 {
		t.Fatalf("类别 facets 应按计数倒序: %#v", page.Facets.Categories)
	}
	wantActions := map[string]int{"applied": 2, "detected": 2}
	if got := facetCounts(page.Facets.Actions); len(got) != len(wantActions) ||
		got["applied"] != wantActions["applied"] || got["detected"] != wantActions["detected"] {
		t.Fatalf("动作 facets 不符: %#v", page.Facets.Actions)
	}
	// 事件 facets 按 native_event_name 聚合命中事件数（不是分类数）。
	wantEvents := map[string]int{"claude.tool": 3, "claude.prompt": 1}
	if got := facetCounts(page.Facets.Events); len(got) != len(wantEvents) ||
		got["claude.tool"] != wantEvents["claude.tool"] || got["claude.prompt"] != wantEvents["claude.prompt"] {
		t.Fatalf("事件 facets 不符: %#v", page.Facets.Events)
	}
	// user_id 来自关联会话的 os_user_id。
	for _, item := range page.Items {
		if item.UserID != "501" {
			t.Fatalf("事件 %s 的 user_id 应为 501，得到 %q", item.EventID, item.UserID)
		}
	}
}

func TestListSensitiveEventsFilters(t *testing.T) {
	f := newSensitiveFixture(t)
	base := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	f.insert(t, "evt-a", base.Add(3*time.Second), "claude.tool",
		`{"_axivow_dlp":{"categories":["pii.email","pii.phone"],"applied":true}}`)
	f.insert(t, "evt-b", base.Add(2*time.Second), "claude.tool",
		`{"_axivow_dlp":{"categories":["pii.email"],"applied":false}}`)
	f.insert(t, "evt-c", base.Add(time.Second), "claude.prompt",
		`{"_axivow_dlp":{"categories":["secret.api_key"]}}`)

	cases := []struct {
		name   string
		filter runtime.SensitiveEventFilter
		wantID []string
	}{
		{"category", runtime.SensitiveEventFilter{Category: "pii.phone"}, []string{"evt-a"}},
		{"action-applied", runtime.SensitiveEventFilter{Action: "applied"}, []string{"evt-a"}},
		{"action-detected", runtime.SensitiveEventFilter{Action: "detected"}, []string{"evt-b", "evt-c"}},
		{"event-name", runtime.SensitiveEventFilter{Event: "claude.prompt"}, []string{"evt-c"}},
		{"time-range", runtime.SensitiveEventFilter{From: sensitiveTimePtr(base.Add(2 * time.Second)), To: sensitiveTimePtr(base.Add(3 * time.Second))}, []string{"evt-a", "evt-b"}},
		{"search-hostname", runtime.SensitiveEventFilter{Search: "host-a"}, []string{"evt-a", "evt-b", "evt-c"}},
		{"search-session", runtime.SensitiveEventFilter{Search: "sess-1"}, []string{"evt-a", "evt-b", "evt-c"}},
		{"search-native-event", runtime.SensitiveEventFilter{Search: "claude.prompt"}, []string{"evt-c"}},
		{"endpoint", runtime.SensitiveEventFilter{EndpointID: f.endpointID}, []string{"evt-a", "evt-b", "evt-c"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			page, err := f.store.ListSensitiveEvents(f.ctx, f.orgID, tc.filter)
			if err != nil {
				t.Fatalf("ListSensitiveEvents: %v", err)
			}
			if page.Total != len(tc.wantID) {
				t.Fatalf("Total 应为 %d，得到 %d", len(tc.wantID), page.Total)
			}
			if len(page.Items) != len(tc.wantID) {
				t.Fatalf("items 应为 %d 条，得到 %d", len(tc.wantID), len(page.Items))
			}
			for i, want := range tc.wantID {
				if page.Items[i].EventID != want {
					t.Fatalf("第 %d 条应为 %s，得到 %s", i, want, page.Items[i].EventID)
				}
			}
		})
	}
}

func TestListSensitiveEventsSearchesOSUser(t *testing.T) {
	f := newSensitiveFixture(t)
	base := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	f.insert(t, "evt-a", base, "claude.tool", `{"_axivow_dlp":{"categories":["pii.email"]}}`)

	// fixture 的会话 os_user_id 为 501；hostname、native_session_id 和原生事件名
	// 都不含该值，因此命中只能来自 os_user_id 搜索。
	page, err := f.store.ListSensitiveEvents(f.ctx, f.orgID, runtime.SensitiveEventFilter{Search: "501"})
	if err != nil {
		t.Fatalf("ListSensitiveEvents: %v", err)
	}
	if page.Total != 1 || len(page.Items) != 1 || page.Items[0].EventID != "evt-a" {
		t.Fatalf("按 OS 用户搜索应命中 evt-a: %#v", page.Items)
	}
}

func TestListSensitiveEventsFiltersAgentProduct(t *testing.T) {
	f := newSensitiveFixture(t)
	base := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	f.insert(t, "evt-claude", base.Add(time.Second), "claude.tool",
		`{"_axivow_dlp":{"categories":["pii.email"]}}`)
	f.insertGatewayEvent(t, "evt-gateway", base, `{"_axivow_dlp":{"categories":["pii.email"]}}`)

	cases := map[string]string{"gateway": "evt-gateway", "claude-code": "evt-claude"}
	for product, wantID := range cases {
		t.Run(product, func(t *testing.T) {
			page, err := f.store.ListSensitiveEvents(f.ctx, f.orgID, runtime.SensitiveEventFilter{AgentProduct: product})
			if err != nil {
				t.Fatalf("ListSensitiveEvents: %v", err)
			}
			if page.Total != 1 || len(page.Items) != 1 || page.Items[0].EventID != wantID {
				t.Fatalf("agent_product=%s 应只命中 %s: %#v", product, wantID, page.Items)
			}
			if page.Items[0].AgentProduct != product {
				t.Fatalf("agent_product 应为 %s，得到 %s", product, page.Items[0].AgentProduct)
			}
			// Total 仍由动作分组之和得出，event facet 不重复计数。
			if got := facetCounts(page.Facets.Events); got[page.Items[0].NativeEventName] != 1 {
				t.Fatalf("筛选范围内的事件 facet 不符: %#v", page.Facets.Events)
			}
		})
	}
}

func TestNewSensitiveEventQueryAgentProduct(t *testing.T) {
	q := newSensitiveEventQuery("org-1", runtime.SensitiveEventFilter{AgentProduct: "claude-code"})
	if len(q.args) != 2 || q.args[0] != "org-1" || q.args[1] != "claude-code" {
		t.Fatalf("agent_product 参数不符: %#v", q.args)
	}
	where := strings.Join(q.where, " AND ")
	if !strings.Contains(where, "e.agent_product = $2") {
		t.Fatalf("缺少 agent_product 精确匹配条件: %s", where)
	}
	if q.aggJoins != "" {
		t.Fatalf("agent_product 过滤不应引入 join: %q", q.aggJoins)
	}

	empty := newSensitiveEventQuery("org-1", runtime.SensitiveEventFilter{})
	if len(empty.args) != 1 {
		t.Fatalf("空 agent_product 不应新增参数: %#v", empty.args)
	}
	if strings.Contains(strings.Join(empty.where, " AND "), "agent_product") {
		t.Fatalf("空 agent_product 不应生成条件: %#v", empty.where)
	}
}

func TestListSensitiveEventsInvalidEndpointReturnsEmptyPage(t *testing.T) {
	f := newSensitiveFixture(t)
	f.insert(t, "evt-a", time.Now().UTC(), "claude.tool",
		`{"_axivow_dlp":{"categories":["pii.email"],"applied":true}}`)

	page, err := f.store.ListSensitiveEvents(f.ctx, f.orgID, runtime.SensitiveEventFilter{
		EndpointID: "not-a-uuid",
		Limit:      7,
		Offset:     3,
	})
	if err != nil {
		t.Fatalf("非法 endpoint_id 不应报错: %v", err)
	}
	if page.Total != 0 || len(page.Items) != 0 {
		t.Fatalf("非法 endpoint_id 应返回空结果: %#v", page)
	}
	if page.Limit != 7 || page.Offset != 3 {
		t.Fatalf("分页元数据应原样返回: limit=%d offset=%d", page.Limit, page.Offset)
	}
	if len(page.Facets.Categories) != 0 || len(page.Facets.Actions) != 0 {
		t.Fatalf("空结果的 facets 应为空: %#v", page.Facets)
	}
}

func TestListSensitiveEventsPagination(t *testing.T) {
	f := newSensitiveFixture(t)
	base := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	// evt-1 与 evt-2 的 observed_at 相同，用 event_id DESC 决定先后。
	f.insert(t, "evt-1", base.Add(3*time.Second), "claude.tool", `{"_axivow_dlp":{"categories":["pii.email"]}}`)
	f.insert(t, "evt-2", base.Add(3*time.Second), "claude.tool", `{"_axivow_dlp":{"categories":["pii.email"]}}`)
	f.insert(t, "evt-3", base.Add(2*time.Second), "claude.tool", `{"_axivow_dlp":{"categories":["pii.email"]}}`)
	f.insert(t, "evt-4", base.Add(time.Second), "claude.tool", `{"_axivow_dlp":{"categories":["pii.email"]}}`)

	page, err := f.store.ListSensitiveEvents(f.ctx, f.orgID, runtime.SensitiveEventFilter{Limit: 2, Offset: 1})
	if err != nil {
		t.Fatalf("ListSensitiveEvents: %v", err)
	}
	if page.Total != 4 || page.Limit != 2 || page.Offset != 1 {
		t.Fatalf("分页元数据不符: total=%d limit=%d offset=%d", page.Total, page.Limit, page.Offset)
	}
	want := []string{"evt-1", "evt-3"}
	for i, id := range want {
		if page.Items[i].EventID != id {
			t.Fatalf("第 %d 条应为 %s，得到 %s", i, id, page.Items[i].EventID)
		}
	}
}

func TestListSensitiveEventsToleratesMalformedCategories(t *testing.T) {
	f := newSensitiveFixture(t)
	base := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	f.insert(t, "evt-good", base.Add(2*time.Second), "claude.tool",
		`{"_axivow_dlp":{"categories":["pii.email"],"applied":true}}`)
	f.insert(t, "evt-bad", base.Add(time.Second), "claude.tool",
		`{"_axivow_dlp":{"categories":"not-an-array","applied":false}}`)

	page, err := f.store.ListSensitiveEvents(f.ctx, f.orgID, runtime.SensitiveEventFilter{})
	if err != nil {
		t.Fatalf("损坏的 categories 不应让列表失败: %v", err)
	}
	if page.Total != 2 || len(page.Items) != 2 {
		t.Fatalf("两条事件都应计入: total=%d items=%d", page.Total, len(page.Items))
	}
	if got := facetCounts(page.Facets.Categories); len(got) != 1 || got["pii.email"] != 1 {
		t.Fatalf("只有合法数组应贡献类别 facet: %#v", page.Facets.Categories)
	}
	if got := facetCounts(page.Facets.Actions); got["applied"] != 1 || got["detected"] != 1 {
		t.Fatalf("动作 facet 应覆盖全部匹配行: %#v", page.Facets.Actions)
	}
}

func TestSensitiveEventQueriesUseReadModelIndex(t *testing.T) {
	f := newSensitiveFixture(t)
	base := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 200; i++ {
		fields := `{"prompt":"no dlp metadata"}`
		if i%2 == 0 {
			fields = `{"_axivow_dlp":{"categories":["pii.email"],"applied":true}}`
		}
		f.insert(t, "evt-"+strconv.Itoa(i), base.Add(time.Duration(i)*time.Second), "claude.tool", fields)
	}

	q := newSensitiveEventQuery(f.orgID, runtime.SensitiveEventFilter{})
	tx, err := f.store.pool.Begin(f.ctx)
	if err != nil {
		t.Fatalf("开启事务: %v", err)
	}
	defer tx.Rollback(f.ctx)
	if _, err := tx.Exec(f.ctx, `SET LOCAL enable_seqscan = off`); err != nil {
		t.Fatalf("关闭 seqscan: %v", err)
	}

	plans := map[string]struct {
		sql  string
		args []any
	}{}
	listSQL, listArgs := sensitiveEventListSQL(q, 20, 0)
	plans["list"] = struct {
		sql  string
		args []any
	}{listSQL, listArgs}
	countSQL, countArgs := sensitiveEventCountSQL(q)
	plans["count"] = struct {
		sql  string
		args []any
	}{countSQL, countArgs}
	facetSQL, facetArgs := sensitiveEventFacetSQL(q)
	plans["facets"] = struct {
		sql  string
		args []any
	}{facetSQL, facetArgs}

	for name, p := range plans {
		rows, err := tx.Query(f.ctx, "EXPLAIN (COSTS OFF) "+p.sql, p.args...)
		if err != nil {
			t.Fatalf("%s EXPLAIN: %v", name, err)
		}
		var b strings.Builder
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				rows.Close()
				t.Fatalf("%s 读取计划: %v", name, err)
			}
			b.WriteString(line)
			b.WriteString("\n")
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			t.Fatalf("%s 读取计划: %v", name, err)
		}
		plan := b.String()
		// 读侧必须落在 runtime_dlp_events 上，不能再扫描原始 runtime_events。
		if !strings.Contains(plan, "runtime_dlp_events") {
			t.Fatalf("%s 计划未使用读模型表:\n%s", name, plan)
		}
		if strings.Contains(plan, "runtime_events ") || strings.Contains(plan, "runtime_events\n") {
			t.Fatalf("%s 计划仍在扫描原始 runtime_events:\n%s", name, plan)
		}
		if strings.Contains(plan, "Seq Scan on runtime_dlp_events") {
			t.Fatalf("%s 计划在关闭 seqscan 后仍选择顺序扫描:\n%s", name, plan)
		}
		if name == "list" && !strings.Contains(plan, "runtime_dlp_events_read_idx") {
			t.Fatalf("列表计划应使用 runtime_dlp_events_read_idx:\n%s", plan)
		}
	}
}

func sensitiveTimePtr(t time.Time) *time.Time {
	return &t
}
