package httptransport

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

// sandboxEvidenceStore 是读取 sandbox_runs 证据的可选端口；未装配时返回 503，
// 不把“无能力”伪装成“没有证据”。
type sandboxEvidenceStore interface {
	GetSandboxEvidence(ctx context.Context, orgID, runID string, attempt int) (assessment.SandboxEvidence, error)
}

// handleSkillSandboxEvidence 返回任务最近一次（或指定 attempt）的沙箱证据。
// 组织边界由 principal 组织决定；证据正文只写入响应，不写日志。
func (s *server) handleSkillSandboxEvidence(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store, ok := s.assessments.(sandboxEvidenceStore)
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "沙箱证据暂不可用")
		return
	}
	attempt, _ := strconv.Atoi(r.URL.Query().Get("attempt"))
	item, err := store.GetSandboxEvidence(r.Context(), p.User.OrganizationID, r.PathValue("id"), attempt)
	if errors.Is(err, assessment.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "sandbox_not_run", "该任务没有沙箱证据")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取沙箱证据失败")
		return
	}
	s.recordAudit(r, "assessment.sandbox_evidence.read", "assessment", r.PathValue("id"), "success",
		map[string]any{"attempt": item.Attempt})
	writeJSON(w, http.StatusOK, item)
}
