package httptransport

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// skillLinkageStore resolves the optional Skill linkage read model. It is an
// additional interface on the same runtime store and stays separate from
// runtime.Store so unrelated Store implementations do not need to grow it.
func (s *server) skillLinkageStore(w http.ResponseWriter, r *http.Request) (runtime.SkillLinkageStore, bool) {
	store, ok := s.runtime.(runtime.SkillLinkageStore)
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "unavailable", "Skill 关联服务暂不可用")
	}
	return store, ok
}

// skillLinkagePaging parses a bounded offset page. Invalid input is rejected
// instead of silently clamped so a caller cannot believe it received a
// different page than requested.
func skillLinkagePaging(w http.ResponseWriter, r *http.Request, defaultLimit, maxLimit int) (limit, offset int, ok bool) {
	limit = defaultLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > maxLimit {
			writeError(w, r, http.StatusBadRequest, "invalid_request", "limit 参数无效")
			return 0, 0, false
		}
		limit = n
	}
	if raw := r.URL.Query().Get("offset"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > 1000000 {
			writeError(w, r, http.StatusBadRequest, "invalid_request", "offset 参数无效")
			return 0, 0, false
		}
		offset = n
	}
	return limit, offset, true
}

func (s *server) handleSkillRuntimeInvocations(w http.ResponseWriter, r *http.Request) {
	store, ok := s.skillLinkageStore(w, r)
	if !ok {
		return
	}
	limit, offset, ok := skillLinkagePaging(w, r, 20, 100)
	if !ok {
		return
	}
	p, _ := principalFrom(r.Context())
	page, err := store.ListSkillRuntimeInvocations(r.Context(), p.User.OrganizationID, r.PathValue("id"), limit, offset)
	if err != nil {
		if errors.Is(err, runtime.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "Skill 资产不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "运行时调用记录加载失败")
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *server) handleAlertRelatedSkills(w http.ResponseWriter, r *http.Request) {
	store, ok := s.skillLinkageStore(w, r)
	if !ok {
		return
	}
	// Only a limit applies here; the alert row supplies the session scope.
	limit, _, ok := skillLinkagePaging(w, r, 20, 100)
	if !ok {
		return
	}
	p, _ := principalFrom(r.Context())
	related, err := store.ListAlertRelatedSkills(r.Context(), p.User.OrganizationID, r.PathValue("alertID"), limit)
	if err != nil {
		if errors.Is(err, runtime.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "告警不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "告警关联 Skill 加载失败")
		return
	}
	writeJSON(w, http.StatusOK, related)
}
