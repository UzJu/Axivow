package postgres

import (
	"context"
	"fmt"
	"sort"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// 筛选条件必须在 SQL 中于分页前生效：带 status/type 条件时每页仍满 limit
// （末页除外），跨页不丢行、不重复，next_cursor 只在非末页出现。
func TestListActionsFiltersBeforePaging(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	create := func(action runtime.Action) runtime.Action {
		t.Helper()
		created, err := store.CreateAction(ctx, orgID, action)
		if err != nil {
			t.Fatalf("CreateAction: %v", err)
		}
		return created
	}

	var wantIDs []string
	for i := 0; i < 7; i++ {
		action := create(runtime.Action{
			Type: "scan", TargetType: "endpoint", TargetID: "00000000-0000-4000-8000-00000000000a",
			Status: runtime.ActionFailed, Reason: "test", IdempotencyKey: fmt.Sprintf("match-%d", i),
		})
		wantIDs = append(wantIDs, action.ID)
	}
	// 干扰行：状态或类型不匹配，不能占用页内名额。
	create(runtime.Action{
		Type: "scan", TargetType: "endpoint", TargetID: "00000000-0000-4000-8000-00000000000a",
		Status: runtime.ActionSucceeded, Reason: "test", IdempotencyKey: "noise-status",
	})
	create(runtime.Action{
		Type: "kill_switch", TargetType: "endpoint", TargetID: "00000000-0000-4000-8000-00000000000a",
		Status: runtime.ActionFailed, Reason: "test", IdempotencyKey: "noise-type",
	})
	create(runtime.Action{
		Type: "scan", TargetType: "endpoint", TargetID: "00000000-0000-4000-8000-00000000000b",
		Status: runtime.ActionFailed, Reason: "test", IdempotencyKey: "noise-target",
	})
	sort.Strings(wantIDs)

	filter := runtime.ActionListFilter{
		Statuses: []runtime.ActionStatus{runtime.ActionFailed},
		Type:     "scan",
		TargetID: "00000000-0000-4000-8000-00000000000a",
		Limit:    3,
	}
	var got []string
	cursor := ""
	pages := 0
	for {
		filter.Cursor = cursor
		actions, next, err := store.ListActions(ctx, orgID, filter)
		if err != nil {
			t.Fatalf("ListActions: %v", err)
		}
		pages++
		for _, action := range actions {
			if action.Status != runtime.ActionFailed || action.Type != "scan" {
				t.Fatalf("第 %d 页返回不匹配的行: %+v", pages, action)
			}
			got = append(got, action.ID)
		}
		if next == "" {
			if len(actions) > 3 {
				t.Fatalf("末页条目数 = %d，超过 limit", len(actions))
			}
			break
		}
		if len(actions) != 3 {
			t.Fatalf("第 %d 页条目数 = %d，带筛选时非末页应为 3", pages, len(actions))
		}
		if pages > len(wantIDs) {
			t.Fatal("next_cursor 未终止，翻页出现循环")
		}
		cursor = next
	}
	if pages != 3 {
		t.Fatalf("页数 = %d，期望 3（7 条 / limit 3）", pages)
	}
	sort.Strings(got)
	if len(got) != len(wantIDs) {
		t.Fatalf("跨页条目数 = %d，期望 %d", len(got), len(wantIDs))
	}
	for i := range wantIDs {
		if got[i] != wantIDs[i] {
			t.Fatalf("跨页条目 = %v，期望 %v", got, wantIDs)
		}
	}

	// command_id 在当前模型中就是 action id，按单条精确匹配。
	actions, next, err := store.ListActions(ctx, orgID, runtime.ActionListFilter{
		CommandID: wantIDs[0], Limit: 10,
	})
	if err != nil {
		t.Fatalf("ListActions command_id: %v", err)
	}
	if len(actions) != 1 || actions[0].ID != wantIDs[0] || next != "" {
		t.Fatalf("command_id 过滤结果 = %+v, next=%q", actions, next)
	}
}
