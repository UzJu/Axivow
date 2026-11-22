package httptransport

import (
	"errors"
	"io"
	"net/http"
	"strings"
)

type rolloutActionRequest struct {
	Reason string `json:"reason"`
}

// decodeRolloutAction accepts an empty body for start/promote/resume and a
// reason-only body for pause/abort/rollback.
func decodeRolloutAction(w http.ResponseWriter, r *http.Request) (rolloutActionRequest, bool) {
	var req rolloutActionRequest
	if err := decodeJSON(w, r, &req); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return req, false
	}
	return req, true
}

func (s *server) handleStartAgentRollout(w http.ResponseWriter, r *http.Request) {
	s.runRolloutAction(w, r, "start", false)
}

func (s *server) handlePromoteAgentRollout(w http.ResponseWriter, r *http.Request) {
	s.runRolloutAction(w, r, "promote", false)
}

func (s *server) handlePauseAgentRollout(w http.ResponseWriter, r *http.Request) {
	s.runRolloutAction(w, r, "pause", true)
}

func (s *server) handleResumeAgentRollout(w http.ResponseWriter, r *http.Request) {
	s.runRolloutAction(w, r, "resume", false)
}

func (s *server) handleAbortAgentRollout(w http.ResponseWriter, r *http.Request) {
	s.runRolloutAction(w, r, "abort", true)
}

// handleRollbackAgentRollout is a placeholder until the rollback plan
// (reverse rollout derived from RollbackVersion) lands. It must not silently
// succeed or fabricate a rollout, so it answers 501.
func (s *server) handleRollbackAgentRollout(w http.ResponseWriter, r *http.Request) {
	if _, ok := principalFrom(r.Context()); !ok {
		writeError(w, r, http.StatusUnauthorized, "unauthenticated", "未登录")
		return
	}
	writeError(w, r, http.StatusNotImplemented, "not_implemented", "回滚计划将在后续版本提供")
}

// runRolloutAction dispatches one explicit state action, returns the refreshed
// detail envelope and writes an audit record naming the action.
func (s *server) runRolloutAction(w http.ResponseWriter, r *http.Request, action string, reasonRequired bool) {
	p, _ := principalFrom(r.Context())
	req, ok := decodeRolloutAction(w, r)
	if !ok {
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reasonRequired && reason == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少 reason")
		return
	}

	var err error
	switch action {
	case "start":
		_, err = s.rollouts.Start(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	case "promote":
		_, err = s.rollouts.Promote(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	case "pause":
		_, err = s.rollouts.Pause(r.Context(), p.User.OrganizationID, r.PathValue("id"), reason)
	case "resume":
		_, err = s.rollouts.Resume(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	case "abort":
		_, err = s.rollouts.Abort(r.Context(), p.User.OrganizationID, r.PathValue("id"), reason)
	default:
		// Only the six registered actions reach here; never fall through to a
		// silent success.
		writeError(w, r, http.StatusNotFound, "not_found", "未知的升级计划动作")
		return
	}
	if err != nil {
		s.writeRolloutError(w, r, err)
		return
	}

	// The domain actions return the plan; the console detail shape also needs
	// waves and target counts, so read the refreshed detail.
	detail, err := s.rollouts.Get(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		s.writeRolloutError(w, r, err)
		return
	}
	diff := map[string]any{"action": action}
	if reason != "" {
		diff["reason"] = reason
	}
	s.recordAudit(r, "agent.rollout."+action, "agent_rollout", r.PathValue("id"), "success", diff)
	writeJSON(w, http.StatusOK, detailDTO(detail))
}
