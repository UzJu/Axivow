package persist

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
	"github.com/UzJu/Axivow/backend/internal/gateway/trace"
)

// seedTraceFilterRows writes org-scoped traces used by the search/status tests.
// Times are truncated to seconds because the table stores timestamptz.
func seedTraceFilterRows(t *testing.T, pool *pgxpool.Pool) time.Time {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	a := NewTraces(pool)
	a.SetOrganizationID(testOrg)
	for _, row := range []trace.Trace{
		{ID: "trace-1", SessionID: "sess-1", AppID: "app-a", Model: "gpt", Status: "200", StartedAt: now.Add(-3 * time.Hour)},
		{ID: "trace-2", SessionID: "sess-2", AppID: "app-b", Model: "claude", Status: "blocked", StartedAt: now.Add(-2 * time.Hour)},
		{ID: "trace-3", SessionID: "sess-3", AppID: "app-a", Model: "gpt", Status: "502", StartedAt: now.Add(-time.Hour)},
	} {
		if err := a.Write(ctx, row); err != nil {
			t.Fatalf("写入 trace %s: %v", row.ID, err)
		}
	}
	b := NewTraces(pool)
	b.SetOrganizationID(testOrgB)
	if err := b.Write(ctx, trace.Trace{
		ID: "trace-4", SessionID: "sess-4", AppID: "app-a", Model: "claude",
		Status: "500", StartedAt: now.Add(-30 * time.Minute),
	}); err != nil {
		t.Fatalf("写入组织 B trace: %v", err)
	}
	return now
}

func traceIDs(items []trace.Trace) []string {
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = item.ID
	}
	return out
}

func TestQueryFilteredTraceSearchAndStatus(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	now := seedTraceFilterRows(t, pool)
	store := NewTraces(pool)
	store.SetOrganizationID(testOrg)
	from := now.Add(-4 * time.Hour)
	to := now.Add(time.Minute)

	cases := []struct {
		name   string
		filter TraceFilter
		want   []string
	}{
		{
			name:   "q 命中 model",
			filter: TraceFilter{Query: trace.Query{From: from, To: to}, Search: "claude"},
			want:   []string{"trace-2"},
		},
		{
			name:   "q 命中 session_id",
			filter: TraceFilter{Query: trace.Query{From: from, To: to}, Search: "SESS-1"},
			want:   []string{"trace-1"},
		},
		{
			name:   "q 命中 app_id 保持时间倒序",
			filter: TraceFilter{Query: trace.Query{From: from, To: to}, Search: "app-a"},
			want:   []string{"trace-3", "trace-1"},
		},
		{
			name:   "q 不命中",
			filter: TraceFilter{Query: trace.Query{From: from, To: to}, Search: "no-such-trace"},
			want:   nil,
		},
		{
			name:   "q 中的 % 按字面匹配",
			filter: TraceFilter{Query: trace.Query{From: from, To: to}, Search: "app-a%"},
			want:   nil,
		},
		{
			name:   "status=blocked",
			filter: TraceFilter{Query: trace.Query{From: from, To: to}, Status: "blocked"},
			want:   []string{"trace-2"},
		},
		{
			name:   "status=error 只含 5xx",
			filter: TraceFilter{Query: trace.Query{From: from, To: to}, Status: "error"},
			want:   []string{"trace-3"},
		},
		{
			name: "q 与时间窗口组合",
			filter: TraceFilter{
				Query:  trace.Query{From: now.Add(-90 * time.Minute), To: to},
				Search: "app-a",
			},
			want: []string{"trace-3"},
		},
		{
			name: "q 与 status 组合",
			filter: TraceFilter{
				Query:  trace.Query{From: from, To: to},
				Search: "app-a",
				Status: "error",
			},
			want: []string{"trace-3"},
		},
		{
			name: "q 与 status 互斥",
			filter: TraceFilter{
				Query:  trace.Query{From: from, To: to},
				Search: "app-b",
				Status: "error",
			},
			want: nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			page, err := store.QueryFiltered(ctx, tc.filter)
			if err != nil {
				t.Fatal(err)
			}
			got := traceIDs(page.Items)
			if len(got) != len(tc.want) {
				t.Fatalf("items = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("items = %v, want %v", got, tc.want)
				}
			}
		})
	}
}

func TestQueryFilteredTracePaginationAndOrganizationIsolation(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	now := seedTraceFilterRows(t, pool)
	store := NewTraces(pool)
	store.SetOrganizationID(testOrg)
	base := trace.Query{From: now.Add(-4 * time.Hour), To: now.Add(time.Minute)}

	page, err := store.QueryFiltered(ctx, TraceFilter{Query: base, Search: "app-a"})
	if err != nil {
		t.Fatal(err)
	}
	if got := traceIDs(page.Items); len(got) != 2 || got[0] != "trace-3" || got[1] != "trace-1" {
		t.Fatalf("组织 A 搜索结果 = %v（组织 B 不应出现）", got)
	}

	// 组织 B 中同样 app-a 的行不能被组织 A 查到，反过来也一样。
	other := NewTraces(pool)
	other.SetOrganizationID(testOrgB)
	pageB, err := other.QueryFiltered(ctx, TraceFilter{Query: base, Search: "app-a"})
	if err != nil {
		t.Fatal(err)
	}
	if got := traceIDs(pageB.Items); len(got) != 1 || got[0] != "trace-4" {
		t.Fatalf("组织 B 搜索结果 = %v", got)
	}
	if page, err = store.QueryFiltered(ctx, TraceFilter{Query: base, Search: "trace-4"}); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 0 {
		t.Fatalf("组织 A 不应看到组织 B trace: %v", traceIDs(page.Items))
	}

	// 搜索条件必须与 keyset 分页兼容。
	page, err = store.QueryFiltered(ctx, TraceFilter{Query: trace.Query{From: base.From, To: base.To, Limit: 1}, Search: "app-a"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].ID != "trace-3" || !page.HasMore || page.NextCursor == "" {
		t.Fatalf("第一页 = %+v has_more=%v", traceIDs(page.Items), page.HasMore)
	}
	next, err := store.QueryFiltered(ctx, TraceFilter{Query: trace.Query{
		From: base.From, To: base.To, Limit: 1, Cursor: page.NextCursor,
	}, Search: "app-a"})
	if err != nil {
		t.Fatal(err)
	}
	if len(next.Items) != 1 || next.Items[0].ID != "trace-1" || next.HasMore {
		t.Fatalf("第二页 = %+v has_more=%v", traceIDs(next.Items), next.HasMore)
	}
}

// seedAuditRows inserts gateway audit rows for org A (e1-e3) and org B (e4).
func seedAuditRows(t *testing.T, pool *pgxpool.Pool) time.Time {
	t.Helper()
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	rows := []struct {
		org      string
		at       time.Time
		decision string
		ev       audit.Event
	}{
		{testOrg, now.Add(-3 * time.Hour), "allow", audit.Event{EventID: "e1", AppID: "app-a", Model: "gpt", KeyID: "k1", RouteID: "route-a"}},
		{testOrg, now.Add(-2 * time.Hour), "deny", audit.Event{EventID: "e2", AppID: "app-b", Model: "claude", KeyID: "k2", RouteID: "route-b"}},
		{testOrg, now.Add(-time.Hour), "redact", audit.Event{EventID: "e3", AppID: "app-a", Model: "claude", KeyID: "k3", RouteID: "route-a"}},
		{testOrgB, now.Add(-30 * time.Minute), "deny", audit.Event{EventID: "e4", AppID: "app-a", Model: "claude", KeyID: "k1", RouteID: "route-a"}},
	}
	for _, row := range rows {
		row.ev.OccurredAt = row.at
		row.ev.Decision = row.decision
		payload, err := json.Marshal(row.ev)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO gateway_audit (organization_id, event_id, occurred_at, decision, payload)
VALUES ($1,$2,$3,$4,$5)`, row.org, row.ev.EventID, row.at, row.decision, payload); err != nil {
			t.Fatalf("插入 audit %s: %v", row.ev.EventID, err)
		}
	}
	return now
}

func auditIDs(items []audit.Event) []string {
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = item.EventID
	}
	return out
}

func TestQueryAuditEventsSearch(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	now := seedAuditRows(t, pool)
	base := AuditSearchFilter{OrganizationID: testOrg, From: now.Add(-4 * time.Hour), To: now.Add(time.Minute)}

	cases := []struct {
		name   string
		filter AuditSearchFilter
		want   []string
	}{
		{
			name:   "q 命中 app_id",
			filter: func() AuditSearchFilter { f := base; f.Search = "app-b"; return f }(),
			want:   []string{"e2"},
		},
		{
			name:   "q 命中 model",
			filter: func() AuditSearchFilter { f := base; f.Search = "CLAUDE"; return f }(),
			want:   []string{"e3", "e2"},
		},
		{
			name:   "q 命中 key_id 且不跨组织",
			filter: func() AuditSearchFilter { f := base; f.Search = "k1"; return f }(),
			want:   []string{"e1"},
		},
		{
			name:   "q 命中 event_id",
			filter: func() AuditSearchFilter { f := base; f.Search = "e2"; return f }(),
			want:   []string{"e2"},
		},
		{
			name:   "q 不命中",
			filter: func() AuditSearchFilter { f := base; f.Search = "no-such-event"; return f }(),
			want:   nil,
		},
		{
			name:   "q 中的 _ 按字面匹配",
			filter: func() AuditSearchFilter { f := base; f.Search = "app_a"; return f }(),
			want:   nil,
		},
		{
			name: "q 与 decision 组合",
			filter: func() AuditSearchFilter {
				f := base
				f.Search = "claude"
				f.Decision = "deny"
				return f
			}(),
			want: []string{"e2"},
		},
		{
			name: "decision 与 q 互斥",
			filter: func() AuditSearchFilter {
				f := base
				f.Search = "claude"
				f.Decision = "allow"
				return f
			}(),
			want: nil,
		},
		{
			name: "q 与时间窗口组合",
			filter: func() AuditSearchFilter {
				f := base
				f.Search = "app-a"
				f.From = now.Add(-90 * time.Minute)
				return f
			}(),
			want: []string{"e3"},
		},
		{
			name:   "route_id 精确匹配且不跨组织",
			filter: func() AuditSearchFilter { f := base; f.RouteID = "route-a"; return f }(),
			want:   []string{"e3", "e1"},
		},
		{
			name: "route_id 与 decision 组合",
			filter: func() AuditSearchFilter {
				f := base
				f.RouteID = "route-a"
				f.Decision = "allow"
				return f
			}(),
			want: []string{"e1"},
		},
		{
			name: "route_id 与 q 组合",
			filter: func() AuditSearchFilter {
				f := base
				f.RouteID = "route-a"
				f.Search = "claude"
				return f
			}(),
			want: []string{"e3"},
		},
		{
			name:   "route_id 不存在",
			filter: func() AuditSearchFilter { f := base; f.RouteID = "route-none"; return f }(),
			want:   nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, hasMore, err := QueryAuditEvents(ctx, pool, tc.filter)
			if err != nil {
				t.Fatal(err)
			}
			if ids := auditIDs(got); len(ids) != len(tc.want) || (len(ids) > 0 && !equalStrings(ids, tc.want)) {
				t.Fatalf("items = %v, want %v", ids, tc.want)
			}
			if hasMore {
				t.Fatalf("unexpected has_more")
			}
		})
	}
}

func TestQueryAuditEventsPaginationAndIsolation(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	now := seedAuditRows(t, pool)
	filter := AuditSearchFilter{
		OrganizationID: testOrg,
		Search:         "app-a",
		From:           now.Add(-4 * time.Hour),
		To:             now.Add(time.Minute),
		Limit:          1,
	}
	first, hasMore, err := QueryAuditEvents(ctx, pool, filter)
	if err != nil {
		t.Fatal(err)
	}
	if ids := auditIDs(first); !equalStrings(ids, []string{"e3"}) || !hasMore {
		t.Fatalf("第一页 = %v has_more=%v", ids, hasMore)
	}
	filter.Offset = 1
	second, hasMore, err := QueryAuditEvents(ctx, pool, filter)
	if err != nil {
		t.Fatal(err)
	}
	if ids := auditIDs(second); !equalStrings(ids, []string{"e1"}) || hasMore {
		t.Fatalf("第二页 = %v has_more=%v（组织 B 的 e4 不应出现）", ids, hasMore)
	}

	other := filter
	other.OrganizationID = testOrgB
	other.Offset = 0
	rowsB, _, err := QueryAuditEvents(ctx, pool, other)
	if err != nil {
		t.Fatal(err)
	}
	if ids := auditIDs(rowsB); !equalStrings(ids, []string{"e4"}) {
		t.Fatalf("组织 B 搜索结果 = %v", ids)
	}

	other.OrganizationID = ""
	if _, _, err := QueryAuditEvents(ctx, pool, other); !errors.Is(err, ErrOrganizationNotSet) {
		t.Fatalf("未绑定组织应报错，得到 %v", err)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
