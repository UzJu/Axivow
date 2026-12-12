package httptransport

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

// judgmentStatusReader is an optional store capability used by the console
// activity line.
type judgmentStatusReader interface {
	JudgmentStatusSummary(ctx context.Context, orgID string, since time.Time) (judgment.StatusSummary, error)
}

// alertJudgmentLister is an optional store capability. Keeping it out of
// judgment.Store lets stores that only know the alert link keep compiling;
// callers fall back to ListByAlert.
type alertJudgmentLister interface {
	ListForAlert(ctx context.Context, orgID, alertID, sessionID string, limit int) ([]judgment.Judgment, error)
}

// sessionJudgmentLister is the optional session risk view capability.
type sessionJudgmentLister interface {
	ListBySession(ctx context.Context, orgID, sessionID string, limit int) ([]judgment.Judgment, judgment.SessionJudgmentSummary, error)
}

// handleListSessionJudgments returns the session's judgments plus the bounded
// risk summary used by the session view. The session is resolved first so a
// session from another organization is a plain 404.
func (s *server) handleListSessionJudgments(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	if s.judgments == nil || s.runtime == nil {
		writeError(w, r, http.StatusServiceUnavailable, "judgment_unavailable", "研判服务未启用")
		return
	}
	session, err := s.runtime.GetAgentSession(r.Context(), p.User.OrganizationID, r.PathValue("sessionID"))
	if errors.Is(err, runtime.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "会话不存在")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询会话失败")
		return
	}
	lister, ok := s.judgments.(sessionJudgmentLister)
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "judgment_unavailable", "研判服务未启用")
		return
	}
	items, summary, err := lister.ListBySession(r.Context(), p.User.OrganizationID, session.ID, parseLimit(r))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询研判结果失败")
		return
	}
	if items == nil {
		items = []judgment.Judgment{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "summary": summary})
}

func (s *server) handleListAlertJudgments(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	if s.judgments == nil || s.runtime == nil {
		writeError(w, r, http.StatusServiceUnavailable, "judgment_unavailable", "研判服务未启用")
		return
	}
	// Resolve the alert first: synchronous judgments carry no alert id, so they
	// are matched by the alert's native session id and rule id.
	alert, err := s.runtime.GetAlert(r.Context(), p.User.OrganizationID, r.PathValue("alertID"))
	if errors.Is(err, runtime.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "告警不存在")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取告警失败")
		return
	}
	limit := parseLimit(r)
	var items []judgment.Judgment
	if lister, ok := s.judgments.(alertJudgmentLister); ok {
		items, err = lister.ListForAlert(r.Context(), p.User.OrganizationID, alert.ID,
			alert.Scope.SessionID, limit)
	} else {
		items, err = s.judgments.ListByAlert(r.Context(), p.User.OrganizationID, alert.ID, limit)
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询研判结果失败")
		return
	}
	if items == nil {
		items = []judgment.Judgment{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *server) handleJudgmentStatus(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	if s.judgments == nil {
		writeError(w, r, http.StatusServiceUnavailable, "judgment_unavailable", "研判服务未启用")
		return
	}
	reader, ok := s.judgments.(judgmentStatusReader)
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "judgment_unavailable", "研判服务未启用")
		return
	}
	hours := 24
	if raw := r.URL.Query().Get("window_hours"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 168 {
			writeError(w, r, http.StatusBadRequest, "invalid_window_hours", "window_hours 需在 1–168 之间")
			return
		}
		hours = value
	}
	summary, err := reader.JudgmentStatusSummary(r.Context(), p.User.OrganizationID, time.Now().UTC().Add(-time.Duration(hours)*time.Hour))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询研判状态失败")
		return
	}
	summary.WindowHours = hours
	writeJSON(w, http.StatusOK, summary)
}

func (s *server) handleGetJudgment(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	if s.judgments == nil {
		writeError(w, r, http.StatusServiceUnavailable, "judgment_unavailable", "研判服务未启用")
		return
	}
	item, err := s.judgments.Get(r.Context(), p.User.OrganizationID, r.PathValue("judgmentID"))
	if errors.Is(err, runtime.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "研判结果不存在")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询研判结果失败")
		return
	}
	writeJSON(w, http.StatusOK, item)
}

// handleRunAlertJudgment enqueues a fresh judgment for the alert's most recent
// evidence event. It does not call the model inline; the Worker owns execution.
func (s *server) handleRunAlertJudgment(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	if s.judgments == nil || s.runtime == nil {
		writeError(w, r, http.StatusServiceUnavailable, "judgment_unavailable", "研判服务未启用")
		return
	}
	alert, err := s.runtime.GetAlert(r.Context(), p.User.OrganizationID, r.PathValue("alertID"))
	if errors.Is(err, runtime.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "告警不存在")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取告警失败")
		return
	}
	eventID := ""
	if len(alert.EvidenceEventIDs) > 0 {
		// The last reference is the original action event; the first is the
		// AxivowPolicyDecision envelope.
		eventID = alert.EvidenceEventIDs[len(alert.EvidenceEventIDs)-1]
	}
	if eventID == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "告警没有可关联的证据事件")
		return
	}
	if err := s.judgments.Enqueue(r.Context(), p.User.OrganizationID, alert.ID, eventID,
		alert.Scope.RuntimeSessionID, judgment.TriggerPolicyDecision, alert.PolicyVersion, false); err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "创建研判任务失败")
		return
	}
	s.recordAudit(r, "runtime.judge.run", "runtime_alert", alert.ID, "queued", map[string]any{
		"event_id": eventID,
	})
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "queued"})
}

type judgmentFeedbackRequest struct {
	Verdict string `json:"verdict"`
	Note    string `json:"note"`
}

func (s *server) handleJudgmentFeedback(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	if s.judgments == nil {
		writeError(w, r, http.StatusServiceUnavailable, "judgment_unavailable", "研判服务未启用")
		return
	}
	var req judgmentFeedbackRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	switch req.Verdict {
	case "confirmed", "false_positive", "needs_review", "inconclusive":
	default:
		writeError(w, r, http.StatusBadRequest, "invalid_request", "人工结论无效")
		return
	}
	if len(req.Note) > 4000 {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "说明过长")
		return
	}
	judgmentID := r.PathValue("judgmentID")
	feedback, err := s.judgments.AddFeedback(r.Context(), p.User.OrganizationID, judgment.Feedback{
		JudgmentID: judgmentID, ActorID: p.User.ID, Verdict: req.Verdict, Note: strings.TrimSpace(req.Note),
	})
	if errors.Is(err, runtime.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "研判结果不存在")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "保存人工结论失败")
		return
	}
	s.recordAudit(r, "runtime.judgment.feedback", "runtime_judgment", judgmentID, "success", map[string]any{
		"verdict": feedback.Verdict,
	})
	writeJSON(w, http.StatusCreated, feedback)
}
