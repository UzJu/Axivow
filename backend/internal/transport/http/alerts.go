package httptransport

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// canReadJudgments reports whether the caller may see AI judgment summaries
// attached to alerts. Reading alerts does not imply reading judgment
// conclusions, so callers without runtime:judgment_read get alerts with the
// judgment field stripped.
func canReadJudgments(p principal) bool {
	return p.hasPermission(identity.PermRuntimeJudgmentRead)
}

// handleListAlerts returns the organization-scoped alert list ordered by
// last_seen (newest first). It deliberately exposes evidence references only,
// never raw event bodies.
func (s *server) handleListAlerts(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	query := r.URL.Query()
	experimentID := strings.TrimSpace(query.Get("experiment"))
	if experimentID == "" {
		experimentID = strings.TrimSpace(query.Get("experiment_id"))
	}
	if len(experimentID) > rolloutMaxExperimentID {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "experiment 过长")
		return
	}
	arm := strings.TrimSpace(query.Get("arm"))
	if arm != "" && !detection.ValidArm(arm) {
		writeError(w, r, http.StatusBadRequest, "invalid_arm", "arm 必须是 control_no_alert、shadow、canary 或 primary")
		return
	}
	quick, err := parseAlertQuickFilters(query.Get("quick"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "快捷筛选无效")
		return
	}
	from, err := parseOptionalTime(query.Get("from"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_time", "from 必须是 RFC3339 时间")
		return
	}
	to, err := parseOptionalTime(query.Get("to"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_time", "to 必须是 RFC3339 时间")
		return
	}
	if from != nil && to != nil && from.After(*to) {
		writeError(w, r, http.StatusBadRequest, "invalid_time", "from 不能晚于 to")
		return
	}
	filter := runtime.AlertFilter{
		Status:          runtime.AlertStatus(query.Get("status")),
		Severity:        query.Get("severity"),
		EndpointID:      query.Get("endpoint_id"),
		SessionID:       query.Get("session_id"),
		ProtectionID:    query.Get("protection_id"),
		AgentProduct:    strings.TrimSpace(query.Get("agent_product")),
		AgentInstanceID: strings.TrimSpace(query.Get("agent_instance_id")),
		Query:           strings.TrimSpace(query.Get("q")),
		ExperimentID:    experimentID,
		Arm:             arm,
		Quick:           quick,
		Limit:           parseLimit(r),
		Offset:          parseOffset(r),
	}
	if from != nil {
		filter.From = *from
	}
	if to != nil {
		filter.To = *to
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
		attachAlertDetection(&page.Items[i], canRead)
	}
	s.decorateAlertEndpointOwners(r.Context(), p.User.OrganizationID, page.Items)
	writeJSON(w, http.StatusOK, page)
}

// decorateAlertEndpointOwners fills EndpointOwner from the endpoint inventory.
// Alerts only store the endpoint id in their scope, so the console would
// otherwise show a hostname without the registered device owner. Decoration is
// best-effort: a missing store or failed lookup leaves owners null instead of
// failing the alert list.
func (s *server) decorateAlertEndpointOwners(ctx context.Context, orgID string, alerts []runtime.Alert) {
	lookup, ok := s.inventory.(inventory.EndpointOwnerLookup)
	if !ok {
		return
	}
	ids := make([]string, 0, len(alerts))
	for i := range alerts {
		if alerts[i].Scope.EndpointID != "" {
			ids = append(ids, alerts[i].Scope.EndpointID)
		}
	}
	if len(ids) == 0 {
		return
	}
	owners, err := lookup.EndpointOwners(ctx, orgID, ids)
	if err != nil {
		return
	}
	for i := range alerts {
		if owner, found := owners[alerts[i].Scope.EndpointID]; found {
			alerts[i].EndpointOwner = runtime.NewEndpointOwner(owner.Name, owner.Account)
		}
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
	attachAlertDetection(&alert, canRead)
	triaged := []runtime.Alert{alert}
	s.decorateAlertEndpointOwners(r.Context(), p.User.OrganizationID, triaged)
	alert = triaged[0]
	// The alert mutation is committed; mirroring it onto detection findings is
	// best-effort and never turns the request into an error.
	s.syncFindingTriageFromAlert(r, p, alert)
	s.recordAudit(r, "runtime.alert.triage", "runtime_alert", alert.ID, "success", map[string]any{
		"status":   alert.Status,
		"severity": alert.Severity,
	})
	writeJSON(w, http.StatusOK, alert)
}

// alertFindingTriageSyncStore is the optional storage capability that mirrors a
// human alert triage decision onto the findings it summarizes.
type alertFindingTriageSyncStore interface {
	SyncFindingTriageFromAlert(context.Context, string, string, runtime.AlertStatus) (int64, error)
}

// syncFindingTriageFromAlert propagates a successful alert triage to detection
// findings in the same organization, internal session and family. It logs a
// structured error on failure instead of failing the already-committed triage,
// and only claims a sync when at least one finding was updated.
func (s *server) syncFindingTriageFromAlert(r *http.Request, p principal, alert runtime.Alert) {
	store, ok := s.runtime.(alertFindingTriageSyncStore)
	if !ok {
		return
	}
	affected, err := store.SyncFindingTriageFromAlert(r.Context(), p.User.OrganizationID, alert.ID, alert.Status)
	if err != nil {
		if s.logger != nil {
			s.logger.Error("告警处置同步检测结论失败",
				"organization_id", p.User.OrganizationID,
				"alert_id", alert.ID,
				"status", alert.Status,
				"error", err)
		}
		return
	}
	if affected > 0 && s.logger != nil {
		s.logger.Info("告警处置已同步检测结论",
			"organization_id", p.User.OrganizationID,
			"alert_id", alert.ID,
			"status", alert.Status,
			"findings", affected)
	}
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

// parseAlertQuickFilters splits and validates the comma-separated quick filter
// list. Blank entries are ignored and duplicates collapse; any unknown value
// rejects the whole request instead of being silently dropped.
func parseAlertQuickFilters(raw string) ([]runtime.AlertQuickFilter, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	seen := make(map[runtime.AlertQuickFilter]bool)
	quick := make([]runtime.AlertQuickFilter, 0, 2)
	for _, part := range strings.Split(raw, ",") {
		value := strings.TrimSpace(part)
		if value == "" {
			continue
		}
		if !runtime.ValidAlertQuickFilter(value) {
			return nil, errors.New("unsupported alert quick filter")
		}
		filter := runtime.AlertQuickFilter(value)
		if seen[filter] {
			continue
		}
		seen[filter] = true
		quick = append(quick, filter)
	}
	return quick, nil
}

type alertDetectionStore interface {
	ListAlertDetections(context.Context, string, string, int) ([]runtime.AlertDetectionEvent, error)
}

// handleListAlertDetections returns the immutable detection instances for one
// alert. Alert triage state is shared; detection history is not overwritten by
// later judgments.
func (s *server) handleListAlertDetections(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store, ok := s.runtime.(alertDetectionStore)
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "detections_unavailable", "检测历史服务未启用")
		return
	}
	items, err := store.ListAlertDetections(r.Context(), p.User.OrganizationID, r.PathValue("alertID"), 100)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询检测历史失败")
		return
	}
	if items == nil {
		items = []runtime.AlertDetectionEvent{}
	}
	for i := range items {
		items[i].CategoryLabel = alertCategoryLabel(items[i].Category)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}
