package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// S7（集成）：执行前阶段只有一个任务；乱序入口只推进既有任务；结果阶段独立。
// 需要本地测试库 axivow_test，缺失时跳过。

const judgmentDedupeTestOrg = "00000000-0000-4000-8000-0000000000c3"

func enqueueInTx(t *testing.T, store *Store, orgID string, event runtime.Event, sessionID string) {
	t.Helper()
	tx, err := store.pool.Begin(context.Background())
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if err := enqueueContinuousJudgmentJob(context.Background(), tx, orgID, event, sessionID); err != nil {
		t.Fatalf("enqueue %s: %v", event.NativeEventName, err)
	}
	if err := tx.Commit(context.Background()); err != nil {
		t.Fatalf("commit: %v", err)
	}
}

func jobRows(t *testing.T, store *Store, orgID string) []struct {
	eventID   string
	actionKey *string
	available time.Time
} {
	t.Helper()
	rows, err := store.pool.Query(context.Background(), `
SELECT event_id, action_key, available_at FROM runtime_judgment_jobs
WHERE organization_id = $1 ORDER BY created_at, event_id`, orgID)
	if err != nil {
		t.Fatalf("查询任务: %v", err)
	}
	defer rows.Close()
	var out []struct {
		eventID   string
		actionKey *string
		available time.Time
	}
	for rows.Next() {
		var row struct {
			eventID   string
			actionKey *string
			available time.Time
		}
		if err := rows.Scan(&row.eventID, &row.actionKey, &row.available); err != nil {
			t.Fatalf("scan: %v", err)
		}
		out = append(out, row)
	}
	return out
}

func TestContinuousJudgmentPrePhaseDedupe(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, judgmentDedupeTestOrg, "org-judgment-dedupe", "admin")
	sessionID := "runtime-session-1"

	pre := harnessPreEvent("e-pre", "tools/pre-execute", "run-1", "call-1", `{"tool_name":"bash"}`)
	call := harnessPreEvent("e-call", "tool/call", "run-1", "call-1", `{"tool_call_id":"call-1"}`)
	result := harnessPreEvent("e-result", "tool/result", "run-1", "call-1", `{"tool_result":"ok"}`)

	// call 先到：延迟入队。
	enqueueInTx(t, store, judgmentDedupeTestOrg, call, sessionID)
	rows := jobRows(t, store, judgmentDedupeTestOrg)
	if len(rows) != 1 || rows[0].actionKey == nil {
		t.Fatalf("call 应先产生一个带阶段键的任务: %#v", rows)
	}
	if !rows[0].available.After(time.Now()) {
		t.Fatalf("tool/call 应延迟入队: %v", rows[0].available)
	}

	// 前置事件随后到达：复用同一任务并提前调度，不新建第二份。
	enqueueInTx(t, store, judgmentDedupeTestOrg, pre, sessionID)
	rows = jobRows(t, store, judgmentDedupeTestOrg)
	if len(rows) != 1 {
		t.Fatalf("乱序前置事件不得创建第二个任务: %#v", rows)
	}
	if rows[0].available.After(time.Now()) {
		t.Fatalf("前置事件到达应提前调度同一任务: %v", rows[0].available)
	}
	if rows[0].eventID != "e-call" {
		t.Fatalf("首个任务锚点应保留: %s", rows[0].eventID)
	}

	// 结果阶段独立入队。
	enqueueInTx(t, store, judgmentDedupeTestOrg, result, sessionID)
	rows = jobRows(t, store, judgmentDedupeTestOrg)
	if len(rows) != 2 {
		t.Fatalf("结果阶段应是独立任务: %#v", rows)
	}

	// 相同事件重投递不新增任务。
	enqueueInTx(t, store, judgmentDedupeTestOrg, pre, sessionID)
	if rows = jobRows(t, store, judgmentDedupeTestOrg); len(rows) != 2 {
		t.Fatalf("重投递不得新增任务: %#v", rows)
	}
}

func TestContinuousJudgmentIdentityMissingDoesNotMerge(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, judgmentDedupeTestOrg, "org-judgment-noid", "admin")
	sessionID := "runtime-session-2"

	// 缺少 run id：不产生阶段键，回到 event id 幂等；此时不承诺去重。
	first := harnessPreEvent("e-a", "tool/call", "", "call-1", `{}`)
	second := harnessPreEvent("e-b", "tools/pre-execute", "", "call-1", `{}`)
	enqueueInTx(t, store, judgmentDedupeTestOrg, first, sessionID)
	enqueueInTx(t, store, judgmentDedupeTestOrg, second, sessionID)
	rows := jobRows(t, store, judgmentDedupeTestOrg)
	if len(rows) != 2 {
		t.Fatalf("身份缺失时应退化为 event id 幂等（两条事件两条任务）: %#v", rows)
	}
	for _, row := range rows {
		if row.actionKey != nil {
			t.Fatalf("身份缺失不得写入阶段键: %#v", row)
		}
	}
}
