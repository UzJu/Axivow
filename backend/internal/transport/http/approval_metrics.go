package httptransport

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/approval"
)

// approvalMetricsProvider is implemented by approval.NewService when the
// underlying store supports metrics. Keeping it optional lets older embeddings
// keep compiling; the handler returns 503 instead of a fabricated all-zero
// report when the capability is missing.
type approvalMetricsProvider interface {
	RequestMetrics(ctx context.Context, orgID string, since time.Time) (approval.MetricsReport, error)
}

// handleApprovalMetrics returns approval bottleneck and abuse metrics for the
// authenticated organization. since defaults to the last 24 hours; the response
// never contains approval reason text.
func (s *server) handleApprovalMetrics(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	provider, ok := s.approvals.(approvalMetricsProvider)
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "approval_metrics_unavailable", "审批指标不可用")
		return
	}
	var since time.Time
	if raw := strings.TrimSpace(r.URL.Query().Get("since")); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_since", "since 需要 RFC 3339 时间")
			return
		}
		since = parsed
	}
	report, err := provider.RequestMetrics(r.Context(), p.User.OrganizationID, since)
	if err != nil {
		if errors.Is(err, approval.ErrInvalidInput) {
			writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		if s.logger != nil {
			s.logger.Error("读取审批指标失败", "error", err, "organization_id", p.User.OrganizationID)
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取审批指标失败")
		return
	}
	writeJSON(w, http.StatusOK, report)
}
