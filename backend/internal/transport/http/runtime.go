package httptransport

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func (s *server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	query := r.URL.Query()
	filter := runtime.SessionFilter{
		EndpointID:      query.Get("endpoint_id"),
		OSUserID:        query.Get("os_user_id"),
		AgentProduct:    query.Get("agent_product"),
		AgentInstanceID: query.Get("agent_instance_id"),
		Status:          runtime.SessionStatus(query.Get("status")),
		OrderRecent:     query.Get("order") == "recent",
	}
	sessions, next, err := s.runtime.ListSessions(r.Context(), p.User.OrganizationID, query.Get("cursor"), parseLimit(r), filter)
	if err != nil {
		if errors.Is(err, runtime.ErrInvalidCursor) {
			writeError(w, r, http.StatusBadRequest, "invalid_cursor", "cursor 无效")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询会话失败")
		return
	}
	if sessions == nil {
		sessions = []runtime.Session{}
	}
	// The title is a prompt excerpt; callers without runtime:read_sensitive
	// already lose the prompt itself, so they must not receive it via titles.
	if p.hasPermission(identity.PermRuntimeReadSensitive) {
		sessions = s.attachSessionTitles(r.Context(), p.User.OrganizationID, sessions)
	}
	writeList(w, sessions, next)
}

func (s *server) handleSessionTree(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	limit := 20
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	tree, err := s.runtime.SessionTree(r.Context(), p.User.OrganizationID, limit)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询会话树失败")
		return
	}
	// 终端级分页：endpoint_limit/endpoint_offset 只裁切 endpoints 数组，
	// 组织级会话/风险计数仍覆盖全部终端。未传 endpoint_limit 时保持旧行为。
	tree.TotalEndpoints = len(tree.Endpoints)
	if endpointLimit := queryInt(r, "endpoint_limit", 0, 200); endpointLimit > 0 {
		offset := queryInt(r, "endpoint_offset", 0, 0)
		if offset > len(tree.Endpoints) {
			offset = len(tree.Endpoints)
		}
		end := offset + endpointLimit
		if end > len(tree.Endpoints) {
			end = len(tree.Endpoints)
		}
		tree.Endpoints = tree.Endpoints[offset:end]
	}
	// Same projection boundary as the session list: titles are prompt excerpts
	// and stay behind runtime:read_sensitive.
	if p.hasPermission(identity.PermRuntimeReadSensitive) {
		tree = s.attachSessionTreeTitles(r.Context(), p.User.OrganizationID, tree)
	}
	writeJSON(w, http.StatusOK, tree)
}

func (s *server) handleGetSessionTrace(w http.ResponseWriter, r *http.Request) {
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
	// Trace is queried from persisted events and policy decisions; an empty
	// list means no events have been received for this session, not "safe".
	events, err := s.runtime.SessionEvents(r.Context(), p.User.OrganizationID, sess.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询会话事件失败")
		return
	}
	decisions, err := s.runtime.SessionDecisions(r.Context(), p.User.OrganizationID, sess.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询策略决定失败")
		return
	}
	if events == nil {
		events = []runtime.StoredEvent{}
	}
	// Event bodies and tool payloads are sensitive. Users without
	// runtime:read_sensitive only receive structural fields.
	sensitive := p.hasPermission(identity.PermRuntimeReadSensitive)
	events = runtime.ProjectEvents(events, sensitive)
	if decisions == nil {
		decisions = []runtime.Decision{}
	}
	runs, err := s.runtime.SessionRuns(r.Context(), p.User.OrganizationID, sess.ID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询会话 run 失败")
		return
	}
	if runs == nil {
		runs = []runtime.SessionRun{}
	}
	// Span semantics are product-specific. Unknown products yield no spans and
	// the UI falls back to the raw event timeline. Spans are always derived
	// from the full event history; only the event list is windowed.
	profiles := runtime.ProfilesFor(sess.AgentProduct)
	spans := runtime.BuildSpansFor(profiles, sess.Status, sess.ID, events, decisions)

	eventTotal := len(events)
	eventLimit := 1000
	if raw := r.URL.Query().Get("event_limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			eventLimit = n
		}
	}
	truncated := false
	if eventLimit > 0 && len(events) > eventLimit {
		events = events[len(events)-eventLimit:]
		truncated = true
	}
	if r.URL.Query().Get("include") != "full" {
		for i := range events {
			events[i].NativePayload = nil
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"session":             sess,
		"runs":                runs,
		"spans":               spans,
		"events":              events,
		"event_total":         eventTotal,
		"events_truncated":    truncated,
		"policy_decisions":    decisions,
		"trace_profiles":      profiles,
		"interval_profile_id": runtime.IntervalProfileID(profiles, events),
	})
}

// handleGetSessionEvent returns a single event body for users allowed to see
// sensitive fields. The trace endpoint returns metadata only by default.
func (s *server) handleGetSessionEvent(w http.ResponseWriter, r *http.Request) {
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
	event, err := s.runtime.SessionEvent(r.Context(), p.User.OrganizationID, sess.ID, r.PathValue("eventID"))
	if err != nil {
		if errors.Is(err, runtime.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "事件不存在")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询事件失败")
		return
	}
	sensitive := p.hasPermission(identity.PermRuntimeReadSensitive)
	projected := runtime.ProjectEvents([]runtime.StoredEvent{event}, sensitive)
	writeJSON(w, http.StatusOK, projected[0])
}

// handleSessionStream emits runtime events as Server-Sent Events. It is a
// polling bridge so the API server needs no in-memory pub/sub yet.
func (s *server) handleSessionStream(w http.ResponseWriter, r *http.Request) {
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
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, r, http.StatusInternalServerError, "stream_unsupported", "当前服务不支持流式响应")
		return
	}
	sensitive := p.hasPermission(identity.PermRuntimeReadSensitive)

	// 游标优先级固定：浏览器重连的 Last-Event-ID > 显式 cursor > 旧 after/seq。
	// 游标只表示“看到哪一条”；组织边界来自认证主体，token 里的 Session 必须
	// 与请求一致，否则拒绝。
	var after time.Time
	var sequence int64
	var storageID string
	cursorSupplied := false
	lastEventID := r.Header.Get("Last-Event-ID")
	cursorToken := r.URL.Query().Get("cursor")
	switch {
	case lastEventID != "":
		if isDigits(lastEventID) {
			// 旧客户端把 sequence 当 SSE id：保留旧语义，仅在该序列之后续传。
			if n, err := strconv.ParseInt(lastEventID, 10, 64); err == nil && n >= 0 {
				sequence = n
				cursorSupplied = true
			}
		} else if cursor, err := runtime.DecodeSessionCursor(lastEventID, sess.ID); err == nil {
			after = cursor.Time()
			sequence = cursor.Seq
			storageID = cursor.ID
			cursorSupplied = true
		} else {
			writeError(w, r, http.StatusBadRequest, "cursor_invalid", "Last-Event-ID 不是本会话的有效游标")
			return
		}
	case cursorToken != "":
		cursor, err := runtime.DecodeSessionCursor(cursorToken, sess.ID)
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "cursor_invalid", "cursor 不是本会话的有效游标")
			return
		}
		after = cursor.Time()
		sequence = cursor.Seq
		storageID = cursor.ID
		cursorSupplied = true
	default:
		if raw := r.URL.Query().Get("after"); raw != "" {
			if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
				after = t
			}
		}
		if raw := r.URL.Query().Get("seq"); raw != "" {
			if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
				sequence = n
			}
		}
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	// 锚点被保留期清理后，增量续传会静默跳过缺口；显式要求客户端完整重查。
	if cursorSupplied && storageID != "" {
		exists, err := s.runtime.SessionCursorAnchorExists(r.Context(), p.User.OrganizationID, sess.ID, after, sequence, storageID)
		if err != nil {
			return
		}
		if !exists {
			fmt.Fprint(w, "event: cursor_expired\ndata: {}\n\n")
			flusher.Flush()
			return
		}
	}

	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		// 每轮重新读取 Session 状态：建连后的结束/恢复必须反映到本轮，
		// 不能继续用建连时的快照判断是否发 end。
		current, err := s.runtime.GetAgentSession(r.Context(), p.User.OrganizationID, sess.ID)
		if err != nil {
			return
		}
		events, err := s.runtime.SessionEventsAfterCursor(r.Context(), p.User.OrganizationID, sess.ID, after, sequence, storageID, 200)
		if err != nil {
			return
		}
		events = runtime.ProjectEvents(events, sensitive)
		for i := range events {
			events[i].NativePayload = nil
			data, err := json.Marshal(events[i])
			if err != nil {
				continue
			}
			cursor, err := runtime.EncodeSessionCursor(sess.ID, events[i].ObservedAt, events[i].Sequence, events[i].StorageID)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "id: %s\nevent: runtime-event\ndata: %s\n\n", cursor, data)
			after = events[i].ObservedAt
			sequence = events[i].Sequence
			storageID = events[i].StorageID
		}
		flusher.Flush()
		if current.Status == runtime.SessionEnded && len(events) == 0 {
			fmt.Fprint(w, "event: end\ndata: {}\n\n")
			flusher.Flush()
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
	}
}

// isDigits reports whether a legacy SSE id is a plain sequence number.
func isDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func (s *server) handleListActions(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	filter := runtime.ActionListFilter{Cursor: r.URL.Query().Get("cursor"), Limit: parseLimit(r)}
	actions, next, err := s.runtime.ListActions(r.Context(), p.User.OrganizationID, filter)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询操作失败")
		return
	}
	if actions == nil {
		actions = []runtime.Action{}
	}
	writeList(w, actions, next)
}

type killSwitchRequest struct {
	TargetType     string            `json:"target_type"`
	TargetID       string            `json:"target_id"`
	Product        string            `json:"product"`
	Parameters     map[string]string `json:"parameters"`
	Reason         string            `json:"reason"`
	IdempotencyKey string            `json:"idempotency_key"`
}

type killSwitchBatchResponse struct {
	Batch   runtime.ActionBatch `json:"batch"`
	Actions []runtime.Action    `json:"actions"`
}

func isBatchKillTarget(targetType string) bool {
	switch targetType {
	case runtime.TargetTypeEndpointGroup, runtime.TargetTypeDeviceGroup:
		return true
	default:
		return false
	}
}

// handleIssueKillSwitch 走 ActionService 的目标解析/授权链路。单目标
// （endpoint/session/agent）返回一个 action；组目标展开为批次与逐端点子
// action。权限与审计保持既有 actions:issue / action.kill_switch 语义。
func (s *server) handleIssueKillSwitch(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	if s.actions == nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "动作服务不可用")
		return
	}
	var req killSwitchRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON 或包含未知字段")
		return
	}
	req.TargetType = strings.TrimSpace(req.TargetType)
	req.TargetID = strings.TrimSpace(req.TargetID)
	req.IdempotencyKey = strings.TrimSpace(req.IdempotencyKey)
	if req.TargetType == "" || req.TargetID == "" || req.IdempotencyKey == "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少必填字段")
		return
	}
	switch req.TargetType {
	case runtime.TargetTypeEndpoint, runtime.TargetTypeSession, runtime.TargetTypeAgent,
		runtime.TargetTypeEndpointGroup, runtime.TargetTypeDeviceGroup:
	default:
		writeError(w, r, http.StatusBadRequest, "invalid_target_type",
			"target_type 需要为 endpoint、session、agent、endpoint_group 或 device_group")
		return
	}
	params := make(map[string]string, len(req.Parameters)+1)
	for key, value := range req.Parameters {
		params[key] = value
	}
	if product := strings.TrimSpace(req.Product); product != "" {
		params["product"] = product
	}
	intent := runtime.ActionIntent{
		Type:           "kill_switch",
		TargetType:     req.TargetType,
		TargetID:       req.TargetID,
		Parameters:     params,
		Reason:         req.Reason,
		IdempotencyKey: req.IdempotencyKey,
		RequestedBy:    p.User.ID,
	}
	if isBatchKillTarget(req.TargetType) {
		result, err := s.actions.CreateBatch(r.Context(), authorizationPrincipal(p), intent)
		if err != nil {
			s.writeActionError(w, r, err)
			return
		}
		out := killSwitchBatchResponse{
			Batch:   result.Batch,
			Actions: result.Actions,
		}
		writeJSON(w, http.StatusAccepted, out)
		s.recordAudit(r, "action.kill_switch", req.TargetType, req.TargetID, "requested", nil)
		return
	}
	result, err := s.actions.Create(r.Context(), authorizationPrincipal(p), intent)
	if err != nil {
		s.writeActionError(w, r, err)
		return
	}
	// Single-target responses keep the frozen Action schema shape.
	writeJSON(w, http.StatusAccepted, result.Action)
	s.recordAudit(r, "action.kill_switch", req.TargetType, req.TargetID, "requested", nil)
}
