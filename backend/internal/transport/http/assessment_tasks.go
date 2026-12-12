package httptransport

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/assessment"
)

func (s *server) taskStore(w http.ResponseWriter, r *http.Request) (assessment.TaskStore, bool) {
	store, ok := s.assessments.(assessment.TaskStore)
	if !ok {
		writeError(w, r, 503, "unavailable", "任务服务暂不可用")
	}
	return store, ok
}
func (s *server) handleSkillTasks(w http.ResponseWriter, r *http.Request) {
	store, ok := s.taskStore(w, r)
	if !ok {
		return
	}
	p, _ := principalFrom(r.Context())
	filter := assessment.TaskFilter{Query: strings.TrimSpace(r.URL.Query().Get("q")), State: r.URL.Query().Get("state"), Mode: r.URL.Query().Get("mode"), Risk: r.URL.Query().Get("risk"), Limit: 20}
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 {
		filter.Limit = n
	}
	if filter.Limit > 100 {
		filter.Limit = 100
	}
	filter.Offset, _ = strconv.Atoi(r.URL.Query().Get("offset"))
	filter.Days, _ = strconv.Atoi(r.URL.Query().Get("days"))
	if len(filter.Query) > 200 || filter.Offset < 0 || filter.Offset > 1000000 || filter.Days < 0 || filter.Days > 365 {
		writeError(w, r, 400, "invalid_request", "筛选条件无效")
		return
	}
	switch filter.Risk {
	case "", "has_risk", "critical", "high", "medium", "low":
	default:
		writeError(w, r, 400, "invalid_request", "风险筛选无效")
		return
	}
	if filter.Mode != "" && filter.Mode != "ai" && filter.Mode != "static" {
		writeError(w, r, 400, "invalid_request", "检测方式无效")
		return
	}
	if filter.State != "" {
		valid := false
		for _, state := range []string{"running", "incomplete", "queued", "static_running", "ai_running", "sandbox_pending", "sandbox_running", "completed", "partial", "inconclusive", "failed", "cancelled"} {
			if filter.State == state {
				valid = true
			}
		}
		if !valid {
			writeError(w, r, 400, "invalid_request", "任务状态无效")
			return
		}
	}
	tasks, err := store.ListSkillTasks(r.Context(), p.User.OrganizationID, filter)
	if err != nil {
		writeError(w, r, 500, "internal_error", "任务列表加载失败")
		return
	}
	writeJSON(w, 200, tasks)
}
func (s *server) handleSkillTask(w http.ResponseWriter, r *http.Request) {
	store, ok := s.taskStore(w, r)
	if !ok {
		return
	}
	p, _ := principalFrom(r.Context())
	task, err := store.GetSkillTask(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		status := 500
		if errors.Is(err, assessment.ErrNotFound) {
			status = 404
		}
		writeError(w, r, status, "not_found", "检测任务不存在")
		return
	}
	writeJSON(w, 200, task)
}
func (s *server) handleTaskDispositions(w http.ResponseWriter, r *http.Request) {
	store, ok := s.taskStore(w, r)
	if !ok {
		return
	}
	p, _ := principalFrom(r.Context())
	page, err := store.ListTaskDispositions(r.Context(), p.User.OrganizationID, r.PathValue("id"), queryInt(r, "limit", 20, 200), queryInt(r, "offset", 0, 0))
	if err != nil {
		writeError(w, r, 404, "not_found", "任务记录不可用")
		return
	}
	writeJSON(w, 200, page)
}
func (s *server) handleAssessmentAssignees(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	users, _, err := s.identity.ListUsers(r.Context(), p.User.OrganizationID, "", 200)
	if err != nil {
		writeError(w, r, 500, "internal_error", "处理人列表加载失败")
		return
	}
	type option struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	items := []option{}
	for _, user := range users {
		if user.Disabled {
			continue
		}
		name := user.DisplayName
		if name == "" {
			name = user.Username
		}
		items = append(items, option{user.ID, name})
	}
	writeList(w, items, "")
}
