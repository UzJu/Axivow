package postgres

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/behavior"
)

func TestBehaviorBaselinesStorage(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	var orgID, endpointID string
	if err := store.pool.QueryRow(ctx,
		`INSERT INTO organizations (name) VALUES ('org-behavior-baseline') RETURNING id`).Scan(&orgID); err != nil {
		t.Fatalf("插入组织: %v", err)
	}
	if err := store.pool.QueryRow(ctx,
		`INSERT INTO endpoints (organization_id, hostname, os, architecture)
		 VALUES ($1, 'host-behavior', 'darwin', 'arm64') RETURNING id`, orgID).Scan(&endpointID); err != nil {
		t.Fatalf("插入端点: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	normal := insertBehaviorSession(t, store, orgID, endpointID, "sess-normal", "claude-code", "native", now)
	insertBehaviorSession(t, store, orgID, endpointID, "sess-synthetic", "claude-code", "synthetic", now)
	withFinding := insertBehaviorSession(t, store, orgID, endpointID, "sess-finding", "claude-code", "native", now)
	if _, err := store.pool.Exec(ctx, `
INSERT INTO runtime_detection_findings
  (detection_id, organization_id, session_id, family, verdict, status, severity,
   confidence, risk_score, detection_name, dedup_key, first_seen, last_seen)
VALUES ('det-1', $1, $2, 'exfiltration', 'malicious', 'open', 'high', 0.9, 80,
        '凭据外传', 'dedup-1', $3, $3)`, orgID, withFinding, now); err != nil {
		t.Fatalf("插入 finding: %v", err)
	}
	for _, id := range []string{normal, withFinding} {
		if _, err := store.pool.Exec(ctx, `
INSERT INTO runtime_events
  (organization_id, installation_id, endpoint_id, session_id, event_id, sequence,
   agent_product, surface, native_event_name, normalized_fields, observed_at)
VALUES ($1, 'inst-1', $2, $3, $4, 1, 'claude-code', 'hook', 'PreToolUse',
        '{"tool_name":"Bash"}', $5)`, orgID, endpointID, id, "evt-"+id, now); err != nil {
			t.Fatalf("插入事件: %v", err)
		}
	}

	samples, err := store.LoadRecentBehaviorSessions(ctx, now.Add(-time.Hour), 10)
	if err != nil {
		t.Fatalf("加载待聚合会话: %v", err)
	}
	if len(samples) != 1 || samples[0].SessionID != normal {
		t.Fatalf("应只返回非 synthetic 且无 finding 的会话: %+v", samples)
	}
	if len(samples[0].Events) != 1 || samples[0].Events[0].NativeEventName != "PreToolUse" {
		t.Fatalf("事件投影错误: %+v", samples[0].Events)
	}

	baseline := behavior.Update(behavior.Baseline{
		OrganizationID: orgID,
		EndpointID:     endpointID,
		AgentProduct:   "claude-code",
		Role:           "",
	}, behavior.Features{EventCount: 1, Hosts: []string{"api.example"}, ToolCounts: map[string]int{"Bash": 1}}, now)
	if err := store.UpsertBehaviorBaseline(ctx, baseline); err != nil {
		t.Fatalf("写入基线: %v", err)
	}
	got, found, err := store.GetBehaviorBaseline(ctx, orgID, endpointID, "claude-code", "")
	if err != nil || !found {
		t.Fatalf("读取基线: found=%v err=%v", found, err)
	}
	if got.Fast.SampleSessions != 1 || got.Latest == nil || got.Latest.ToolCounts["Bash"] != 1 {
		t.Fatalf("基线内容错误: %+v", got)
	}

	items, err := store.ListBehaviorBaselines(ctx, orgID, behavior.Filter{EndpointID: endpointID, AgentProduct: "claude-code"})
	if err != nil {
		t.Fatalf("列出基线: %v", err)
	}
	if len(items) != 1 || items[0].EndpointID != endpointID {
		t.Fatalf("基线列表错误: %+v", items)
	}

	if err := store.MarkBehaviorSessionsProcessed(ctx, orgID, endpointID, []string{normal}); err != nil {
		t.Fatalf("标记会话: %v", err)
	}
	samples, err = store.LoadRecentBehaviorSessions(ctx, now.Add(-time.Hour), 10)
	if err != nil {
		t.Fatalf("重新加载待聚合会话: %v", err)
	}
	if len(samples) != 0 {
		t.Fatalf("已处理会话不应重复加载: %+v", samples)
	}
}

func TestApplyBehaviorBaselineConcurrentUpdatesDoNotLoseSamples(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	var orgID, endpointID string
	if err := store.pool.QueryRow(ctx,
		`INSERT INTO organizations (name) VALUES ('org-behavior-concurrent') RETURNING id`).Scan(&orgID); err != nil {
		t.Fatalf("插入组织: %v", err)
	}
	if err := store.pool.QueryRow(ctx,
		`INSERT INTO endpoints (organization_id, hostname, os, architecture)
		 VALUES ($1, 'host-concurrent', 'darwin', 'arm64') RETURNING id`, orgID).Scan(&endpointID); err != nil {
		t.Fatalf("插入端点: %v", err)
	}
	at := time.Now().UTC()
	features := []behavior.Features{
		{EventCount: 5, Hosts: []string{"host-a.example"}, ToolCounts: map[string]int{"Read": 1}},
		{EventCount: 7, Hosts: []string{"host-b.example"}, ToolCounts: map[string]int{"Write": 1}},
	}
	start := make(chan struct{})
	errs := make(chan error, len(features))
	var wg sync.WaitGroup
	for i := range features {
		f := features[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := store.ApplyBehaviorBaseline(ctx, orgID, endpointID, "claude-code", "",
				func(prior behavior.Baseline, _ bool) (behavior.Baseline, error) {
					return behavior.Update(prior, f, at), nil
				}, nil)
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("并发更新失败: %v", err)
		}
	}
	baseline, found, err := store.GetBehaviorBaseline(ctx, orgID, endpointID, "claude-code", "")
	if err != nil || !found {
		t.Fatalf("读取基线: found=%v err=%v", found, err)
	}
	if baseline.Fast.SampleSessions != 2 || len(baseline.Fast.Samples) != 2 {
		t.Fatalf("并发更新丢失样本: sessions=%d samples=%d", baseline.Fast.SampleSessions, len(baseline.Fast.Samples))
	}
	if baseline.Fast.Hosts["host-a.example"] != 1 || baseline.Fast.Hosts["host-b.example"] != 1 {
		t.Fatalf("并发更新丢失标签: %+v", baseline.Fast.Hosts)
	}
}

func TestLoadRecentBehaviorSessionsMarksEventTruncation(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	var orgID, endpointID string
	if err := store.pool.QueryRow(ctx,
		`INSERT INTO organizations (name) VALUES ('org-behavior-truncated') RETURNING id`).Scan(&orgID); err != nil {
		t.Fatalf("插入组织: %v", err)
	}
	if err := store.pool.QueryRow(ctx,
		`INSERT INTO endpoints (organization_id, hostname, os, architecture)
		 VALUES ($1, 'host-truncated', 'darwin', 'arm64') RETURNING id`, orgID).Scan(&endpointID); err != nil {
		t.Fatalf("插入端点: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	sessionID := insertBehaviorSession(t, store, orgID, endpointID, "sess-truncated", "claude-code", "native", now)
	if _, err := store.pool.Exec(ctx, `
INSERT INTO runtime_events
  (organization_id, installation_id, endpoint_id, session_id, event_id, sequence,
   agent_product, surface, native_event_name, normalized_fields, observed_at)
SELECT $1, 'inst-trunc', $2, $3, 'evt-trunc-' || g, g, 'claude-code', 'hook',
       'PreToolUse', '{"tool_name":"Read"}'::jsonb,
       $4::timestamptz + (g * interval '1 millisecond')
FROM generate_series(1, 5001) AS g`, orgID, endpointID, sessionID, now); err != nil {
		t.Fatalf("插入截断事件: %v", err)
	}
	samples, err := store.LoadRecentBehaviorSessions(ctx, now.Add(-time.Hour), 10)
	if err != nil {
		t.Fatalf("加载待聚合会话: %v", err)
	}
	if len(samples) != 1 {
		t.Fatalf("样本数=%d want 1", len(samples))
	}
	if !samples[0].EventsTruncated {
		t.Fatal("超过单会话事件上限时必须标记 EventsTruncated")
	}
	if len(samples[0].Events) != 5000 {
		t.Fatalf("事件投影=%d want 5000", len(samples[0].Events))
	}
}

func insertBehaviorSession(t *testing.T, store *Store, orgID, endpointID, nativeID, product, source string, at time.Time) string {
	t.Helper()
	var id string
	if err := store.pool.QueryRow(context.Background(), `
INSERT INTO agent_sessions
  (organization_id, endpoint_id, os_user_id, agent_instance_id, agent_product,
   native_session_id, session_id_source, status, started_at, last_event_at)
VALUES ($1, $2, '501', 'inst-1', $3, $4, $5, 'completed', $6, $6)
RETURNING id`, orgID, endpointID, product, nativeID, source, at).Scan(&id); err != nil {
		t.Fatalf("插入会话 %s: %v", nativeID, err)
	}
	return id
}
