package postgres

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// seedSessionEvent ingests one event that creates (or advances) a session.
func seedSessionEvent(t *testing.T, store *Store, orgID, endpointID, instanceID, nativeSessionID string, observedAt time.Time) {
	t.Helper()
	event := runtime.Event{
		InstallationID:  "inst-" + instanceID,
		EndpointID:      endpointID,
		AgentProduct:    "claude-code",
		Surface:         "cli",
		OSUserID:        "501",
		AgentInstanceID: instanceID,
		NativeSessionID: nativeSessionID,
		SessionIDSource: "native",
		EventID:         "evt-" + nativeSessionID,
		Sequence:        1,
		NativeEventName: "UserPromptSubmit",
		ObservedAt:      observedAt,
	}
	if _, err := store.IngestEvents(context.Background(), orgID, []runtime.Event{event}); err != nil {
		t.Fatalf("IngestEvents(%s): %v", nativeSessionID, err)
	}
}

func TestListSessionsRecentKeysetPagination(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000ab"
	bootstrapOrg(ctx, t, store, orgID, "org-session-page", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-page", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}

	base := time.Date(2026, 11, 3, 10, 0, 0, 0, time.UTC)
	// 实例 A：5 个会话，事件时间依次递增；实例 B：2 个干扰会话。
	for i := 0; i < 5; i++ {
		seedSessionEvent(t, store, orgID, endpoint.ID, "claude-a", fmt.Sprintf("sess-a-%d", i), base.Add(time.Duration(i)*time.Minute))
	}
	for i := 0; i < 2; i++ {
		seedSessionEvent(t, store, orgID, endpoint.ID, "claude-b", fmt.Sprintf("sess-b-%d", i), base.Add(time.Duration(i+10)*time.Minute))
	}

	filter := runtime.SessionFilter{
		EndpointID:      endpoint.ID,
		OSUserID:        "501",
		AgentProduct:    "claude-code",
		AgentInstanceID: "claude-a",
		OrderRecent:     true,
	}

	var got []string
	cursor := ""
	for page := 0; page < 3; page++ {
		sessions, next, err := store.ListSessions(ctx, orgID, cursor, 2, filter)
		if err != nil {
			t.Fatalf("page %d ListSessions: %v", page, err)
		}
		if len(sessions) == 0 {
			t.Fatalf("page %d 为空，期望仍有数据", page)
		}
		if len(sessions) > 2 {
			t.Fatalf("page %d 返回 %d 条，超过 limit", page, len(sessions))
		}
		for _, sess := range sessions {
			got = append(got, sess.NativeSessionID)
		}
		if page < 2 {
			if next == "" {
				t.Fatalf("page %d next_cursor 为空，期望还有下一页", page)
			}
			if next != sessions[len(sessions)-1].ID {
				t.Fatalf("page %d next_cursor = %q，期望最后一条 id %q", page, next, sessions[len(sessions)-1].ID)
			}
			cursor = next
		} else if next != "" {
			t.Fatalf("最后一页 next_cursor = %q，期望空", next)
		}
	}
	want := []string{"sess-a-4", "sess-a-3", "sess-a-2", "sess-a-1", "sess-a-0"}
	if len(got) != len(want) {
		t.Fatalf("分页结果 = %v，期望 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("分页结果 = %v，期望 %v", got, want)
		}
	}

	// 实例过滤隔离：实例 B 的会话不能出现在实例 A 的分页里。
	other, _, err := store.ListSessions(ctx, orgID, "", 10, runtime.SessionFilter{
		EndpointID: endpoint.ID, OSUserID: "501", AgentInstanceID: "claude-b", AgentProduct: "claude-code", OrderRecent: true,
	})
	if err != nil {
		t.Fatalf("ListSessions(claude-b): %v", err)
	}
	if len(other) != 2 || other[0].NativeSessionID != "sess-b-1" || other[1].NativeSessionID != "sess-b-0" {
		t.Fatalf("实例 B = %+v，期望 sess-b-1, sess-b-0", other)
	}
	none, _, err := store.ListSessions(ctx, orgID, "", 10, runtime.SessionFilter{
		EndpointID: endpoint.ID, OSUserID: "999", OrderRecent: true,
	})
	if err != nil {
		t.Fatalf("ListSessions(os_user_id=999): %v", err)
	}
	if len(none) != 0 {
		t.Fatalf("os_user_id 过滤结果 = %d 条，期望 0", len(none))
	}
}

func TestListSessionsRecentCursorTiesKeepAllRows(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000ac"
	bootstrapOrg(ctx, t, store, orgID, "org-session-ties", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-ties", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	// 相同 last_event_at 的会话依赖 id DESC 做二级排序，翻页不能重复或漏行。
	at := time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		seedSessionEvent(t, store, orgID, endpoint.ID, "claude-tie", fmt.Sprintf("sess-tie-%d", i), at)
	}

	filter := runtime.SessionFilter{AgentInstanceID: "claude-tie", OrderRecent: true}
	seen := map[string]bool{}
	cursor := ""
	for page := 0; page < 3; page++ {
		sessions, next, err := store.ListSessions(ctx, orgID, cursor, 2, filter)
		if err != nil {
			t.Fatalf("page %d ListSessions: %v", page, err)
		}
		for _, sess := range sessions {
			if seen[sess.ID] {
				t.Fatalf("会话 %s 在翻页中重复出现", sess.ID)
			}
			seen[sess.ID] = true
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if len(seen) != 3 {
		t.Fatalf("翻页共看到 %d 条，期望 3", len(seen))
	}
}

func TestListSessionsRecentInvalidCursor(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000ad"
	bootstrapOrg(ctx, t, store, orgID, "org-session-cursor", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-cursor", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	seedSessionEvent(t, store, orgID, endpoint.ID, "claude-c", "sess-c-0", time.Now().UTC())

	filter := runtime.SessionFilter{AgentInstanceID: "claude-c", OrderRecent: true}
	for name, cursor := range map[string]string{
		"非 UUID":  "not-a-uuid",
		"不存在的 id": "00000000-0000-4000-8000-ffffffffffff",
	} {
		if _, _, err := store.ListSessions(ctx, orgID, cursor, 2, filter); !errors.Is(err, runtime.ErrInvalidCursor) {
			t.Fatalf("%s: err = %v，期望 ErrInvalidCursor", name, err)
		}
	}
}

func TestListSessionsDefaultOrderStillUsesIDAscendingCursor(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000ae"
	bootstrapOrg(ctx, t, store, orgID, "org-session-default", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-default", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointRegistered,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	base := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		seedSessionEvent(t, store, orgID, endpoint.ID, "claude-d", fmt.Sprintf("sess-d-%d", i), base.Add(time.Duration(i)*time.Minute))
	}

	first, next, err := store.ListSessions(ctx, orgID, "", 2, runtime.SessionFilter{AgentInstanceID: "claude-d"})
	if err != nil {
		t.Fatalf("ListSessions first page: %v", err)
	}
	if len(first) != 2 || next == "" {
		t.Fatalf("first page = %d 条, next = %q，期望 2 条且有下一页", len(first), next)
	}
	if first[0].ID >= first[1].ID {
		t.Fatalf("默认排序非 id ASC: %q >= %q", first[0].ID, first[1].ID)
	}
	second, next2, err := store.ListSessions(ctx, orgID, next, 2, runtime.SessionFilter{AgentInstanceID: "claude-d"})
	if err != nil {
		t.Fatalf("ListSessions second page: %v", err)
	}
	if len(second) != 1 || next2 != "" {
		t.Fatalf("second page = %d 条, next = %q，期望 1 条且无下一页", len(second), next2)
	}
	if second[0].ID <= first[1].ID {
		t.Fatalf("第二页 id %q 未大于上一页最后 id %q", second[0].ID, first[1].ID)
	}
}
