package httptransport

import (
	"context"
	"errors"
	"net/http"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/memory"
)

// sessionMemoryReader is the optional bounded session-memory capability. It
// stays outside runtime.Store so stores without memory support still compile;
// callers report unavailable rather than faking an empty snapshot.
type sessionMemoryReader interface {
	SessionMemorySnapshot(ctx context.Context, orgID, sessionID string) (memory.Snapshot, error)
}

// handleGetSessionMemory returns the bounded deterministic memory snapshot for
// a session. The session is resolved first so cross-organization access is a
// plain 404. P0 never calls a model: coverage.summary_available is false and
// summary_source is "none".
func (s *server) handleGetSessionMemory(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	if s.runtime == nil {
		writeError(w, r, http.StatusServiceUnavailable, "runtime_unavailable", "运行时服务未启用")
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
	reader, ok := s.runtime.(sessionMemoryReader)
	if !ok {
		writeError(w, r, http.StatusServiceUnavailable, "memory_unavailable", "会话记忆未启用")
		return
	}
	snapshot, err := reader.SessionMemorySnapshot(r.Context(), p.User.OrganizationID, session.ID)
	if errors.Is(err, memory.ErrDisabled) {
		writeError(w, r, http.StatusServiceUnavailable, "memory_unavailable", "会话记忆未启用")
		return
	}
	if errors.Is(err, runtime.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "not_found", "会话不存在")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询会话记忆失败")
		return
	}
	writeJSON(w, http.StatusOK, snapshot)
}
