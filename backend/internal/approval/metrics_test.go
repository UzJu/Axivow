package approval

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeMetricsStore struct {
	Store
	aggregate MetricsAggregate
	err       error
	gotOrgID  string
	gotQuery  MetricsQuery
	calls     int
}

func (f *fakeMetricsStore) ApprovalMetrics(_ context.Context, orgID string, query MetricsQuery) (MetricsAggregate, error) {
	f.calls++
	f.gotOrgID = orgID
	f.gotQuery = query
	return f.aggregate, f.err
}

func TestBuildMetricsReportComputesTotalsAndGroupRatios(t *testing.T) {
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	oldest := now.Add(-2 * time.Hour)
	p50, p95 := 150.0, 400.0
	groupP50, groupP95 := 100.0, 400.0
	otherP50, otherP95 := 200.0, 300.0
	report := BuildMetricsReport(now.Add(-24*time.Hour), now, MetricsAggregate{
		Overall: MetricsRoleAggregate{
			Pending: 1, OldestPendingAt: &oldest,
			Approved: 3, Denied: 4, Revoked: 1, Expired: 0,
			LatencySamples: 8, LatencyP50Seconds: &p50, LatencyP95Seconds: &p95,
		},
		Groups: []MetricsRoleAggregate{
			{
				ApproverRole: "security_admin", Pending: 1, OldestPendingAt: &oldest,
				Approved: 2, Denied: 1, Revoked: 1,
				LatencySamples: 4, LatencyP50Seconds: &groupP50, LatencyP95Seconds: &groupP95,
			},
			{
				ApproverRole: "", Approved: 1, Denied: 3,
				LatencySamples: 4, LatencyP50Seconds: &otherP50, LatencyP95Seconds: &otherP95,
			},
		},
	})

	if report.Pending != 1 || report.Decided != 8 {
		t.Fatalf("pending/decided = %d/%d，期望 1/8", report.Pending, report.Decided)
	}
	if report.OldestPendingAgeSecs == nil || *report.OldestPendingAgeSecs != 7200 {
		t.Fatalf("oldest pending age = %v，期望 7200", report.OldestPendingAgeSecs)
	}
	if report.DeniedRatio == nil || *report.DeniedRatio != 0.5 {
		t.Fatalf("denied ratio = %v，期望 0.5", report.DeniedRatio)
	}
	if report.RevokedRatio == nil || *report.RevokedRatio != 0.125 {
		t.Fatalf("revoked ratio = %v，期望 0.125", report.RevokedRatio)
	}
	if report.LatencyP50Seconds == nil || *report.LatencyP50Seconds != 150 ||
		report.LatencyP95Seconds == nil || *report.LatencyP95Seconds != 400 {
		t.Fatalf("latency = %v/%v，期望 150/400", report.LatencyP50Seconds, report.LatencyP95Seconds)
	}
	if len(report.Groups) != 2 {
		t.Fatalf("groups = %d，期望 2", len(report.Groups))
	}
	if report.Groups[0].ApproverRole != "" {
		t.Fatalf("分组应按 approver_role 排序，首项 = %q", report.Groups[0].ApproverRole)
	}
	if report.Groups[0].Decided != 4 || report.Groups[0].DeniedRatio == nil || *report.Groups[0].DeniedRatio != 0.75 {
		t.Fatalf("空角色分组 = %#v", report.Groups[0])
	}
	if report.Groups[0].OldestPendingAgeSeconds != nil {
		t.Fatalf("没有 pending 的分组不应返回年龄: %v", report.Groups[0].OldestPendingAgeSeconds)
	}
	second := report.Groups[1]
	if second.Decided != 4 || second.DeniedRatio == nil || *second.DeniedRatio != 0.25 ||
		second.RevokedRatio == nil || *second.RevokedRatio != 0.25 {
		t.Fatalf("security_admin 分组 = %#v", second)
	}
	if len(report.MetricNotes) == 0 {
		t.Fatalf("响应需要说明指标口径")
	}
}

func TestBuildMetricsReportEmptyDataIsZeroNotFabricated(t *testing.T) {
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	report := BuildMetricsReport(now.Add(-time.Hour), now, MetricsAggregate{})
	if report.Pending != 0 || report.Decided != 0 || report.Groups == nil || len(report.Groups) != 0 {
		t.Fatalf("空数据报告 = %#v", report)
	}
	if report.OldestPendingAgeSecs != nil || report.DeniedRatio != nil || report.RevokedRatio != nil ||
		report.LatencyP50Seconds != nil || report.LatencyP95Seconds != nil {
		t.Fatalf("空数据不应伪造比例或延迟: %#v", report)
	}
}

func TestRequestMetricsDefaultsWindowAndPassesOrganization(t *testing.T) {
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	store := &fakeMetricsStore{aggregate: MetricsAggregate{}}
	svc := newService(store, func() time.Time { return now })

	report, err := svc.RequestMetrics(context.Background(), "org-1", time.Time{})
	if err != nil {
		t.Fatalf("RequestMetrics: %v", err)
	}
	wantSince := now.Add(-DefaultMetricsWindow)
	if !store.gotQuery.Since.Equal(wantSince) || !store.gotQuery.Now.Equal(now) {
		t.Fatalf("查询窗口 = %s/%s，期望 %s/%s", store.gotQuery.Since, store.gotQuery.Now, wantSince, now)
	}
	if store.gotOrgID != "org-1" {
		t.Fatalf("org = %q", store.gotOrgID)
	}
	if !report.Since.Equal(wantSince) {
		t.Fatalf("响应 since = %s，期望 %s", report.Since, wantSince)
	}
}

func TestRequestMetricsValidatesWindowAndCapability(t *testing.T) {
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	store := &fakeMetricsStore{}
	svc := newService(store, func() time.Time { return now })

	if _, err := svc.RequestMetrics(context.Background(), "org-1", now.Add(time.Minute)); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("未来 since err = %v，期望 ErrInvalidInput", err)
	}
	if store.calls != 0 {
		t.Fatalf("无效窗口不应查询存储")
	}
	if _, err := svc.RequestMetrics(context.Background(), "  ", time.Time{}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("空组织 err = %v，期望 ErrInvalidInput", err)
	}

	plain := newService(&fakeStore{}, func() time.Time { return now })
	if _, err := plain.RequestMetrics(context.Background(), "org-1", time.Time{}); !errors.Is(err, ErrMetricsUnavailable) {
		t.Fatalf("未实现指标 err = %v，期望 ErrMetricsUnavailable", err)
	}

	store.err = errors.New("boom")
	if _, err := svc.RequestMetrics(context.Background(), "org-1", time.Time{}); err == nil || err.Error() != "boom" {
		t.Fatalf("存储错误未透传: %v", err)
	}
}
