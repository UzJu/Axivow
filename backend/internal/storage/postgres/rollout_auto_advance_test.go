package postgres

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
)

// seedAutoAdvanceRollout 创建一个 2 波 50/50 的 active 计划；startedAt 非空
// 时直接回写 started_at，模拟已经 Start 的计划。endpoints 按顺序交替分波。
func seedAutoAdvanceRollout(t *testing.T, store *Store, ctx context.Context, orgID string,
	endpoints []string, auto bool, startedAt *time.Time, windowStart, windowEnd *time.Time) inventory.AgentRollout {
	t.Helper()
	var drafts []inventory.RolloutTargetDraft
	for i, endpointID := range endpoints {
		drafts = append(drafts, inventory.RolloutTargetDraft{
			WaveSeq: i%2 + 1, EndpointID: endpointID, OS: "darwin", Arch: "arm64", FromVersion: "0.4.6",
		})
	}
	created, err := store.CreateRollout(ctx, orgID, inventory.AgentRollout{
		TargetVersion:    "0.5.0",
		RollbackVersion:  "0.4.6",
		Status:           inventory.RolloutActive,
		Scope:            inventory.RolloutScope{Type: "group", GroupIDs: []string{"group-1"}},
		FailureThreshold: 0.1,
		AutoAdvance:      auto,
		WindowStart:      windowStart,
		WindowEnd:        windowEnd,
	}, []inventory.RolloutWave{
		{Seq: 1, Percent: 50, Status: inventory.WavePending},
		{Seq: 2, Percent: 50, Status: inventory.WavePending},
	}, drafts)
	if err != nil {
		t.Fatalf("CreateRollout: %v", err)
	}
	if startedAt != nil {
		if _, err := store.pool.Exec(ctx,
			`UPDATE agent_rollouts SET started_at = $2 WHERE id::text = $1`, created.ID, *startedAt); err != nil {
			t.Fatalf("回写 started_at: %v", err)
		}
	}
	return created
}

func rolloutWaveBySeq(t *testing.T, store *Store, ctx context.Context, orgID, rolloutID string, seq int) inventory.RolloutWave {
	t.Helper()
	waves, err := store.ListRolloutWaves(ctx, orgID, rolloutID)
	if err != nil {
		t.Fatalf("ListRolloutWaves: %v", err)
	}
	for _, wave := range waves {
		if wave.Seq == seq {
			return wave
		}
	}
	t.Fatalf("找不到波次 %d", seq)
	return inventory.RolloutWave{}
}

func TestRolloutAutoAdvanceCandidates(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	now := time.Now().UTC()
	started := now.Add(-time.Hour)
	future := now.Add(time.Hour)

	host := func(name string) string {
		return seedRolloutEndpoint(t, store, ctx, orgID, name, "darwin", "arm64", "0.4.6")
	}

	included := seedAutoAdvanceRollout(t, store, ctx, orgID, []string{host("host-inc")}, true, &started, nil, nil)
	seedAutoAdvanceRollout(t, store, ctx, orgID, []string{host("host-manual")}, false, &started, nil, nil)
	unstarted := seedAutoAdvanceRollout(t, store, ctx, orgID, []string{host("host-unstarted")}, true, nil, nil, nil)
	seedAutoAdvanceRollout(t, store, ctx, orgID, []string{host("host-future")}, true, &started, &future, nil)
	paused := seedAutoAdvanceRollout(t, store, ctx, orgID, []string{host("host-paused")}, true, &started, nil, nil)
	if _, err := store.pool.Exec(ctx,
		`UPDATE agent_rollouts SET status = 'paused' WHERE id::text = $1`, paused.ID); err != nil {
		t.Fatalf("置 paused: %v", err)
	}

	candidates, err := store.ListAutoAdvanceRollouts(ctx, now, 200)
	if err != nil {
		t.Fatalf("ListAutoAdvanceRollouts: %v", err)
	}
	// 未 start 的自动计划同样进入候选，由 Service.AutoAdvance 在窗口开始后自动启动。
	want := map[string]bool{included.ID: true, unstarted.ID: true}
	if len(candidates) != len(want) {
		t.Fatalf("候选 = %+v，期望 %s 与 %s", candidates, included.ID, unstarted.ID)
	}
	for _, c := range candidates {
		if !want[c.RolloutID] || c.OrgID != orgID {
			t.Fatalf("意外候选 = %+v", c)
		}
	}

	limited, err := store.ListAutoAdvanceRollouts(ctx, now, 1)
	if err != nil {
		t.Fatalf("ListAutoAdvanceRollouts(limit=1): %v", err)
	}
	if len(limited) != 1 {
		t.Fatalf("limit 未生效: %+v", limited)
	}
}

func TestRolloutTargetCounts(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	started := time.Now().Add(-time.Hour)
	var endpoints []string
	for i := 0; i < 7; i++ {
		endpoints = append(endpoints, seedRolloutEndpoint(t, store, ctx, orgID,
			"host-count-"+string(rune('a'+i)), "darwin", "arm64", "0.4.6"))
	}
	created := seedAutoAdvanceRollout(t, store, ctx, orgID, endpoints, true, &started, nil, nil)
	targets, _, err := store.ListRolloutTargets(ctx, orgID, created.ID, inventory.RolloutTargetFilter{Limit: 20})
	if err != nil {
		t.Fatalf("ListRolloutTargets: %v", err)
	}
	statuses := []inventory.RolloutTargetStatus{
		inventory.RolloutTargetFailed,
		inventory.RolloutTargetVerified,
		inventory.RolloutTargetRolledBack,
		inventory.RolloutTargetSkipped,
		inventory.RolloutTargetRestarted,
		inventory.RolloutTargetOffered,
		inventory.RolloutTargetPending,
	}
	for i, target := range targets {
		if _, err := store.pool.Exec(ctx,
			`UPDATE agent_rollout_targets SET status = $2 WHERE id::text = $1`,
			target.ID, string(statuses[i])); err != nil {
			t.Fatalf("回写 target 状态: %v", err)
		}
	}

	failed, finished, err := store.RolloutTargetCounts(ctx, orgID, created.ID)
	if err != nil {
		t.Fatalf("RolloutTargetCounts: %v", err)
	}
	if failed != 1 || finished != 4 {
		t.Fatalf("failed=%d finished=%d，期望 1/4（restarted 不计入分母）", failed, finished)
	}

	// 跨组织调用不得读到其他组织的计划。
	failedOther, finishedOther, err := store.RolloutTargetCounts(ctx, "00000000-0000-4000-8000-0000000000ff", created.ID)
	if err != nil {
		t.Fatalf("RolloutTargetCounts(其他组织): %v", err)
	}
	if failedOther != 0 || finishedOther != 0 {
		t.Fatalf("跨组织读取泄漏: failed=%d finished=%d", failedOther, finishedOther)
	}
}

func TestRolloutAutoAdvanceConcurrentPromoteOnce(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	started := time.Now().Add(-time.Hour)
	ep1 := seedRolloutEndpoint(t, store, ctx, orgID, "host-concurrent-1", "darwin", "arm64", "0.4.6")
	ep2 := seedRolloutEndpoint(t, store, ctx, orgID, "host-concurrent-2", "darwin", "arm64", "0.4.6")
	created := seedAutoAdvanceRollout(t, store, ctx, orgID, []string{ep1, ep2}, true, &started, nil, nil)

	// 第一波已激活且 target 已全部 verified（updated_at 早于停留间隔）。
	wave1 := rolloutWaveBySeq(t, store, ctx, orgID, created.ID, 1)
	if _, err := store.pool.Exec(ctx,
		`UPDATE agent_rollout_waves SET status = 'active', started_at = now() WHERE id::text = $1`, wave1.ID); err != nil {
		t.Fatalf("激活第一波: %v", err)
	}
	if _, err := store.pool.Exec(ctx,
		`UPDATE agent_rollout_targets SET status = 'verified', updated_at = now() - interval '10 minutes'
		 WHERE rollout_id::text = $1 AND wave_id::text = $2`, created.ID, wave1.ID); err != nil {
		t.Fatalf("回写第一波终态: %v", err)
	}

	svc := rollout.NewService(store, nil)
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		results []rollout.AutoAdvanceResult
		errs    []error
	)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := svc.AutoAdvance(ctx, orgID, created.ID)
			mu.Lock()
			results = append(results, res)
			errs = append(errs, err)
			mu.Unlock()
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatalf("并发 AutoAdvance 返回错误: %v", err)
		}
	}
	advanced := 0
	for _, res := range results {
		if res.Advanced {
			advanced++
			if res.PromotedWave != 2 {
				t.Fatalf("推进波次 = %d，期望 2", res.PromotedWave)
			}
		}
		if res.Paused {
			t.Fatalf("并发竞争不得报告暂停: %+v", res)
		}
	}
	if advanced != 1 {
		t.Fatalf("并发执行应只有一个成功推进，得到 %d", advanced)
	}

	// 重复扫描不再次推进、不产生第二个 active 波次。
	res, err := svc.AutoAdvance(ctx, orgID, created.ID)
	if err != nil {
		t.Fatalf("重复 AutoAdvance: %v", err)
	}
	if res.Advanced || res.Paused || res.Completed {
		t.Fatalf("重复扫描应为 no-op: %+v", res)
	}
	waves, err := store.ListRolloutWaves(ctx, orgID, created.ID)
	if err != nil {
		t.Fatalf("ListRolloutWaves: %v", err)
	}
	active := 0
	for _, wave := range waves {
		if wave.Status == inventory.WaveActive {
			active++
			if wave.Seq != 2 {
				t.Fatalf("active 波次 = %d，期望 2", wave.Seq)
			}
		}
	}
	if active != 1 {
		t.Fatalf("active 波次数量 = %d，期望 1", active)
	}

	// 重复物化不给同一端点插入第二个 action。
	if _, err := svc.MaterializeWave(ctx, orgID, created.ID); err != nil {
		t.Fatalf("MaterializeWave: %v", err)
	}
	if _, err := svc.MaterializeWave(ctx, orgID, created.ID); err != nil {
		t.Fatalf("重复 MaterializeWave: %v", err)
	}
	var actions int
	if err := store.pool.QueryRow(ctx, `
SELECT count(*) FROM control_actions
WHERE organization_id = $1 AND idempotency_key LIKE 'upgrade-rollout-' || $2 || '-%'`,
		orgID, created.ID).Scan(&actions); err != nil {
		t.Fatalf("统计 action: %v", err)
	}
	if actions != 1 {
		t.Fatalf("第二波只有 1 个 target，action 数 = %d，期望 1", actions)
	}
}

func TestRolloutAutoAdvanceWindowElapsedPausesOnce(t *testing.T) {
	store, ctx, orgID := agentRolloutTestSetup(t)
	end := time.Now().UTC().Add(-time.Minute)
	start := end.Add(-time.Hour)
	started := start
	ep1 := seedRolloutEndpoint(t, store, ctx, orgID, "host-window-1", "darwin", "arm64", "0.4.6")
	ep2 := seedRolloutEndpoint(t, store, ctx, orgID, "host-window-2", "darwin", "arm64", "0.4.6")
	created := seedAutoAdvanceRollout(t, store, ctx, orgID, []string{ep1, ep2}, true, &started, &start, &end)
	wave1 := rolloutWaveBySeq(t, store, ctx, orgID, created.ID, 1)
	if _, err := store.pool.Exec(ctx,
		`UPDATE agent_rollout_waves SET status = 'active', started_at = now() WHERE id::text = $1`, wave1.ID); err != nil {
		t.Fatalf("激活第一波: %v", err)
	}

	svc := rollout.NewService(store, nil)
	res, err := svc.AutoAdvance(ctx, orgID, created.ID)
	if err != nil {
		t.Fatalf("AutoAdvance: %v", err)
	}
	if !res.Paused || res.PauseReason != rollout.PauseReasonWindowElapsed {
		t.Fatalf("结果 = %+v", res)
	}

	// 第二次调用只返回 no-op，不重复暂停。
	again, err := svc.AutoAdvance(ctx, orgID, created.ID)
	if err != nil {
		t.Fatalf("重复 AutoAdvance: %v", err)
	}
	if again.Paused || again.Advanced || again.Completed {
		t.Fatalf("重复调用应为 no-op: %+v", again)
	}

	rolloutRow, err := store.GetRollout(ctx, orgID, created.ID)
	if err != nil {
		t.Fatalf("GetRollout: %v", err)
	}
	if rolloutRow.Status != inventory.RolloutPaused || rolloutRow.PauseReason != rollout.PauseReasonWindowElapsed {
		t.Fatalf("计划未按 window_elapsed 暂停: %+v", rolloutRow)
	}
	waves, err := store.ListRolloutWaves(ctx, orgID, created.ID)
	if err != nil {
		t.Fatalf("ListRolloutWaves: %v", err)
	}
	if len(waves) == 0 || waves[0].Status != inventory.WavePaused {
		t.Fatalf("active 波次未同时置 paused: %+v", waves)
	}
}
