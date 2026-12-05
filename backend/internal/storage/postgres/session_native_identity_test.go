package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// TestListSessionPageMergesSplitNativeSessionRows 证明 Hook/Mods 拆出的历史
// 重复行在会话列表、过滤、统计和标题里按一个原生会话呈现。
func TestListSessionPageMergesSplitNativeSessionRows(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000d2"
	bootstrapOrg(ctx, t, store, orgID, "org-native-list", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-split", OS: "linux", Architecture: "arm64", Status: inventory.EndpointOnline,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}

	base := time.Date(2026, 11, 3, 3, 0, 0, 0, time.UTC)
	asOf := base.Add(time.Hour)
	from := base.Add(-time.Hour)

	// The representative row is the earliest one and carries no events; the
	// prompt, risk decision and coverage gap live on the sibling row.
	canonicalStart := base
	canonicalLast := base.Add(10 * time.Second)
	canonicalID := seedSessionRow(t, store, orgID, endpoint.ID, "split-native", "1000", "claude-code",
		"claude-hook", "active", canonicalStart, &canonicalLast)
	siblingStart := base.Add(time.Second)
	siblingLast := base.Add(2 * time.Minute)
	siblingID := seedSessionRow(t, store, orgID, endpoint.ID, "split-native", "1000", "claude-code",
		"claude-mods", "active", siblingStart, &siblingLast)

	seedSessionEventRow(t, store, orgID, endpoint.ID, siblingID, "evt-split-prompt", "UserPromptSubmit", "nihao", siblingStart)
	// 标题来自摄入时固化的 first_prompt 投影，这里按同一口径写入分片行。
	if _, err := store.pool.Exec(ctx, `
UPDATE agent_sessions SET first_prompt = 'nihao', first_prompt_at = $1 WHERE id = $2`,
		siblingStart, siblingID); err != nil {
		t.Fatalf("写入标题投影: %v", err)
	}
	seedSessionEventRow(t, store, orgID, endpoint.ID, siblingID, "evt-split-risk", "PreToolUse", "", base.Add(time.Minute))
	seedPolicyDecision(t, store, orgID, "evt-split-risk", "denied", base.Add(time.Minute))
	seedSessionEventRow(t, store, orgID, endpoint.ID, siblingID, "evt-split-gap", "AxivowCoverageGap", "", siblingLast)

	page, err := store.ListSessionPage(ctx, orgID, runtime.SessionPageQuery{
		Page: 1, PageSize: 20, AsOf: asOf, From: from, To: asOf,
	})
	if err != nil {
		t.Fatalf("ListSessionPage: %v", err)
	}
	if page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("total=%d items=%+v，期望同一原生会话只出现 1 行", page.Total, page.Items)
	}
	item := page.Items[0]
	if item.ID != canonicalID || item.NativeSessionID != "split-native" {
		t.Fatalf("代表行 = %s/%s，期望最早行 %s", item.ID, item.NativeSessionID, canonicalID)
	}
	if item.RiskCount != 1 || item.BlockedCount != 1 || item.CoverageGapCount != 1 {
		t.Fatalf("risk=%d blocked=%d gaps=%d，期望跨同会话行聚合为 1/1/1",
			item.RiskCount, item.BlockedCount, item.CoverageGapCount)
	}

	for _, risk := range []string{"risk", "gap"} {
		filtered, err := store.ListSessionPage(ctx, orgID, runtime.SessionPageQuery{
			Page: 1, PageSize: 20, AsOf: asOf, From: from, To: asOf, Risk: risk,
		})
		if err != nil {
			t.Fatalf("ListSessionPage(%s): %v", risk, err)
		}
		if filtered.Total != 1 || filtered.Items[0].ID != canonicalID {
			t.Fatalf("%s 过滤 = total %d items %+v，期望代表行 1 行", risk, filtered.Total, filtered.Items)
		}
	}

	prompt, err := store.ListSessionPage(ctx, orgID, runtime.SessionPageQuery{
		Page: 1, PageSize: 20, AsOf: asOf, From: from, To: asOf,
		Q: "nihao", AllowPromptSearch: true,
	})
	if err != nil {
		t.Fatalf("ListSessionPage(prompt search): %v", err)
	}
	if prompt.Total != 1 {
		t.Fatalf("prompt 搜索 total = %d，期望 1（命中同会话分片）", prompt.Total)
	}

	summary, err := store.SummarizeSessions(ctx, orgID, runtime.SessionSummaryQuery{
		AsOf: asOf, From: from, To: asOf,
	})
	if err != nil {
		t.Fatalf("SummarizeSessions: %v", err)
	}
	if summary.ApproxTotal != 1 || summary.ApproxActive != 1 ||
		summary.ApproxRisky != 1 || summary.ApproxCoverageGaps != 1 {
		t.Fatalf("summary = %+v，期望 total/active/risky/gaps = 1/1/1/1", summary)
	}

	newCount, err := store.CountNewSessions(ctx, orgID, runtime.NewSessionQuery{
		Since: from, Until: asOf, AgentProduct: "claude-code",
	})
	if err != nil {
		t.Fatalf("CountNewSessions: %v", err)
	}
	if newCount != 1 {
		t.Fatalf("新会话数 = %d，期望按原生会话计 1", newCount)
	}

	titles, err := store.SessionTitles(ctx, orgID, []string{canonicalID})
	if err != nil {
		t.Fatalf("SessionTitles: %v", err)
	}
	if title, ok := titles[canonicalID]; !ok || title.Text == "" {
		t.Fatalf("代表行标题 = %+v，期望借用同会话分片的首条 prompt", titles)
	}
}
