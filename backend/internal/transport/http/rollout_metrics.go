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
		fmt.Fprintf(&b, "agent_rollout_rollouts{status=%q} %d\n", st, snap.Rollouts[st])
	}
	b.WriteString("# TYPE agent_rollout_targets gauge\n")
	for _, st := range rollout.AllTargetStatuses {
		fmt.Fprintf(&b, "agent_rollout_targets{status=%q} %d\n", st, snap.Targets[st])
	}
	b.WriteString("# TYPE agent_rollout_waves gauge\n")
	for _, st := range rollout.AllWaveStatuses {
		fmt.Fprintf(&b, "agent_rollout_waves{status=%q} %d\n", st, snap.Waves[st])
	}
	b.WriteString("# TYPE agent_rollout_paused gauge\n")
	reasons := make([]string, 0, len(snap.Pauses))
	for reason := range snap.Pauses {
		reasons = append(reasons, reason)
	}
	sort.Strings(reasons) // 输出稳定，避免面板频繁抖动
	for _, reason := range reasons {
		fmt.Fprintf(&b, "agent_rollout_paused{reason=%q} %d\n", reason, snap.Pauses[reason])
	}
	b.WriteString("# TYPE agent_rollout_upgrade_seconds gauge\n")
	fmt.Fprintf(&b, "agent_rollout_upgrade_seconds{quantile=\"0.5\"} %g\n", snap.Upgrade.P50Seconds)
	fmt.Fprintf(&b, "agent_rollout_upgrade_seconds{quantile=\"0.95\"} %g\n", snap.Upgrade.P95Seconds)
	fmt.Fprintf(&b, "agent_rollout_upgrade_seconds_max %g\n", snap.Upgrade.MaxSeconds)
	fmt.Fprintf(&b, "agent_rollout_upgrade_verified_total %d\n", snap.Upgrade.Count)
	_, _ = w.Write([]byte(b.String()))
}
