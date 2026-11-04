package httptransport

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

func (s *server) handleListDetectionFindings(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store, ok := s.runtime.(interface {
		ListDetectionFindings(context.Context, string, string, string, string, int) ([]detection.Finding, error)
	})
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "detection_unavailable", "语义检测结论不可用")
		return
	}
	family := strings.TrimSpace(r.URL.Query().Get("family"))
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := store.ListDetectionFindings(r.Context(), p.User.OrganizationID,
		r.URL.Query().Get("session_id"), family, status, limit)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取检测结论失败")
		return
	}
	for i := range items {
		items[i].FamilyLabel = detection.FamilyLabel(items[i].Family)
	}
	writeJSON(w, http.StatusOK, map[string]any{"findings": items})
}

func (s *server) handleDetectionQuality(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store, ok := s.runtime.(interface {
		DetectionQuality(context.Context, string, time.Time) (detection.QualityReport, error)
	})
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "detection_unavailable", "语义检测质量数据不可用")
		return
	}
	days := 30
	if value, err := strconv.Atoi(r.URL.Query().Get("days")); err == nil && value > 0 && value <= 365 {
		days = value
	}
	report, err := store.DetectionQuality(r.Context(), p.User.OrganizationID, time.Now().UTC().AddDate(0, 0, -days))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取检测质量数据失败")
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *server) handleGetDetectionFinding(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store, ok := s.runtime.(interface {
		GetDetectionFinding(context.Context, string, string) (detection.Finding, error)
	})
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "detection_unavailable", "语义检测结论不可用")
		return
	}
	item, err := store.GetDetectionFinding(r.Context(), p.User.OrganizationID, r.PathValue("detectionID"))
	if err != nil {
		writeError(w, r, http.StatusNotFound, "not_found", "检测结论不存在")
		return
	}
	item.FamilyLabel = detection.FamilyLabel(item.Family)
	writeJSON(w, http.StatusOK, item)
}

func (s *server) handleTriageDetectionFinding(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store, ok := s.runtime.(interface {
		UpdateFindingTriage(context.Context, string, string, string) (detection.Finding, error)
	})
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "detection_unavailable", "语义检测结论不可用")
		return
	}
	var body struct {
		Status string `json:"status"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	switch body.Status {
	case "confirmed", "false_positive", "open", "needs_review":
	default:
		writeError(w, r, http.StatusBadRequest, "invalid_request", "无效的处置状态")
		return
	}
	item, err := store.UpdateFindingTriage(r.Context(), p.User.OrganizationID, r.PathValue("detectionID"), body.Status)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "not_found", "检测结论不存在")
		return
	}
	item.FamilyLabel = detection.FamilyLabel(item.Family)
	s.recordAudit(r, "runtime.detection.triage", "runtime_detection_finding", item.DetectionID, "success", map[string]any{"status": item.Status})
	writeJSON(w, http.StatusOK, item)
}
