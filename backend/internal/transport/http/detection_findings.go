package httptransport

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// errInvalidDetectionFindingsCursor reports an undecodable page cursor.
var errInvalidDetectionFindingsCursor = errors.New("invalid detection findings cursor")

func (s *server) handleListDetectionFindings(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store, ok := s.runtime.(interface {
		ListDetectionFindings(context.Context, string, detection.FindingFilter) (detection.FindingPage, error)
	})
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "detection_unavailable", "语义检测结论不可用")
		return
	}
	query := r.URL.Query()
	offset, err := parseDetectionFindingsOffset(query.Get("cursor"), query.Get("offset"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_cursor", "分页游标无效")
		return
	}
	filter := detection.FindingFilter{
		SessionID:     strings.TrimSpace(query.Get("session_id")),
		Family:        strings.TrimSpace(query.Get("family")),
		Verdict:       strings.TrimSpace(query.Get("verdict")),
		Status:        strings.TrimSpace(query.Get("status")),
		CoverageState: strings.TrimSpace(query.Get("coverage_state")),
		Query:         strings.TrimSpace(query.Get("q")),
		Limit:         parseDetectionFindingsLimit(query.Get("limit")),
		Offset:        offset,
	}
	page, err := store.ListDetectionFindings(r.Context(), p.User.OrganizationID, filter)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取检测结论失败")
		return
	}
	for i := range page.Items {
		page.Items[i].FamilyLabel = detection.FamilyLabel(page.Items[i].Family)
	}
	var nextCursor *string
	if page.HasMore {
		cursor := encodeDetectionFindingsCursor(page.Offset + page.Limit)
		nextCursor = &cursor
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"findings":    page.Items,
		"next_cursor": nextCursor,
		"metadata":    detection.Catalog(),
	})
}

// parseDetectionFindingsLimit clamps the page size to 1..200; invalid or
// missing values fall back to the default of 200.
func parseDetectionFindingsLimit(raw string) int {
	limit, err := strconv.Atoi(raw)
	if err != nil || limit <= 0 || limit > 200 {
		return 200
	}
	return limit
}

// parseDetectionFindingsOffset resolves cursor-or-offset paging. The cursor is
// an opaque base64url-encoded offset and takes precedence over offset.
func parseDetectionFindingsOffset(cursor, rawOffset string) (int, error) {
	if cursor != "" {
		decoded, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil {
			return 0, errInvalidDetectionFindingsCursor
		}
		offset, err := strconv.Atoi(string(decoded))
		if err != nil || offset < 0 {
			return 0, errInvalidDetectionFindingsCursor
		}
		return offset, nil
	}
	offset, err := strconv.Atoi(rawOffset)
	if err != nil || offset < 0 {
		return 0, nil
	}
	return offset, nil
}

func encodeDetectionFindingsCursor(offset int) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(offset)))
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
	if errors.Is(err, detection.ErrFindingNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "检测结论不存在")
		return
	}
	if err != nil {
		if s.logger != nil {
			s.logger.Error("读取检测结论失败", "organization_id", p.User.OrganizationID,
				"detection_id", r.PathValue("detectionID"), "error", err)
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取检测结论失败")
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
	if errors.Is(err, detection.ErrFindingNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "检测结论不存在")
		return
	}
	if err != nil {
		if s.logger != nil {
			s.logger.Error("更新检测结论处置失败", "organization_id", p.User.OrganizationID,
				"detection_id", r.PathValue("detectionID"), "status", body.Status, "error", err)
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "更新检测结论处置失败")
		return
	}
	item.FamilyLabel = detection.FamilyLabel(item.Family)
	// The finding mutation is committed; mirroring it onto alerts is
	// best-effort and never turns the request into an error.
	s.syncAlertTriageFromFinding(r, p, item)
	s.recordAudit(r, "runtime.detection.triage", "runtime_detection_finding", item.DetectionID, "success", map[string]any{"status": item.Status})
	writeJSON(w, http.StatusOK, item)
}

// findingAlertTriageSyncStore is the optional storage capability that mirrors a
// human detection-finding triage decision onto the alerts it projects.
type findingAlertTriageSyncStore interface {
	SyncAlertTriageFromFinding(context.Context, string, string, string) (int64, error)
}

// syncAlertTriageFromFinding propagates a successful finding triage to alerts
// in the same organization, internal session and family. It logs a structured
// error on failure instead of failing the already-committed triage, and only
// claims a sync when at least one alert was updated.
func (s *server) syncAlertTriageFromFinding(r *http.Request, p principal, item detection.Finding) {
	store, ok := s.runtime.(findingAlertTriageSyncStore)
	if !ok {
		return
	}
	affected, err := store.SyncAlertTriageFromFinding(r.Context(), p.User.OrganizationID, item.DetectionID, string(item.Status))
	if err != nil {
		if s.logger != nil {
			s.logger.Error("检测结论处置同步告警失败",
				"organization_id", p.User.OrganizationID,
				"detection_id", item.DetectionID,
				"status", item.Status,
				"error", err)
		}
		return
	}
	if affected > 0 && s.logger != nil {
		s.logger.Info("检测结论处置已同步告警",
			"organization_id", p.User.OrganizationID,
			"detection_id", item.DetectionID,
			"status", item.Status,
			"alerts", affected)
	}
}
