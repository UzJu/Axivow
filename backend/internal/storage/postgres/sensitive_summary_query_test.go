package postgres

import (
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func newSummarySecondEndpoint(t *testing.T, f sensitiveFixture) (endpointID, sessionID string) {
	t.Helper()
	if err := f.store.pool.QueryRow(f.ctx,
		`INSERT INTO endpoints (organization_id, hostname, os, architecture)
		 VALUES ($1, 'host-b', 'darwin', 'arm64') RETURNING id`, f.orgID).Scan(&endpointID); err != nil {
		t.Fatalf("插入第二个 endpoint: %v", err)
	}
	if err := f.store.pool.QueryRow(f.ctx,
		`INSERT INTO agent_sessions
		   (organization_id, endpoint_id, os_user_id, agent_instance_id, agent_product, native_session_id)
		 VALUES ($1, $2, '501', 'inst-b', 'claude-code', 'sess-b') RETURNING id`,
		f.orgID, endpointID).Scan(&sessionID); err != nil {
		t.Fatalf("插入第二个 session: %v", err)
	}
	return endpointID, sessionID
}

func (f sensitiveFixture) insertGatewayEvent(t *testing.T, eventID string, observedAt time.Time, categoriesJSON string) {
	t.Helper()
	if _, err := f.store.pool.Exec(f.ctx, `
INSERT INTO runtime_events
  (organization_id, installation_id, endpoint_id, event_id, sequence, agent_product,
   surface, native_event_name, normalized_fields, source, observed_at)
VALUES ($1, 'gateway-install', NULL, $2, 1, 'gateway',
        'gateway', 'model.response', $3::jsonb, 'gateway', $4)`,
		f.orgID, eventID, categoriesJSON, observedAt); err != nil {
		t.Fatalf("插入网关事件 %s: %v", eventID, err)
	}
	projectTestDlpEvent(t, f.store, f.orgID, "gateway-install", eventID, "", "", "gateway", "model.response",
		categoriesJSON, "", observedAt)
}

func TestSummarizeSensitiveEventsGroupsEndpoints(t *testing.T) {
	f := newSensitiveFixture(t)
	base := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	endpointB, sessionB := newSummarySecondEndpoint(t, f)

	f.insert(t, "evt-a1", base.Add(3*time.Second), "claude.tool",
		`{"_axivow_dlp":{"categories":["pii.email","pii.email"]}}`)
	f.insert(t, "evt-a2", base.Add(2*time.Second), "claude.tool",
		`{"_axivow_dlp":{"categories":["pii.phone"]}}`)
	f.insertScoped(t, f.orgID, endpointB, sessionB, "evt-b1", base.Add(time.Second), "claude.prompt",
		`{"_axivow_dlp":{"categories":["pii.email"]}}`)
	f.insertGatewayEvent(t, "evt-gateway", base, `{"_axivow_dlp":{"categories":["pii.email"]}}`)

	summary, err := f.store.SummarizeSensitiveEvents(f.ctx, f.orgID, runtime.SensitiveEventFilter{})
	if err != nil {
		t.Fatalf("SummarizeSensitiveEvents: %v", err)
	}
	if summary.Total != 4 {
		t.Fatalf("Total 应为 4，得到 %d", summary.Total)
	}
	if summary.EndpointCount != 2 {
		t.Fatalf("EndpointCount 应为 2，得到 %d", summary.EndpointCount)
	}
	if summary.UnassignedCount != 1 {
		t.Fatalf("UnassignedCount 应为 1，得到 %d", summary.UnassignedCount)
	}
	if summary.EndpointLimit != 50 || summary.EndpointOffset != 0 {
		t.Fatalf("默认终端分页应为 (50,0)，得到 (%d,%d)", summary.EndpointLimit, summary.EndpointOffset)
	}
	if len(summary.Endpoints) != 2 {
		t.Fatalf("应返回 2 个终端分组，得到 %d", len(summary.Endpoints))
	}
	// 按命中数倒序：host-a 2 条，host-b 1 条。
	first := summary.Endpoints[0]
	if first.EndpointID != f.endpointID || first.Hostname != "host-a" || first.EventCount != 2 {
		t.Fatalf("第一个分组不符: %#v", first)
	}
	if len(first.AgentProducts) != 1 || first.AgentProducts[0] != "claude-code" {
		t.Fatalf("AgentProducts 不符: %#v", first.AgentProducts)
	}
	if !first.FirstSeen.Equal(base.Add(2*time.Second)) || !first.LastSeen.Equal(base.Add(3*time.Second)) {
		t.Fatalf("首末命中时间不符: first=%s last=%s", first.FirstSeen, first.LastSeen)
	}
	// 重复分类沿用列表 facets 的逐元素计数：evt-a1 贡献两次 pii.email。
	gotFirst := facetCounts(first.Categories)
	if gotFirst["pii.email"] != 2 || gotFirst["pii.phone"] != 1 {
		t.Fatalf("host-a 分类构成不符: %#v", first.Categories)
	}
	if len(summary.Endpoints[1].Categories) != 1 ||
		summary.Endpoints[1].Categories[0].Value != "pii.email" ||
		summary.Endpoints[1].Categories[0].Count != 1 {
		t.Fatalf("host-b 分类构成不符: %#v", summary.Endpoints[1].Categories)
	}
	if got := facetCounts(summary.Categories); got["pii.email"] != 4 || got["pii.phone"] != 1 {
		t.Fatalf("全局分类构成不符: %#v", summary.Categories)
	}
}

func TestSummarizeSensitiveEventsRespectsFilters(t *testing.T) {
	f := newSensitiveFixture(t)
	base := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	endpointB, sessionB := newSummarySecondEndpoint(t, f)
	f.insert(t, "evt-a1", base.Add(time.Second), "claude.tool",
		`{"_axivow_dlp":{"categories":["pii.phone"]}}`)
	f.insertScoped(t, f.orgID, endpointB, sessionB, "evt-b1", base, "claude.prompt",
		`{"_axivow_dlp":{"categories":["pii.email"]}}`)

	summary, err := f.store.SummarizeSensitiveEvents(f.ctx, f.orgID, runtime.SensitiveEventFilter{
		Category: "pii.phone",
	})
	if err != nil {
		t.Fatalf("SummarizeSensitiveEvents: %v", err)
	}
	if summary.Total != 1 || summary.EndpointCount != 1 || len(summary.Endpoints) != 1 {
		t.Fatalf("分类筛选应只剩 host-a: %#v", summary)
	}
	if summary.Endpoints[0].Hostname != "host-a" {
		t.Fatalf("分组应为 host-a: %#v", summary.Endpoints[0])
	}

	byEndpoint, err := f.store.SummarizeSensitiveEvents(f.ctx, f.orgID, runtime.SensitiveEventFilter{
		EndpointID: endpointB,
	})
	if err != nil {
		t.Fatalf("SummarizeSensitiveEvents: %v", err)
	}
	if byEndpoint.Total != 1 || byEndpoint.Endpoints[0].EndpointID != endpointB {
		t.Fatalf("终端筛选不符: %#v", byEndpoint)
	}
}

func TestSummarizeSensitiveEventsPaginatesEndpoints(t *testing.T) {
	f := newSensitiveFixture(t)
	base := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	endpointB, sessionB := newSummarySecondEndpoint(t, f)
	var endpointC, sessionC string
	if err := f.store.pool.QueryRow(f.ctx,
		`INSERT INTO endpoints (organization_id, hostname, os, architecture)
		 VALUES ($1, 'host-c', 'darwin', 'arm64') RETURNING id`, f.orgID).Scan(&endpointC); err != nil {
		t.Fatalf("插入第三个 endpoint: %v", err)
	}
	if err := f.store.pool.QueryRow(f.ctx,
		`INSERT INTO agent_sessions
		   (organization_id, endpoint_id, os_user_id, agent_instance_id, agent_product, native_session_id)
		 VALUES ($1, $2, '502', 'inst-c', 'claude-code', 'sess-c') RETURNING id`,
		f.orgID, endpointC).Scan(&sessionC); err != nil {
		t.Fatalf("插入第三个 session: %v", err)
	}

	// 命中数 host-a=3、host-b=2、host-c=1，排序应为 a、b、c。
	f.insert(t, "evt-a1", base.Add(3*time.Second), "claude.tool", `{"_axivow_dlp":{"categories":["pii.email"]}}`)
	f.insert(t, "evt-a2", base.Add(2*time.Second), "claude.tool", `{"_axivow_dlp":{"categories":["pii.email"]}}`)
	f.insert(t, "evt-a3", base.Add(time.Second), "claude.tool", `{"_axivow_dlp":{"categories":["pii.email"]}}`)
	f.insertScoped(t, f.orgID, endpointB, sessionB, "evt-b1", base.Add(2*time.Second), "claude.tool",
		`{"_axivow_dlp":{"categories":["pii.phone"]}}`)
	f.insertScoped(t, f.orgID, endpointB, sessionB, "evt-b2", base.Add(time.Second), "claude.tool",
		`{"_axivow_dlp":{"categories":["pii.phone"]}}`)
	f.insertScoped(t, f.orgID, endpointC, sessionC, "evt-c1", base, "claude.prompt",
		`{"_axivow_dlp":{"categories":["secret.api_key"]}}`)

	summary, err := f.store.SummarizeSensitiveEvents(f.ctx, f.orgID, runtime.SensitiveEventFilter{
		EndpointLimit: 1, EndpointOffset: 1,
	})
	if err != nil {
		t.Fatalf("SummarizeSensitiveEvents: %v", err)
	}
	if summary.Total != 6 {
		t.Fatalf("Total 应为 6，得到 %d", summary.Total)
	}
	// EndpointCount 是筛选范围内完整去重终端数，不受分页影响。
	if summary.EndpointCount != 3 {
		t.Fatalf("EndpointCount 应为 3，得到 %d", summary.EndpointCount)
	}
	if summary.EndpointLimit != 1 || summary.EndpointOffset != 1 {
		t.Fatalf("分页元数据不符: limit=%d offset=%d", summary.EndpointLimit, summary.EndpointOffset)
	}
	if len(summary.Endpoints) != 1 || summary.Endpoints[0].EndpointID != endpointB {
		t.Fatalf("第二页应只返回 host-b: %#v", summary.Endpoints)
	}
	if got := facetCounts(summary.Endpoints[0].Categories); len(got) != 1 || got["pii.phone"] != 2 {
		t.Fatalf("本页终端的分类构成不符: %#v", summary.Endpoints[0].Categories)
	}
	if got := facetCounts(summary.Categories); got["pii.email"] != 3 || got["pii.phone"] != 2 || got["secret.api_key"] != 1 {
		t.Fatalf("全局分类构成不受分页影响: %#v", summary.Categories)
	}

	// 超出末页：返回空页且不报错（跳过分类聚合，不构造空 uuid 数组）。
	beyond, err := f.store.SummarizeSensitiveEvents(f.ctx, f.orgID, runtime.SensitiveEventFilter{
		EndpointOffset: 10,
	})
	if err != nil {
		t.Fatalf("超出末页不应报错: %v", err)
	}
	if len(beyond.Endpoints) != 0 || beyond.EndpointCount != 3 || beyond.Total != 6 {
		t.Fatalf("超出末页应返回空终端列表: %#v", beyond)
	}
	if beyond.EndpointLimit != 50 || beyond.EndpointOffset != 10 {
		t.Fatalf("默认/回退分页不符: limit=%d offset=%d", beyond.EndpointLimit, beyond.EndpointOffset)
	}
	if len(beyond.Categories) == 0 {
		t.Fatal("全局分类构成不应因子页为空而丢失")
	}
	if beyond.Endpoints == nil {
		t.Fatal("空终端列表应为空数组而不是 nil")
	}

	// 上限 200，负 offset 归零。
	capped, err := f.store.SummarizeSensitiveEvents(f.ctx, f.orgID, runtime.SensitiveEventFilter{
		EndpointLimit: 999, EndpointOffset: -3,
	})
	if err != nil {
		t.Fatalf("SummarizeSensitiveEvents: %v", err)
	}
	if capped.EndpointLimit != 200 || capped.EndpointOffset != 0 {
		t.Fatalf("分页应封顶 200 且 offset 归零: limit=%d offset=%d", capped.EndpointLimit, capped.EndpointOffset)
	}
	if len(capped.Endpoints) != 3 {
		t.Fatalf("上限内应返回全部 3 个终端，得到 %d", len(capped.Endpoints))
	}
}

func TestSummarizeSensitiveEventsEmptyAndInvalidFilters(t *testing.T) {
	f := newSensitiveFixture(t)
	f.insert(t, "evt-a", time.Now().UTC(), "claude.tool",
		`{"_axivow_dlp":{"categories":["pii.email"]}}`)

	for name, filter := range map[string]runtime.SensitiveEventFilter{
		"no-match-category": {Category: "pii.passport"},
		"invalid-endpoint":  {EndpointID: "not-a-uuid"},
	} {
		t.Run(name, func(t *testing.T) {
			summary, err := f.store.SummarizeSensitiveEvents(f.ctx, f.orgID, filter)
			if err != nil {
				t.Fatalf("空结果不应报错: %v", err)
			}
			if summary.Total != 0 || summary.EndpointCount != 0 || len(summary.Endpoints) != 0 {
				t.Fatalf("应返回空汇总: %#v", summary)
			}
			if summary.Categories == nil || summary.Endpoints == nil {
				t.Fatal("空汇总的分类与终端切片应为空数组而不是 nil")
			}
		})
	}
}
