package persist

import (
	"context"
	"testing"
	"time"
)

func TestHeartbeatUpsertAndSummary(t *testing.T) {
	pool := newTestPool(t)
	ctx := context.Background()
	store := NewTraces(pool)
	store.SetOrganizationID(testOrg)
	now := time.Now().UTC().Truncate(time.Second)

	if s, err := store.HeartbeatSummary(ctx); err != nil || s.LastReportedAt != nil || s.Instances != 0 {
		t.Fatalf("空心跳汇总 = %+v, %v", s, err)
	}
	if err := store.RecordHeartbeat(ctx, Heartbeat{
		InstanceID: "gw-1", Version: "1.0.0", StartedAt: now.Add(-time.Hour), ReportedAt: now.Add(-time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	// A restart of the same instance updates the row instead of duplicating it.
	if err := store.RecordHeartbeat(ctx, Heartbeat{
		InstanceID: "gw-1", Version: "1.1.0", StartedAt: now, ReportedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordHeartbeat(ctx, Heartbeat{
		InstanceID: "gw-2", StartedAt: now.Add(-2 * time.Hour), ReportedAt: now.Add(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}

	s, err := store.HeartbeatSummary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s.Instances != 1 {
		t.Fatalf("活跃实例 = %d, want 1（gw-2 已超过 10 分钟）", s.Instances)
	}
	if s.LastReportedAt == nil || !s.LastReportedAt.Equal(now) {
		t.Fatalf("最近上报 = %v, want %v", s.LastReportedAt, now)
	}

	// Every instance stale: zero active instances, but the last report stays.
	if err := store.RecordHeartbeat(ctx, Heartbeat{
		InstanceID: "gw-1", StartedAt: now, ReportedAt: now.Add(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	s, err = store.HeartbeatSummary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if s.Instances != 0 || s.LastReportedAt == nil {
		t.Fatalf("全部过期汇总 = %+v", s)
	}
}

func TestHeartbeatRequiresOrganization(t *testing.T) {
	ctx := context.Background()
	pool := newTestPool(t)
	store := NewTraces(pool)
	if err := store.RecordHeartbeat(ctx, Heartbeat{InstanceID: "gw-1"}); err == nil {
		t.Fatal("未绑定组织时写入心跳未报错")
	}
	if _, err := store.HeartbeatSummary(ctx); err == nil {
		t.Fatal("未绑定组织时读取心跳未报错")
	}
}
