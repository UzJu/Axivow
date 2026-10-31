package httptransport

import (
	"errors"
	"net/http"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func (s *server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	filter := runtime.SessionFilter{
		EndpointID:   r.URL.Query().Get("endpoint_id"),
		AgentProduct: r.URL.Query().Get("agent_product"),
		Status:       runtime.SessionStatus(r.URL.Query().Get("status")),
	}
	sessions, next, err := s.runtime.ListSessions(r.Context(), p.User.OrganizationID, r.URL.Query().Get("cursor"), parseLimit(r), filter)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询会话失败")
		return
	}
	if sessions == nil {
		sessions = []runtime.Session{}
	}
	writeList(w, sessions, next)
}

func (s *server) handleGetSessionTrace(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	sess, err := s.runtime.GetAgentSession(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		if errors.Is(err, runtime.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "会话不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询会话失败")
		return
	}
	// Trace is queried from persisted events and policy decisions; an empty
	// list means no events have been received for this session, not "safe".
	events, err := s.runtime.SessionEvents(r.Context(), p.User.OrganizationID, sess.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询会话事件失败")
		return
	}
	decisions, err := s.runtime.SessionDecisions(r.Context(), p.User.OrganizationID, sess.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询策略决定失败")
		return
	}
	if events == nil {
		events = []runtime.StoredEvent{}
	}
	if decisions == nil {
		decisions = []runtime.Decision{}
	}
	runs, err := s.runtime.SessionRuns(r.Context(), p.User.OrganizationID, sess.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询会话 run 失败")
		return
	}
	if runs == nil {
		runs = []runtime.SessionRun{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"session":          sess,
		"runs":             runs,
		"spans":            runtime.BuildSpans(sess.AgentProduct, sess.ID, events, decisions),
		"events":           events,
		"policy_decisions": decisions,
	})
}

func (s *server) handleListActions(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	actions, next, err := s.runtime.ListActions(r.Context(), p.User.OrganizationID, r.URL.Query().Get("cursor"), parseLimit(r))
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询操作失败")
		return
	}
	if actions == nil {
		actions = []runtime.Action{}
	}
	writeList(w, actions, next)
}

type killSwitchRequest struct {
	TargetType     string `json:"target_type"`
	TargetID       string `json:"target_id"`
	Reason         string `json:"reason"`
	IdempotencyKey string `json:"idempotency_key"`
}

func (s *server) handleIssueKillSwitch(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req killSwitchRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	if req.TargetType == "" || req.TargetID == "" || req.IdempotencyKey == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少必填字段")
		return
	}
	action, err := s.runtime.CreateAction(r.Context(), p.User.OrganizationID, runtime.Action{
		Type:           "kill_switch",
		TargetType:     req.TargetType,
		TargetID:       req.TargetID,
		Status:         runtime.ActionRequested,
		Reason:         req.Reason,
		IdempotencyKey: req.IdempotencyKey,
	})
	if err != nil {
		writeError(w, r, http.StatusConflict, "duplicate_action", err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, action)
	s.recordAudit(r, "action.kill_switch", req.TargetType, req.TargetID, "requested", nil)
}

type recoverRequest struct {
	Reason         string `json:"reason"`
	IdempotencyKey string `json:"idempotency_key"`
}

func (s *server) handleRecoverAction(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req recoverRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	action, err := s.runtime.UpdateActionStatus(r.Context(), p.User.OrganizationID, r.PathValue("id"), runtime.ActionRecovered, req.Reason)
	if err != nil {
		if errors.Is(err, runtime.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "操作不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "记录恢复失败")
		return
	}
	writeJSON(w, http.StatusAccepted, action)
}
