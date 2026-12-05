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
