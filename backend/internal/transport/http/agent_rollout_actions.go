package httptransport

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/rollout"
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

// handleRollbackAgentRollout 为源计划中已 verified 的 target 生成反向计划：
// reason 必填并写审计，源计划状态不变，响应是新计划的详情。
func (s *server) handleRollbackAgentRollout(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	req, ok := decodeRolloutAction(w, r)
	if !ok {
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少 reason")
		return
	}
	if len(reason) > rollout.MaxPauseReasonLength {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "reason 超过长度限制")
		return
	}
	sourceID := r.PathValue("id")
	created, err := s.rollouts.Create(r.Context(), p.User.OrganizationID, p.User.ID,
		rollout.CreateInput{RollbackOf: sourceID})
	if err != nil {
		s.writeRolloutError(w, r, err)
		return
	}
	// 审计在状态变更成功后立即写入，不依赖随后读取详情成功；详情读取失败
	// 不能吞掉已经发生的回滚计划创建。
	s.recordAudit(r, "agent.rollout.rollback", "agent_rollout", sourceID, "success", map[string]any{
		"action":                      "rollback",
		"reason":                      reason,
		"rollback_rollout_id":         created.Rollout.ID,
		"target_version":              created.Rollout.TargetVersion,
		"excluded_targets":            created.ExcludedTargets,
		"capability_excluded_targets": created.CapabilityExcludedTargets,
	})
	detail, err := s.rollouts.Get(r.Context(), p.User.OrganizationID, created.Rollout.ID)
	if err != nil {
		s.writeRolloutError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, detailDTO(detail))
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

	// 审计紧跟状态变更写入，不依赖随后读取详情；详情读取失败只影响响应体。
	diff := map[string]any{"action": action}
	if reason != "" {
		diff["reason"] = reason
	}
	s.recordAudit(r, "agent.rollout."+action, "agent_rollout", r.PathValue("id"), "success", diff)

	// The domain actions return the plan; the console detail shape also needs
	// waves and target counts, so read the refreshed detail.
	detail, err := s.rollouts.Get(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		s.writeRolloutError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, detailDTO(detail))
}
