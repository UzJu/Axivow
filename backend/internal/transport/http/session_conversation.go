package httptransport

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/conversation"
)

// handleGetSessionConversation projects the session event stream into a
// product-neutral conversation page. Bodies are only read and returned for
// runtime:read_sensitive callers; other roles receive permission_denied states.
func (s *server) handleGetSessionConversation(w http.ResponseWriter, r *http.Request) {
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

	limit := conversation.DefaultTurnLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			writeError(w, r, http.StatusBadRequest, "invalid_limit", "limit 必须是正整数")
			return
		}
		limit = parsed
		if limit > conversation.MaxTurnLimit {
			limit = conversation.MaxTurnLimit
		}
	}

	afterObservedAt, afterSequence, err := conversation.DecodeCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_cursor", "cursor 无效")
		return
	}

	// One native session can be split into sibling internal sessions by the
	// Hook and Mods bridges. Read all fragments and merge them so the page is
	// not a slice of the conversation.
	window, err := conversation.LoadWindow(
		r.Context(), s.runtime, p.User.OrganizationID, sess,
		afterObservedAt, afterSequence, conversation.MaxWindowEvents,
	)
	if err != nil {
		if errors.Is(err, runtime.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "会话不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询会话事件失败")
		return
	}

	sensitive := identity.HasPermission(p.User.Role, identity.PermRuntimeReadSensitive)
	result := conversation.Project(conversation.Options{
		SessionID:  sess.ID,
		Product:    sess.AgentProduct,
		Events:     window.Events,
		Sensitive:  sensitive,
		TurnLimit:  limit,
		WindowFull: window.WindowFull,
	})
	result.SessionIDs = window.SessionIDs
	result.MergedFragments = window.MergedFragments
	writeJSON(w, http.StatusOK, result)
}
