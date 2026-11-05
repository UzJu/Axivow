package httptransport

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/conversation"
)

// Alert conversation body access states. They tell the console whether item
// bodies were projected or withheld from this caller.
const (
	alertConversationBodyFull             = "full"
	alertConversationBodyPermissionDenied = "permission_denied"
)

// alertConversationEmptyState explains an empty page without rendering a blank.
type alertConversationEmptyState struct {
	State   string `json:"state"`
	Message string `json:"message"`
}

// alertConversationResponse is a conversation page scoped to one alert. It
// reuses the session conversation projection and adds the alert link, explicit
// pagination and empty-state information.
type alertConversationResponse struct {
	AlertID   string `json:"alert_id"`
	SessionID string `json:"session_id"`
	// SessionIDs lists every internal session fragment merged into this page;
	// the alert keeps pointing at its own runtime session in SessionID.
	SessionIDs      []string                     `json:"session_ids"`
	MergedFragments int                          `json:"merged_fragments"`
	Items           []conversation.Item          `json:"items"`
	NextCursor      string                       `json:"next_cursor"`
	HasMore         bool                         `json:"has_more"`
	Coverage        conversation.Coverage        `json:"coverage"`
	Truncated       bool                         `json:"truncated,omitempty"`
	BodyAccess      string                       `json:"body_access"`
	EmptyState      *alertConversationEmptyState `json:"empty_state,omitempty"`
}

// handleGetAlertConversation returns the conversation context behind one
// runtime alert. The alert row supplies the internal runtime session id; the
// projection is the same one used by GET /sessions/{id}/conversation, and item
// bodies stay gated by runtime:read_sensitive.
func (s *server) handleGetAlertConversation(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	alert, err := s.runtime.GetAlert(r.Context(), p.User.OrganizationID, r.PathValue("alertID"))
	if err != nil {
		if errors.Is(err, runtime.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "告警不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询告警失败")
		return
	}
	// An alert that could not be correlated to an internal session has no
	// conversation to project. This is not an empty conversation, so report it
	// explicitly instead of fabricating a scope.
	if alert.Scope.RuntimeSessionID == "" {
		writeError(w, r, http.StatusConflict, "session_not_correlated", "该告警未关联可读取的运行时会话")
		return
	}

	sess, err := s.runtime.GetAgentSession(r.Context(), p.User.OrganizationID, alert.Scope.RuntimeSessionID)
	if err != nil {
		if errors.Is(err, runtime.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "告警关联的会话不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询会话失败")
		return
	}

	limit := conversation.DefaultTurnLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 100 {
			writeError(w, r, http.StatusBadRequest, "invalid_limit", "limit 必须为 1 到 100 的整数")
			return
		}
		limit = parsed
	}
	if limit > conversation.MaxTurnLimit {
		limit = conversation.MaxTurnLimit
	}

	afterObservedAt, afterSequence, err := conversation.DecodeCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_cursor", "cursor 无效")
		return
	}

	window, err := conversation.LoadWindow(
		r.Context(), s.runtime, p.User.OrganizationID, sess,
		afterObservedAt, afterSequence, conversation.MaxWindowEvents,
	)
	if err != nil {
		if errors.Is(err, runtime.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "告警关联的会话不存在")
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

	resp := alertConversationResponse{
		AlertID:         alert.ID,
		SessionID:       sess.ID,
		SessionIDs:      window.SessionIDs,
		MergedFragments: window.MergedFragments,
		Items:           result.Items,
		NextCursor:      result.NextCursor,
		HasMore:         result.NextCursor != "" || result.Truncated,
		Coverage:        result.Coverage,
		Truncated:       result.Truncated,
		BodyAccess:      alertConversationBodyFull,
	}
	if !sensitive {
		resp.BodyAccess = alertConversationBodyPermissionDenied
	}
	if len(resp.Items) == 0 {
		state, message := "no_events", "该告警关联的会话尚无可见事件"
		if afterObservedAt.IsZero() && afterSequence == 0 && len(window.Events) > 0 {
			state, message = "no_items", "当前事件窗口没有可投影的对话条目"
		} else if !afterObservedAt.IsZero() || afterSequence > 0 {
			state, message = "no_more_events", "该游标之后没有更多可见事件"
		}
		resp.EmptyState = &alertConversationEmptyState{State: state, Message: message}
	}
	writeJSON(w, http.StatusOK, resp)
}
