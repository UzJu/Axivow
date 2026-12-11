package postgres

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func seedSessionRow(t *testing.T, store *Store, orgID, endpointID, nativeID, osUser, product, instance, status string,
	startedAt time.Time, lastEventAt *time.Time) string {
	t.Helper()
	var id string
	err := store.pool.QueryRow(context.Background(), `
INSERT INTO agent_sessions
  (organization_id, endpoint_id, os_user_id, agent_instance_id, agent_product, native_session_id,
   session_id_source, status, started_at, last_event_at)
VALUES ($1, $2, $3, $4, $5, $6, 'native', $7, $8, $9)
RETURNING id`,
		orgID, endpointID, osUser, instance, product, nativeID, status, startedAt, lastEventAt).Scan(&id)
	if err != nil {
		t.Fatalf("插入会话 %s: %v", nativeID, err)
	}
	return id
}

func seedSessionEventRow(t *testing.T, store *Store, orgID, endpointID, sessionID, eventID, nativeName, prompt string,
	observedAt time.Time) {
	t.Helper()
	var normalized *string
	if prompt != "" {
		payload, err := json.Marshal(map[string]string{"prompt": prompt})
		if err != nil {
			t.Fatalf("编码 prompt: %v", err)
		}
		value := string(payload)
		normalized = &value
	}
	_, err := store.pool.Exec(context.Background(), `
INSERT INTO runtime_events
  (organization_id, installation_id, endpoint_id, session_id, event_id, sequence, agent_product,
   surface, native_event_name, normalized_fields, observed_at)
VALUES ($1, 'inst-page', $2, $3, $4, 1, 'claude-code', 'cli', $5, $6::jsonb, $7)`,
		orgID, endpointID, sessionID, eventID, nativeName, normalized, observedAt)
	if err != nil {
		t.Fatalf("插入事件 %s: %v", eventID, err)
	}
}

func seedPolicyDecision(t *testing.T, store *Store, orgID, eventID, action string, observedAt time.Time) {
	t.Helper()
	if _, err := store.pool.Exec(context.Background(), `
INSERT INTO policy_decisions (organization_id, event_id, action, observed_at)
VALUES ($1, $2, $3, $4)`, orgID, eventID, action, observedAt); err != nil {
		t.Fatalf("插入策略决定 %s: %v", action, err)
	}
}

func TestListSessionPageSnapshotsOutNewSessions(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000c1"
	bootstrapOrg(ctx, t, store, orgID, "org-page-snapshot", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-alpha", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointOnline,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}

	base := time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		started := base.Add(time.Duration(i) * time.Minute)
		last := started.Add(30 * time.Second)
		seedSessionRow(t, store, orgID, endpoint.ID, "snap-"+string(rune('a'+i)), "501", "claude-code",
			"inst-snap", "active", started, &last)
	}

	query := runtime.SessionPageQuery{
		Page: 1, PageSize: 2,
		AsOf: base.Add(10 * time.Minute), From: base.Add(-time.Hour), To: base.Add(10 * time.Minute),
	}
	first, err := store.ListSessionPage(ctx, orgID, query)
	if err != nil {
		t.Fatalf("ListSessionPage page 1: %v", err)
	}
	if first.Total != 5 || len(first.Items) != 2 {
		t.Fatalf("page1 total=%d items=%d，期望 5/2", first.Total, len(first.Items))
	}
	if first.Items[0].NativeSessionID != "snap-e" || first.Items[1].NativeSessionID != "snap-d" {
		t.Fatalf("page1 顺序 = %s,%s，期望 snap-e,snap-d",
			first.Items[0].NativeSessionID, first.Items[1].NativeSessionID)
	}
	if first.Items[0].Hostname != "host-alpha" {
		t.Fatalf("hostname = %q", first.Items[0].Hostname)
	}
	if first.HasNewer {
		t.Fatalf("快照时刻不应报告新会话")
	}

	query.Page = 2
	second, err := store.ListSessionPage(ctx, orgID, query)
	if err != nil {
		t.Fatalf("ListSessionPage page 2: %v", err)
	}
	if len(second.Items) != 2 || second.Items[0].NativeSessionID != "snap-c" || second.Items[1].NativeSessionID != "snap-b" {
		t.Fatalf("page2 = %+v", second.Items)
	}

	// A session that becomes active after as_of must not move existing pages.
	newStarted := base.Add(11 * time.Minute)
	newLast := newStarted.Add(30 * time.Second)
	seedSessionRow(t, store, orgID, endpoint.ID, "snap-new", "501", "claude-code", "inst-snap", "active", newStarted, &newLast)

	// Advancing an existing session's last_event_at after the snapshot must not
	// remove it from the snapshot either.
	var snapEID string
	if err := store.pool.QueryRow(ctx, `SELECT id FROM agent_sessions
WHERE organization_id = $1 AND native_session_id = 'snap-e'`, orgID).Scan(&snapEID); err != nil {
		t.Fatalf("查询 snap-e: %v", err)
	}
	lateEventAt := base.Add(12 * time.Minute)
	seedSessionEventRow(t, store, orgID, endpoint.ID, snapEID, "evt-snap-e-late", "PreToolUse", "", lateEventAt)
	if _, err := store.pool.Exec(ctx, `UPDATE agent_sessions SET last_event_at = $1 WHERE id = $2`,
		lateEventAt, snapEID); err != nil {
		t.Fatalf("推进 snap-e last_event_at: %v", err)
	}

	query.Page = 1
	again, err := store.ListSessionPage(ctx, orgID, query)
	if err != nil {
		t.Fatalf("ListSessionPage after new session: %v", err)
	}
	if again.Total != 5 || len(again.Items) != 2 ||
		again.Items[0].NativeSessionID != "snap-e" || again.Items[1].NativeSessionID != "snap-d" {
		t.Fatalf("as_of 后翻页被新会话顶动: total=%d items=%+v", again.Total, again.Items)
	}
	if !again.HasNewer {
		t.Fatalf("as_of 之后出现新会话，has_newer 应为 true")
	}
}

func TestListSessionPageOrderFiltersSearchAndOrgBoundary(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000c2"
	bootstrapOrg(ctx, t, store, orgID, "org-page-filter", "admin")
	endpointA, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "match-host", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointOnline,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint A: %v", err)
	}
	endpointB, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "other-host", OS: "linux", Architecture: "amd64", Status: inventory.EndpointOnline,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint B: %v", err)
	}

	base := time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)
	lastA := base.Add(1 * time.Minute)
	lastB := base.Add(2 * time.Minute)
	lastC := base.Add(3 * time.Minute)
	idA := seedSessionRow(t, store, orgID, endpointA.ID, "filter-a", "alice", "claude-code", "inst-a", "active", base, &lastA)
	idB := seedSessionRow(t, store, orgID, endpointB.ID, "filter-b", "bob", "codex", "inst-b", "ended", base, &lastB)
	idC := seedSessionRow(t, store, orgID, endpointA.ID, "filter-c", "carol", "claude-code", "inst-c", "active", base, &lastC)
	seedSessionEventRow(t, store, orgID, endpointB.ID, idB, "evt-title-b", "UserPromptSubmit", "find the needle", base.Add(90*time.Second))
	// filter-a carries a runtime risk decision; filter-c has a coverage gap.
	seedSessionEventRow(t, store, orgID, endpointA.ID, idA, "evt-risk-a", "PreToolUse", "", lastA)
	seedPolicyDecision(t, store, orgID, "evt-risk-a", "denied", lastA)
	seedSessionEventRow(t, store, orgID, endpointA.ID, idC, "evt-gap-c", "AxivowCoverageGap", "", lastC)
	if _, err := store.pool.Exec(ctx, `
UPDATE agent_sessions SET title = '标题检索词' WHERE organization_id = $1 AND id = $2`, orgID, idA); err != nil {
		t.Fatalf("写入 AI 标题: %v", err)
	}

	// Another organization must never leak into the page.
	otherOrg := "00000000-0000-4000-8000-0000000000c3"
	bootstrapOrg(ctx, t, store, otherOrg, "org-page-other", "admin")
	otherEndpoint, err := store.CreateEndpoint(ctx, otherOrg, inventory.Endpoint{
		Hostname: "other-org-host", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointOnline,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint other: %v", err)
	}
	otherLast := base.Add(time.Hour)
	seedSessionRow(t, store, otherOrg, otherEndpoint.ID, "other-org-session", "alice", "claude-code", "inst-o", "active", base, &otherLast)

	window := func() (time.Time, time.Time) {
		return base.Add(-time.Hour), base.Add(time.Hour)
	}
	from, to := window()
	recent, err := store.ListSessionPage(ctx, orgID, runtime.SessionPageQuery{
		Page: 1, PageSize: 20, AsOf: to, From: from, To: to,
	})
	if err != nil {
		t.Fatalf("recent: %v", err)
	}
	if recent.Total != 3 {
		t.Fatalf("recent total = %d，期望 3（不得跨组织）", recent.Total)
	}
	if recent.Items[0].NativeSessionID != "filter-c" || recent.Items[2].NativeSessionID != "filter-a" {
		t.Fatalf("recent 顺序 = %+v", recent.Items)
	}

	oldest, err := store.ListSessionPage(ctx, orgID, runtime.SessionPageQuery{
		Page: 1, PageSize: 20, AsOf: to, From: from, To: to, OrderOldest: true,
	})
	if err != nil {
		t.Fatalf("oldest: %v", err)
	}
	if oldest.Items[0].NativeSessionID != "filter-a" || oldest.Items[2].NativeSessionID != "filter-c" {
		t.Fatalf("oldest 顺序 = %+v", oldest.Items)
	}

	tests := []struct {
		name  string
		query runtime.SessionPageQuery
		want  []string
	}{
		{name: "endpoint", query: runtime.SessionPageQuery{EndpointID: endpointA.ID}, want: []string{"filter-c", "filter-a"}},
		{name: "os user", query: runtime.SessionPageQuery{OSUserID: "alice"}, want: []string{"filter-a"}},
		{name: "product", query: runtime.SessionPageQuery{AgentProduct: "codex"}, want: []string{"filter-b"}},
		{name: "active includes resumed status", query: runtime.SessionPageQuery{Status: runtime.SessionActive}, want: []string{"filter-c", "filter-a"}},
		{name: "ended", query: runtime.SessionPageQuery{Status: runtime.SessionEnded}, want: []string{"filter-b"}},
		{name: "search hostname", query: runtime.SessionPageQuery{Q: "match-host"}, want: []string{"filter-c", "filter-a"}},
		{name: "search user", query: runtime.SessionPageQuery{Q: "bob"}, want: []string{"filter-b"}},
		{name: "search product", query: runtime.SessionPageQuery{Q: "codex"}, want: []string{"filter-b"}},
		{name: "prompt search requires sensitive", query: runtime.SessionPageQuery{Q: "needle"}, want: nil},
		{name: "search title projection", query: runtime.SessionPageQuery{Q: "needle", AllowPromptSearch: true}, want: []string{"filter-b"}},
		{name: "AI title search requires sensitive", query: runtime.SessionPageQuery{Q: "标题检索词"}, want: nil},
		{name: "search AI title", query: runtime.SessionPageQuery{Q: "标题检索词", AllowPromptSearch: true}, want: []string{"filter-a"}},
		{name: "risk filter", query: runtime.SessionPageQuery{Risk: "risk"}, want: []string{"filter-a"}},
		{name: "gap filter", query: runtime.SessionPageQuery{Risk: "gap"}, want: []string{"filter-c"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.query.Page, tc.query.PageSize, tc.query.AsOf, tc.query.From, tc.query.To = 1, 20, to, from, to
			result, err := store.ListSessionPage(ctx, orgID, tc.query)
			if err != nil {
				t.Fatalf("ListSessionPage: %v", err)
			}
			if result.Total != len(tc.want) || len(result.Items) != len(tc.want) {
				t.Fatalf("total=%d items=%+v，期望 %v", result.Total, result.Items, tc.want)
			}
			for i := range tc.want {
				if result.Items[i].NativeSessionID != tc.want[i] {
					t.Fatalf("items[%d] = %s，期望 %s", i, result.Items[i].NativeSessionID, tc.want[i])
				}
			}
		})
	}

	empty, err := store.ListSessionPage(ctx, orgID, runtime.SessionPageQuery{
		Page: 1, PageSize: 20, AsOf: to, From: from, To: to, Q: "no-such-session",
	})
	if err != nil {
		t.Fatalf("empty: %v", err)
	}
	if empty.Total != 0 || empty.Items == nil || len(empty.Items) != 0 {
		t.Fatalf("空结果 total=%d items=%#v", empty.Total, empty.Items)
	}
}

func TestListSessionPageClampsPageBeyondLastPage(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000c5"
	bootstrapOrg(ctx, t, store, orgID, "org-page-clamp", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-clamp", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointOnline,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		started := base.Add(time.Duration(i) * time.Minute)
		last := started.Add(30 * time.Second)
		seedSessionRow(t, store, orgID, endpoint.ID, "clamp-"+string(rune('a'+i)), "501", "claude-code",
			"inst-clamp", "active", started, &last)
	}
	query := runtime.SessionPageQuery{
		Page: 4, PageSize: 2,
		AsOf: base.Add(10 * time.Minute), From: base.Add(-time.Hour), To: base.Add(10 * time.Minute),
	}
	result, err := store.ListSessionPage(ctx, orgID, query)
	if err != nil {
		t.Fatalf("ListSessionPage: %v", err)
	}
	if result.Page != 3 || result.Total != 5 || len(result.Items) != 1 {
		t.Fatalf("page=%d total=%d items=%d，期望夹取到第 3 页", result.Page, result.Total, len(result.Items))
	}
	if result.Items[0].NativeSessionID != "clamp-a" {
		t.Fatalf("夹取后 items = %+v，期望最后一页 clamp-a", result.Items)
	}

	query.Page = 99
	result, err = store.ListSessionPage(ctx, orgID, query)
	if err != nil {
		t.Fatalf("ListSessionPage page 99: %v", err)
	}
	if result.Page != 3 {
		t.Fatalf("page 99 夹取后 = %d，期望 3", result.Page)
	}

	// Empty result with a high page also clamps to page 1.
	query.Page = 9
	query.Q = "no-such-session"
	result, err = store.ListSessionPage(ctx, orgID, query)
	if err != nil {
		t.Fatalf("ListSessionPage empty: %v", err)
	}
	if result.Page != 1 || result.Total != 0 {
		t.Fatalf("空结果 page=%d total=%d，期望 1/0", result.Page, result.Total)
	}
}

func TestSessionRiskAndGapCountsFrozenAtAsOf(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000c6"
	bootstrapOrg(ctx, t, store, orgID, "org-page-risk-snapshot", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-risk-snapshot", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointOnline,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}

	base := time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)
	asOf := base.Add(time.Hour)
	from := base.Add(-time.Hour)

	s1Start, s1Last := base.Add(-30*time.Minute), base
	s1ID := seedSessionRow(t, store, orgID, endpoint.ID, "frozen-s1", "501", "claude-code", "inst-f1", "active", s1Start, &s1Last)
	s2Start, s2Last := base.Add(30*time.Minute), base.Add(2*time.Hour)
	s2ID := seedSessionRow(t, store, orgID, endpoint.ID, "frozen-s2", "501", "claude-code", "inst-f2", "active", s2Start, &s2Last)

	// s1 has one in-snapshot risk decision and gap, plus later ones that must be
	// ignored by the snapshot.
	seedSessionEventRow(t, store, orgID, endpoint.ID, s1ID, "evt-f1-in", "PreToolUse", "", base)
	seedPolicyDecision(t, store, orgID, "evt-f1-in", "denied", base)
	seedSessionEventRow(t, store, orgID, endpoint.ID, s1ID, "evt-f1-gap-in", "AxivowCoverageGap", "", base)
	seedSessionEventRow(t, store, orgID, endpoint.ID, s1ID, "evt-f1-late", "PreToolUse", "", base.Add(2*time.Hour))
	seedPolicyDecision(t, store, orgID, "evt-f1-late", "denied", base.Add(2*time.Hour))
	seedSessionEventRow(t, store, orgID, endpoint.ID, s1ID, "evt-f1-gap-late", "AxivowCoverageGap", "", base.Add(2*time.Hour))

	// s2 only has risk/gap evidence after as_of; it must not be counted or
	// selected by the snapshot risk filters.
	seedSessionEventRow(t, store, orgID, endpoint.ID, s2ID, "evt-f2-late", "PreToolUse", "", base.Add(2*time.Hour))
	seedPolicyDecision(t, store, orgID, "evt-f2-late", "denied", base.Add(2*time.Hour))
	seedSessionEventRow(t, store, orgID, endpoint.ID, s2ID, "evt-f2-gap-late", "AxivowCoverageGap", "", base.Add(2*time.Hour))

	page, err := store.ListSessionPage(ctx, orgID, runtime.SessionPageQuery{
		Page: 1, PageSize: 20, AsOf: asOf, From: from, To: asOf,
	})
	if err != nil {
		t.Fatalf("ListSessionPage: %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("total = %d，期望 2", page.Total)
	}
	byNative := map[string]runtime.SessionPageItem{}
	for _, item := range page.Items {
		byNative[item.NativeSessionID] = item
	}
	if got := byNative["frozen-s1"]; got.RiskCount != 1 || got.BlockedCount != 1 || got.CoverageGapCount != 1 {
		t.Fatalf("s1 risk=%d blocked=%d gaps=%d，期望 1/1/1",
			got.RiskCount, got.BlockedCount, got.CoverageGapCount)
	}
	if got := byNative["frozen-s2"]; got.RiskCount != 0 || got.CoverageGapCount != 0 {
		t.Fatalf("s2 只应有 as_of 之后的证据，risk=%d gaps=%d", got.RiskCount, got.CoverageGapCount)
	}

	riskOnly, err := store.ListSessionPage(ctx, orgID, runtime.SessionPageQuery{
		Page: 1, PageSize: 20, AsOf: asOf, From: from, To: asOf, Risk: "risk",
	})
	if err != nil {
		t.Fatalf("ListSessionPage(risk): %v", err)
	}
	if riskOnly.Total != 1 || riskOnly.Items[0].NativeSessionID != "frozen-s1" {
		t.Fatalf("risk 快照过滤 = total %d items %+v", riskOnly.Total, riskOnly.Items)
	}
	gapOnly, err := store.ListSessionPage(ctx, orgID, runtime.SessionPageQuery{
		Page: 1, PageSize: 20, AsOf: asOf, From: from, To: asOf, Risk: "gap",
	})
	if err != nil {
		t.Fatalf("ListSessionPage(gap): %v", err)
	}
	if gapOnly.Total != 1 || gapOnly.Items[0].NativeSessionID != "frozen-s1" {
		t.Fatalf("gap 快照过滤 = total %d items %+v", gapOnly.Total, gapOnly.Items)
	}
	summary, err := store.SummarizeSessions(ctx, orgID, runtime.SessionSummaryQuery{
		AsOf: asOf, From: from, To: asOf,
	})
	if err != nil {
		t.Fatalf("SummarizeSessions: %v", err)
	}
	if summary.ApproxTotal != 2 || summary.ApproxRisky != 1 || summary.ApproxCoverageGaps != 1 {
		t.Fatalf("summary 快照计数 = %+v，期望 total=2 risky=1 gaps=1", summary)
	}
}
func TestSessionCountsAndSummary(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000c4"
	bootstrapOrg(ctx, t, store, orgID, "org-page-counts", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-counts", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointOnline,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}

	base := time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)
	riskyStarted := base.Add(-30 * time.Minute)
	riskyLast := base
	riskyID := seedSessionRow(t, store, orgID, endpoint.ID, "count-risky", "501", "claude-code", "inst-r", "active", riskyStarted, &riskyLast)

	quietStarted := base.Add(-2 * time.Hour)
	quietLast := quietStarted.Add(time.Minute)
	seedSessionRow(t, store, orgID, endpoint.ID, "count-quiet", "501", "claude-code", "inst-q", "ended", quietStarted, &quietLast)

	seedSessionEventRow(t, store, orgID, endpoint.ID, riskyID, "evt-risk", "PreToolUse", "", riskyLast)
	seedPolicyDecision(t, store, orgID, "evt-risk", "denied", riskyLast)
	seedPolicyDecision(t, store, orgID, "evt-risk", "would_block", riskyLast)
	seedPolicyDecision(t, store, orgID, "evt-risk", "allow", riskyLast)
	seedSessionEventRow(t, store, orgID, endpoint.ID, riskyID, "evt-gap", "AxivowCoverageGap", "", riskyLast)

	asOf := base.Add(time.Hour)
	from := base.Add(-3 * time.Hour)
	page, err := store.ListSessionPage(ctx, orgID, runtime.SessionPageQuery{
		Page: 1, PageSize: 20, AsOf: asOf, From: from, To: asOf,
	})
	if err != nil {
		t.Fatalf("ListSessionPage: %v", err)
	}
	if page.Total != 2 {
		t.Fatalf("total = %d，期望 2", page.Total)
	}
	var risky *runtime.SessionPageItem
	for i := range page.Items {
		if page.Items[i].NativeSessionID == "count-risky" {
			risky = &page.Items[i]
		}
	}
	if risky == nil {
		t.Fatalf("未找到 count-risky: %+v", page.Items)
	}
	if risky.RiskCount != 2 || risky.BlockedCount != 1 || risky.CoverageGapCount != 1 {
		t.Fatalf("risk=%d blocked=%d gaps=%d，期望 2/1/1",
			risky.RiskCount, risky.BlockedCount, risky.CoverageGapCount)
	}
	if risky.ProfileID != "" {
		// Profile projection happens in the transport layer; storage must not
		// invent it.
		t.Fatalf("storage 不应填充 profile_id: %q", risky.ProfileID)
	}

	summary, err := store.SummarizeSessions(ctx, orgID, runtime.SessionSummaryQuery{
		AsOf: asOf, From: from, To: asOf,
	})
	if err != nil {
		t.Fatalf("SummarizeSessions: %v", err)
	}
	if summary.ApproxTotal != 2 || summary.ApproxActive != 1 || summary.ApproxEnded != 1 ||
		summary.ApproxRisky != 1 || summary.ApproxCoverageGaps != 1 {
		t.Fatalf("summary = %+v", summary)
	}
	if len(summary.EndpointCounts) != 1 {
		t.Fatalf("endpoint_counts = %+v，期望 1 个终端", summary.EndpointCounts)
	}
	if got := summary.EndpointCounts[0]; got.EndpointID != endpoint.ID ||
		got.ApproxTotal != 2 || got.ApproxActive != 1 || got.ApproxEnded != 1 ||
		got.ApproxRisky != 1 || got.ApproxCoverageGaps != 1 {
		t.Fatalf("终端会话分组 = %+v", got)
	}
	if summary.OnlineEndpoints != 1 || summary.TotalEndpoints != 1 {
		t.Fatalf("endpoint counts = %d/%d，期望 1/1", summary.OnlineEndpoints, summary.TotalEndpoints)
	}
	if summary.CountPrecision != runtime.SessionCountPrecisionExact {
		t.Fatalf("count_precision = %q", summary.CountPrecision)
	}

	riskyOnly, err := store.SummarizeSessions(ctx, orgID, runtime.SessionSummaryQuery{
		AsOf: asOf, From: from, To: asOf, Risk: "risk",
	})
	if err != nil {
		t.Fatalf("SummarizeSessions(risk): %v", err)
	}
	if riskyOnly.ApproxTotal != 1 || riskyOnly.ApproxRisky != 1 {
		t.Fatalf("risk 过滤摘要 = %+v，期望 1 个风险会话", riskyOnly)
	}
	gapOnly, err := store.SummarizeSessions(ctx, orgID, runtime.SessionSummaryQuery{
		AsOf: asOf, From: from, To: asOf, Risk: "gap",
	})
	if err != nil {
		t.Fatalf("SummarizeSessions(gap): %v", err)
	}
	if gapOnly.ApproxTotal != 1 || gapOnly.ApproxCoverageGaps != 1 {
		t.Fatalf("gap 过滤摘要 = %+v，期望 1 个覆盖缺口会话", gapOnly)
	}

	count, err := store.CountNewSessions(ctx, orgID, runtime.NewSessionQuery{
		Since: base.Add(-45 * time.Minute), Until: base.Add(time.Hour), AgentProduct: "claude-code",
	})
	if err != nil {
		t.Fatalf("CountNewSessions: %v", err)
	}
	if count != 1 {
		t.Fatalf("新会话数 = %d，期望 1", count)
	}
	// Strictly greater than since: a session started exactly at since is not new.
	count, err = store.CountNewSessions(ctx, orgID, runtime.NewSessionQuery{
		Since: riskyStarted, Until: base.Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("CountNewSessions boundary: %v", err)
	}
	if count != 0 {
		t.Fatalf("边界新会话数 = %d，期望 0", count)
	}
}
