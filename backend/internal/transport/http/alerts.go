package httptransport

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// canReadJudgments reports whether the caller may see AI judgment summaries
// attached to alerts. Reading alerts does not imply reading judgment
// conclusions, so callers without runtime:judgment_read get alerts with the
// judgment field stripped.
func canReadJudgments(p principal) bool {
	return identity.HasPermission(p.User.Role, identity.PermRuntimeJudgmentRead)
}

// handleListAlerts returns the organization-scoped alert list ordered by
// last_seen (newest first). It deliberately exposes evidence references only,
// never raw event bodies.
func (s *server) handleListAlerts(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	query := r.URL.Query()
	filter := runtime.AlertFilter{
		Status:       runtime.AlertStatus(query.Get("status")),
		Severity:     query.Get("severity"),
		EndpointID:   query.Get("endpoint_id"),
		SessionID:    query.Get("session_id"),
		ProtectionID: query.Get("protection_id"),
		Limit:        parseLimit(r),
		Offset:       parseOffset(r),
	}
	if filter.Status != "" && !runtime.ValidAlertStatus(filter.Status) {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "告警状态无效")
		return
	}
	page, err := s.runtime.ListAlerts(r.Context(), p.User.OrganizationID, filter)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询告警失败")
		return
	}
	if page.Items == nil {
		page.Items = []runtime.Alert{}
	}
	canRead := canReadJudgments(p)
	if !canRead {
		for i := range page.Items {
			page.Items[i].Judgment = nil
		}
	}
	for i := range page.Items {
		page.Items[i].DetectionSource = alertDetectionSource(page.Items[i], canRead)
	}
	writeJSON(w, http.StatusOK, page)
}

// alertDetectionSource reports which detection layer produced this alert.
// Rule hits are always available; AI is only reported when the caller may read
// the judgment summary and the model actually returned a risk verdict.
func alertDetectionSource(alert runtime.Alert, canReadJudgment bool) string {
	ruleHit := strings.TrimSpace(alert.RuleID) != ""
	aiHit := canReadJudgment && alert.Judgment != nil &&
		alert.Judgment.Status == "succeeded" &&
		(alert.Judgment.Verdict == "malicious" || alert.Judgment.Verdict == "suspicious")
	switch {
	case ruleHit && aiHit:
		return "rule+ai"
	case ruleHit:
		return "rule"
	case aiHit:
		return "ai"
	default:
		return "unknown"
	}
}

type alertTriageRequest struct {
	Status     runtime.AlertStatus `json:"status"`
	AssigneeID *string             `json:"assignee_id"`
	Comment    *string             `json:"comment"`
}

func (s *server) handleTriageAlert(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req alertTriageRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if !runtime.ValidAlertStatus(req.Status) {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "处置状态无效")
		return
	}
	if req.Comment != nil && len(*req.Comment) > 4000 {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "处理说明过长")
		return
	}
	if req.AssigneeID != nil && strings.TrimSpace(*req.AssigneeID) != "" && len(*req.AssigneeID) > 64 {
		writeError(w, r, http.StatusBadRequest, "invalid_assignee", "请选择有效的负责人")
		return
	}
	alert, err := s.runtime.TriageAlert(r.Context(), p.User.OrganizationID, r.PathValue("alertID"), runtime.AlertTriage{
		Status:     req.Status,
		AssigneeID: req.AssigneeID,
		Comment:    req.Comment,
	})
	if err != nil {
		switch {
		case errors.Is(err, runtime.ErrInvalidAlertPatch):
			writeError(w, r, http.StatusBadRequest, "invalid_assignee", "所选负责人不可用")
		case errors.Is(err, runtime.ErrAlertConflict):
			writeError(w, r, http.StatusConflict, "conflict", "同一去重键已有活动告警")
		case errors.Is(err, runtime.ErrNotFound):
			writeError(w, r, http.StatusNotFound, "not_found", "告警不存在")
		default:
			writeError(w, r, http.StatusInternalServerError, "internal_error", "更新告警失败")
		}
		return
	}
	canRead := canReadJudgments(p)
	if !canRead {
		alert.Judgment = nil
	}
	alert.DetectionSource = alertDetectionSource(alert, canRead)
	s.recordAudit(r, "runtime.alert.triage", "runtime_alert", alert.ID, "success", map[string]any{
		"status":   alert.Status,
		"severity": alert.Severity,
		"rule_id":  alert.RuleID,
	})
	writeJSON(w, http.StatusOK, alert)
}

// parseOffset parses a non-negative offset; invalid values fall back to 0.
func parseOffset(r *http.Request) int {
	raw := r.URL.Query().Get("offset")
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0
	}
	return n
}
