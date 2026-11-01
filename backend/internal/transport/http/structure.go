package httptransport

import (
	"context"
	"errors"
	"net/http"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

// assessmentArchiveStore 返回按内容哈希读取归档的可选端口。
func (s *server) assessmentArchiveStore(w http.ResponseWriter, r *http.Request) (assessment.ArchiveStore, bool) {
	store, ok := s.assessments.(assessment.ArchiveStore)
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "Skill 内容服务暂不可用")
	}
	return store, ok
}

// skillRunFiles 校验任务归属并读取该任务内容哈希对应的不可变归档。
func (s *server) skillRunFiles(w http.ResponseWriter, r *http.Request) (assessment.Task, map[string][]byte, bool) {
	tasks, ok := s.taskStore(w, r)
	if !ok {
		return assessment.Task{}, nil, false
	}
	p, _ := principalFrom(r.Context())
	task, err := tasks.GetSkillTask(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		if errors.Is(err, assessment.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "检测任务不存在")
		} else {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "查询检测任务失败")
		}
		return assessment.Task{}, nil, false
	}
	archives, ok := s.assessmentArchiveStore(w, r)
	if !ok {
		return assessment.Task{}, nil, false
	}
	archive, err := archives.SkillArchiveByHash(r.Context(), p.User.OrganizationID, task.ContentHash)
	if err != nil {
		if errors.Is(err, assessment.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "content_unavailable", "该任务的 Skill 内容不可用")
		} else {
			writeError(w, r, http.StatusInternalServerError, "internal_error", "读取 Skill 内容失败")
		}
		return assessment.Task{}, nil, false
	}
	files, err := assessment.ReadArchive(archive)
	if err != nil {
		writeError(w, r, http.StatusUnprocessableEntity, "invalid_archive", "Skill 归档无法解析")
		return assessment.Task{}, nil, false
	}
	return task, files, true
}

// loadRunFindings 按严重度分批读取该 run 的 findings，供结构图优先展示高风险证据。
func (s *server) loadRunFindings(ctx context.Context, orgID, runID string) ([]assessment.Finding, error) {
	var out []assessment.Finding
	for _, severity := range []assessment.Severity{
		assessment.SeverityCritical,
		assessment.SeverityHigh,
		assessment.SeverityMedium,
		assessment.SeverityLow,
		assessment.SeverityInfo,
	} {
		items, _, err := s.assessments.ListFindings(ctx, orgID, "", 60, assessment.FindingFilter{
			AssessmentRunID: runID,
			Severity:        severity,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	return out, nil
}

func (s *server) handleSkillStructure(w http.ResponseWriter, r *http.Request) {
	task, files, ok := s.skillRunFiles(w, r)
	if !ok {
		return
	}
	p, _ := principalFrom(r.Context())
	findings, err := s.loadRunFindings(r.Context(), p.User.OrganizationID, task.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询检测结果失败")
		return
	}
	writeJSON(w, http.StatusOK, assessment.BuildStructure(task.ContentHash, files, findings))
}
