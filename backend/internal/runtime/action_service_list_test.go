package runtime

import (
	"context"
	"testing"
)

// List 的过滤必须在分页前生效：带状态/类型筛选时每页仍是 limit 条，
// 翻页不丢行也不重复，next_cursor 只在非末页返回。
func TestActionServiceListAppliesFiltersBeforePaging(t *testing.T) {
	env := newActionTestEnv(map[string]string{})
	for _, id := range []string{"act-01", "act-02", "act-03", "act-04", "act-05"} {
		env.store.actions[id] = Action{
			ID: id, OrganizationID: "org-1", Type: "scan", TargetType: "endpoint",
			TargetID: "ep-1", Status: ActionFailed,
		}
	}
	// 不匹配筛选条件的行不能占用页内名额。
	env.store.actions["act-06"] = Action{
		ID: "act-06", OrganizationID: "org-1", Type: "kill_switch", TargetType: "endpoint",
		TargetID: "ep-1", Status: ActionFailed,
	}
	env.store.actions["act-07"] = Action{
		ID: "act-07", OrganizationID: "org-1", Type: "scan", TargetType: "endpoint",
		TargetID: "ep-1", Status: ActionSucceeded,
	}
	env.store.actions["act-08"] = Action{
		ID: "act-08", OrganizationID: "org-2", Type: "scan", TargetType: "endpoint",
		TargetID: "ep-1", Status: ActionFailed,
	}

	filter := ActionListFilter{Statuses: []ActionStatus{ActionFailed}, Type: "scan", Limit: 2}
	ctx := context.Background()
	var got []string
	first, next, err := env.service.List(ctx, "org-1", filter)
	if err != nil {
		t.Fatalf("List 第一页: %v", err)
	}
	if len(first) != 2 {
		t.Fatalf("第一页条目数 = %d，期望 2", len(first))
	}
	if next == "" {
		t.Fatal("非末页必须返回 next_cursor")
	}
	for _, action := range first {
		got = append(got, action.ID)
	}

	filter.Cursor = next
	second, next, err := env.service.List(ctx, "org-1", filter)
	if err != nil {
		t.Fatalf("List 第二页: %v", err)
	}
	if len(second) != 2 {
		t.Fatalf("第二页条目数 = %d，期望 2", len(second))
	}
	if next == "" {
		t.Fatal("非末页必须返回 next_cursor")
	}
	for _, action := range second {
		got = append(got, action.ID)
	}

	filter.Cursor = next
	third, next, err := env.service.List(ctx, "org-1", filter)
	if err != nil {
		t.Fatalf("List 第三页: %v", err)
	}
	if len(third) != 1 {
		t.Fatalf("末页条目数 = %d，期望 1", len(third))
	}
	if next != "" {
		t.Fatalf("末页 next_cursor = %q，期望空", next)
	}
	got = append(got, third[0].ID)

	want := []string{"act-01", "act-02", "act-03", "act-04", "act-05"}
	if len(got) != len(want) {
		t.Fatalf("跨页条目 = %v，期望 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("跨页条目 = %v，期望 %v", got, want)
		}
	}
}

// 状态别名在进入 store 前统一为规范值；command_id 在当前模型中就是 action ID。
func TestActionServiceListCanonicalizesStatusAndCommandID(t *testing.T) {
	env := newActionTestEnv(map[string]string{})
	env.store.actions["act-01"] = Action{
		ID: "act-01", OrganizationID: "org-1", Type: "scan", TargetType: "endpoint",
		TargetID: "ep-1", Status: ActionDispatched,
	}
	env.store.actions["act-02"] = Action{
		ID: "act-02", OrganizationID: "org-1", Type: "scan", TargetType: "endpoint",
		TargetID: "ep-1", Status: ActionApproved,
	}

	actions, _, err := env.service.List(context.Background(), "org-1", ActionListFilter{
		Statuses: []ActionStatus{ActionSent},
	})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(actions) != 1 || actions[0].ID != "act-01" {
		t.Fatalf("sent 别名应匹配 dispatched，得到 %+v", actions)
	}

	actions, _, err = env.service.List(context.Background(), "org-1", ActionListFilter{CommandID: "act-02"})
	if err != nil {
		t.Fatalf("List command_id: %v", err)
	}
	if len(actions) != 1 || actions[0].ID != "act-02" {
		t.Fatalf("command_id 过滤得到 %+v", actions)
	}
}
