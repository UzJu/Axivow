package httptransport

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/rollout"
)

// handleRolloutMetrics exposes deployment-level rollout counters in the
// Prometheus text format, matching the Gateway's standard-library exporter.
// There is no organization label (single-organization deployment) and no
// session authentication; the route is meant for the metrics scraper, and
// production deployments restrict it to the operations network with a reverse
// proxy. A storage failure returns 503 instead of an all-zero body so a panel
// cannot mistake an unknown state for a healthy one.
func (s *server) handleRolloutMetrics(w http.ResponseWriter, r *http.Request) {
	snap, err := s.rollouts.MetricsSnapshot(r.Context())
	if err != nil {
		if s.logger != nil {
			s.logger.Warn("Agent 灰度指标查询失败", "error", err)
		}
		writeError(w, r, http.StatusServiceUnavailable, "metrics_unavailable", "指标暂不可用")
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	var b strings.Builder
	b.WriteString("# TYPE agent_rollout_rollouts gauge\n")
	for _, st := range rollout.AllRolloutStatuses { // 固定顺序
		fmt.Fprintf(&b, "agent_rollout_rollouts{status=\"%s\"} %d\n", escapeLabelValue(string(st)), snap.Rollouts[st])
	}
	b.WriteString("# TYPE agent_rollout_targets gauge\n")
	for _, st := range rollout.AllTargetStatuses {
		fmt.Fprintf(&b, "agent_rollout_targets{status=\"%s\"} %d\n", escapeLabelValue(string(st)), snap.Targets[st])
	}
	b.WriteString("# TYPE agent_rollout_waves gauge\n")
	for _, st := range rollout.AllWaveStatuses {
		fmt.Fprintf(&b, "agent_rollout_waves{status=\"%s\"} %d\n", escapeLabelValue(string(st)), snap.Waves[st])
	}
	b.WriteString("# TYPE agent_rollout_paused gauge\n")
	// pause_reason 是用户可控文本且本端点无认证：无论快照来自哪个
	// rolloutAPI 实现，都在渲染前收敛为有界标签，绝不直出暂停备注原文。
	pauses := rollout.BoundedPauseReasons(snap.Pauses)
	reasons := make([]string, 0, len(pauses))
	for reason := range pauses {
		reasons = append(reasons, reason)
	}
	sort.Strings(reasons) // 输出稳定，避免面板频繁抖动
	for _, reason := range reasons {
		fmt.Fprintf(&b, "agent_rollout_paused{reason=\"%s\"} %d\n", escapeLabelValue(reason), pauses[reason])
	}
	b.WriteString("# TYPE agent_rollout_upgrade_seconds gauge\n")
	fmt.Fprintf(&b, "agent_rollout_upgrade_seconds{quantile=\"0.5\"} %g\n", snap.Upgrade.P50Seconds)
	fmt.Fprintf(&b, "agent_rollout_upgrade_seconds{quantile=\"0.95\"} %g\n", snap.Upgrade.P95Seconds)
	fmt.Fprintf(&b, "agent_rollout_upgrade_seconds_max %g\n", snap.Upgrade.MaxSeconds)
	fmt.Fprintf(&b, "agent_rollout_upgrade_verified_total %d\n", snap.Upgrade.Count)
	_, _ = w.Write([]byte(b.String()))
}

// labelValueEscaper 实现 Prometheus 文本格式要求的标签值转义：反斜杠、
// 双引号和换行。所有标签值统一走 escapeLabelValue，避免后续新增标签时
// 漏转义。
var labelValueEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

func escapeLabelValue(value string) string {
	return labelValueEscaper.Replace(value)
}
