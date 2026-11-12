package httptransport

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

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
	writeJSON(w, http.StatusOK, map[string]any{"findings": page.Items, "next_cursor": nextCursor})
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
