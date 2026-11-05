package httptransport

import (
	"context"
	"errors"
	"net/http"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/memory"
)

type sessionMemoryVersionStore interface {
	SessionMemoryVersions(ctx context.Context, orgID, sessionID string, limit, beforeVersion int) ([]memory.SummarySnapshot, int, error)
	EnqueueSessionMemoryRebuild(ctx context.Context, orgID, sessionID string) (int64, error)
}

func (s *server) sessionMemoryVersions() sessionMemoryVersionStore {
	if store, ok := s.runtime.(sessionMemoryVersionStore); ok {
		return store
	}
	return nil
}

// handleListSessionMemoryVersions returns successful summary versions. The
// summary is an index over original events, never a replacement for them.
func (s *server) handleListSessionMemoryVersions(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store := s.sessionMemoryVersions()
	if store == nil || s.runtime == nil {
		writeError(w, r, http.StatusServiceUnavailable, "memory_unavailable", "会话记忆未启用")
		return
	}
	if _, err := s.runtime.GetAgentSession(r.Context(), p.User.OrganizationID, r.PathValue("sessionID")); err != nil {
		if errors.Is(err, runtime.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "会话不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询会话失败")
		return
	}
	limit := queryInt(r, "limit", 20, 100)
	before := queryInt(r, "before_version", 0, 1<<30)
	items, next, err := store.SessionMemoryVersions(r.Context(), p.User.OrganizationID, r.PathValue("sessionID"), limit, before)
	if errors.Is(err, memory.ErrDisabled) {
		writeError(w, r, http.StatusServiceUnavailable, "memory_unavailable", "会话记忆未启用")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询摘要版本失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"next_before": next,
	})
}

// handleRebuildSessionMemory queues a summary rebuild target. The Worker owns
// the model call and budget/lease semantics; this handler only enqueues work.
func (s *server) handleRebuildSessionMemory(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	store := s.sessionMemoryVersions()
	if store == nil || s.runtime == nil {
		writeError(w, r, http.StatusServiceUnavailable, "memory_unavailable", "会话记忆未启用")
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
	target, err := store.EnqueueSessionMemoryRebuild(r.Context(), p.User.OrganizationID, session.ID)
	if errors.Is(err, memory.ErrDisabled) {
		writeError(w, r, http.StatusServiceUnavailable, "memory_unavailable", "会话记忆或语义摘要未启用")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "创建摘要重建任务失败")
		return
	}
	if target <= 0 {
		writeError(w, r, http.StatusConflict, "no_source_events", "会话没有可摘要的投影事件")
		return
	}
	s.recordAudit(r, "runtime.session.memory.rebuild", "agent_session", session.ID, "queued", map[string]any{
		"target_sequence": target,
	})
	writeJSON(w, http.StatusAccepted, map[string]any{
		"status":          "queued",
		"target_sequence": target,
	})
}
