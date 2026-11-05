package approval

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// DefaultMetricsWindow 是审批指标接口未显式传 since 时的默认统计窗口。
// 指标回答两个问题：审批是否成为可用性瓶颈，以及审批是否被滥用（拒绝/
// 撤销比例）。它只返回计数、比例与延迟，不返回审批理由正文。
const DefaultMetricsWindow = 24 * time.Hour

// ErrMetricsUnavailable 表示当前 Store 未实现指标查询能力。HTTP 层应把
// 它映射为 503，而不是返回全 0 报告冒充“没有数据”。
var ErrMetricsUnavailable = errors.New("approval: metrics store unavailable")

// MetricsQuery 是一次指标查询的时间边界。Since 是决定类指标（已决定数、
// 延迟、按角色分组）的窗口起点；Now 用于计算 pending 年龄。
type MetricsQuery struct {
	Since time.Time
	Now   time.Time
}

// MetricsRoleAggregate 是存储层返回的一个 approver_role 聚合，或 Overall
// 聚合（ApproverRole 为空）。延迟分位数由 SQL 精确计算，避免用分组分位数
// 合成错误的总体分位数。
type MetricsRoleAggregate struct {
	ApproverRole string
	Pending      int
	// OldestPendingAt 是当前未过期 pending 请求中最早 created_at。
	OldestPendingAt *time.Time
	Approved        int
	Denied          int
	Revoked         int
	Expired         int
	LatencySamples  int
	// LatencyP50Seconds/LatencyP95Seconds 是 created_at -> decided_at 秒数，
	// 仅统计 decided_at 非空的请求；没有样本时为 nil。
	LatencyP50Seconds *float64
	LatencyP95Seconds *float64
}

// MetricsAggregate 是整体聚合与按角色分组的集合。Overall 的 ApproverRole
// 为空；Groups 不包含 Overall。
type MetricsAggregate struct {
	Overall MetricsRoleAggregate
	Groups  []MetricsRoleAggregate
}

// MetricsGroup 是响应中的一个 approver_role 分组。
type MetricsGroup struct {
	ApproverRole string `json:"approver_role"`
	Pending      int    `json:"pending"`
	// OldestPendingAgeSeconds 是 pending 请求中最老的 created_at 距今秒数；
	// 没有 pending 时为 null。
	OldestPendingAgeSeconds *float64 `json:"oldest_pending_age_seconds"`
	Approved                int      `json:"approved"`
	Denied                  int      `json:"denied"`
	Revoked                 int      `json:"revoked"`
	Expired                 int      `json:"expired"`
	Decided                 int      `json:"decided"`
	// DeniedRatio/RevokedRatio 的分母是 Decided；没有已决定请求时为 null。
	DeniedRatio  *float64 `json:"denied_ratio"`
	RevokedRatio *float64 `json:"revoked_ratio"`
	// 延迟单位为秒，created_at -> decided_at；没有已决定样本时为 null。
	LatencyP50Seconds *float64 `json:"latency_p50_seconds"`
	LatencyP95Seconds *float64 `json:"latency_p95_seconds"`
	LatencySamples    int      `json:"latency_samples"`
}

// MetricsReport 是 GET /api/v1/approval-requests/metrics 的响应。
type MetricsReport struct {
	Since                time.Time      `json:"since"`
	GeneratedAt          time.Time      `json:"generated_at"`
	Pending              int            `json:"pending"`
	OldestPendingAgeSecs *float64       `json:"oldest_pending_age_seconds"`
	Approved             int            `json:"approved"`
	Denied               int            `json:"denied"`
	Revoked              int            `json:"revoked"`
	Expired              int            `json:"expired"`
	Decided              int            `json:"decided"`
	DeniedRatio          *float64       `json:"denied_ratio"`
	RevokedRatio         *float64       `json:"revoked_ratio"`
	LatencyP50Seconds    *float64       `json:"latency_p50_seconds"`
	LatencyP95Seconds    *float64       `json:"latency_p95_seconds"`
	LatencySamples       int            `json:"latency_samples"`
	Groups               []MetricsGroup `json:"groups"`
	MetricNotes          []string       `json:"metric_notes"`
}

// MetricsStore 是审批指标的持久化端口。实现必须按 organization_id 隔离，
// 不能跨组织聚合。
type MetricsStore interface {
	ApprovalMetrics(ctx context.Context, orgID string, query MetricsQuery) (MetricsAggregate, error)
}

// MetricsService 是审批指标用例。NewService 返回的实例在 Store 实现
// MetricsStore 时支持该能力；HTTP 层用可选接口断言，未实现时返回 503。
type MetricsService interface {
	RequestMetrics(ctx context.Context, orgID string, since time.Time) (MetricsReport, error)
}

var metricsNotes = []string{
	"pending 为当前未过期（expires_at > now）的 pending 请求，不受 since 限制",
	"decided 仅统计 created_at 在窗口内的 approved/denied/revoked/expired 请求",
	"expired 包含已超过 expires_at 但仍未迁移状态的 pending 请求",
	"denied_ratio 与 revoked_ratio 的分母为 decided；无已决定请求时为 null",
	"latency 按 created_at -> decided_at 计算，单位为秒",
	"按请求的 approver_role 分组，空字符串表示未限定审批角色",
	"不返回审批理由正文",
}

// RequestMetrics 组装审批瓶颈指标。since 为零表示默认 24 小时；since 晚于
// 当前时间属于无效输入，避免把空窗口伪装成“没有瓶颈”。
func (s *service) RequestMetrics(ctx context.Context, orgID string, since time.Time) (MetricsReport, error) {
	orgID = strings.TrimSpace(orgID)
	if orgID == "" {
		return MetricsReport{}, fmt.Errorf("%w: 组织缺失", ErrInvalidInput)
	}
	store, ok := s.store.(MetricsStore)
	if !ok {
		return MetricsReport{}, ErrMetricsUnavailable
	}
	now := s.now().UTC()
	if since.IsZero() {
		since = now.Add(-DefaultMetricsWindow)
	} else {
		since = since.UTC()
	}
	if since.After(now) {
		return MetricsReport{}, fmt.Errorf("%w: since 不能晚于当前时间", ErrInvalidInput)
	}
	aggregate, err := store.ApprovalMetrics(ctx, orgID, MetricsQuery{Since: since, Now: now})
	if err != nil {
		return MetricsReport{}, err
	}
	return BuildMetricsReport(since, now, aggregate), nil
}

// BuildMetricsReport 把存储层聚合转换为响应。它不做任何推断：没有样本的
// 比例和分位数为 null，计数为 0，分组为空数组。
func BuildMetricsReport(since, now time.Time, aggregate MetricsAggregate) MetricsReport {
	since = since.UTC()
	now = now.UTC()
	overall := buildMetricsGroup(aggregate.Overall, now)
	report := MetricsReport{
		Since:                since,
		GeneratedAt:          now,
		Pending:              overall.Pending,
		OldestPendingAgeSecs: overall.OldestPendingAgeSeconds,
		Approved:             overall.Approved,
		Denied:               overall.Denied,
		Revoked:              overall.Revoked,
		Expired:              overall.Expired,
		Decided:              overall.Decided,
		DeniedRatio:          overall.DeniedRatio,
		RevokedRatio:         overall.RevokedRatio,
		LatencyP50Seconds:    overall.LatencyP50Seconds,
		LatencyP95Seconds:    overall.LatencyP95Seconds,
		LatencySamples:       overall.LatencySamples,
		Groups:               make([]MetricsGroup, 0, len(aggregate.Groups)),
		MetricNotes:          append([]string(nil), metricsNotes...),
	}
	for _, row := range aggregate.Groups {
		report.Groups = append(report.Groups, buildMetricsGroup(row, now))
	}
	sort.Slice(report.Groups, func(i, j int) bool {
		return report.Groups[i].ApproverRole < report.Groups[j].ApproverRole
	})
	return report
}

func buildMetricsGroup(aggregate MetricsRoleAggregate, now time.Time) MetricsGroup {
	group := MetricsGroup{
		ApproverRole: aggregate.ApproverRole,
		Pending:      aggregate.Pending,
		Approved:     aggregate.Approved,
		Denied:       aggregate.Denied,
		Revoked:      aggregate.Revoked,
		Expired:      aggregate.Expired,
		Decided:      aggregate.Approved + aggregate.Denied + aggregate.Revoked + aggregate.Expired,
	}
	if aggregate.OldestPendingAt != nil {
		age := now.Sub(aggregate.OldestPendingAt.UTC()).Seconds()
		if age < 0 {
			age = 0
		}
		group.OldestPendingAgeSeconds = &age
	}
	group.DeniedRatio = ratio(aggregate.Denied, group.Decided)
	group.RevokedRatio = ratio(aggregate.Revoked, group.Decided)
	if aggregate.LatencySamples > 0 {
		group.LatencySamples = aggregate.LatencySamples
		if aggregate.LatencyP50Seconds != nil {
			value := *aggregate.LatencyP50Seconds
			if value < 0 {
				value = 0
			}
			group.LatencyP50Seconds = &value
		}
		if aggregate.LatencyP95Seconds != nil {
			value := *aggregate.LatencyP95Seconds
			if value < 0 {
				value = 0
			}
			group.LatencyP95Seconds = &value
		}
	}
	return group
}

func ratio(numerator, denominator int) *float64 {
	if denominator <= 0 {
		return nil
	}
	value := float64(numerator) / float64(denominator)
	return &value
}
