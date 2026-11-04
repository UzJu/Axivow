package httptransport

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

type detectionFeedbackCandidate struct {
	CaseID     string                      `json:"case_id"`
	Family     string                      `json:"family"`
	Label      string                      `json:"label"`
	Verdict    string                      `json:"verdict"`
	Status     string                      `json:"status"`
	RiskScore  int                         `json:"risk_score"`
	Name       string                      `json:"detection_name"`
	Evidence   []detection.FindingEvidence `json:"evidence"`
	Coverage   detection.Coverage          `json:"coverage"`
	SessionID  string                      `json:"session_id"`
	ReviewedAt time.Time                   `json:"reviewed_at"`
}

// handleDetectionFeedbackCandidates exports human-triaged findings as
// corpus candidates. It never exports raw events or unrelated session text.
func (s *server) handleDetectionFeedbackCandidates(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store, ok := s.runtime.(interface {
		ListFeedbackCandidates(context.Context, string, int) ([]detection.Finding, error)
	})
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "detection_unavailable", "检测反馈导出不可用")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := store.ListFeedbackCandidates(r.Context(), p.User.OrganizationID, limit)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取反馈候选失败")
		return
	}
	out := make([]detectionFeedbackCandidate, 0, len(items))
	for _, item := range items {
		out = append(out, detectionFeedbackCandidate{
			CaseID: item.DetectionID, Family: string(item.Family), Label: string(item.Status),
			Verdict: string(item.Verdict), Status: string(item.Status), RiskScore: item.RiskScore,
			Name: item.DetectionName, Evidence: item.Evidence, Coverage: item.Coverage,
			SessionID: item.SessionID, ReviewedAt: item.UpdatedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"candidates": out})
}
