package httptransport

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/approval"
	"github.com/UzJu/Axivow/backend/internal/authorization"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

const maxActionIntentExpiresSeconds = 86400
const minActionIntentExpiresSeconds = 30

type actionIntentCreateJSON struct {
	Action             string            `json:"action"`
	TargetType         string            `json:"target_type"`
	TargetID           string            `json:"target_id"`
	Product            string            `json:"product"`
	Reason             string            `json:"reason"`
	ReasonCode         string            `json:"reason_code"`
	Parameters         map[string]string `json:"parameters"`
	RequiredCapability string            `json:"required_capability"`
	IdempotencyKey     string            `json:"idempotency_key"`
	ExpiresInSeconds   int               `json:"expires_in_seconds"`
	BreakGlass         bool              `json:"break_glass"`
}

type actionCancelJSON struct {
	Reason         string `json:"reason"`
	IdempotencyKey string `json:"idempotency_key"`
}

type actionRecoverJSON struct {
	Reason         string `json:"reason"`
	IdempotencyKey string `json:"idempotency_key"`
}

// actionIntentJSON 对齐 OpenAPI ControlActionIntent。state 是规范状态机
// 词汇；command_id 在当前模型中就是 action id。
type actionIntentJSON struct {
	ID                     string                         `json:"id"`
	OrganizationID         string                         `json:"organization_id,omitempty"`
	Action                 string                         `json:"action"`
	TargetType             string                         `json:"target_type"`
	TargetID               string                         `json:"target_id"`
	Reason                 string                         `json:"reason,omitempty"`
	Parameters             map[string]string              `json:"parameters,omitempty"`
	ParamsHash             string                         `json:"params_hash,omitempty"`
	IntentHash             string                         `json:"intent_hash,omitempty"`
	RequiredCapability     string                         `json:"required_capability,omitempty"`
	State                  string                         `json:"state"`
	ApprovalRequestID      string                         `json:"approval_request_id,omitempty"`
	ApprovalGrantID        string                         `json:"approval_grant_id,omitempty"`
	CommandID              string                         `json:"command_id,omitempty"`
	ParentBatchID          string                         `json:"parent_batch_id,omitempty"`
	IdempotencyKey         string                         `json:"idempotency_key,omitempty"`
	CreatedBy              string                         `json:"created_by,omitempty"`
	CreatedAt              time.Time                      `json:"created_at"`
	ExpiresAt              *time.Time                     `json:"expires_at,omitempty"`
	CompletedAt            *time.Time                     `json:"completed_at,omitempty"`
	Events                 []actionEventJSON              `json:"events,omitempty"`
	UninstallTarget        *runtime.UninstallReportTarget `json:"uninstall_target,omitempty"`
	UninstallPendingReboot bool                           `json:"uninstall_pending_reboot,omitempty"`
}

type actionEventJSON struct {
	ID                string         `json:"id"`
	ActionID          string         `json:"action_id"`
	Seq               int64          `json:"seq"`
	State             string         `json:"state"`
	Outcome           string         `json:"outcome,omitempty"`
	Source            string         `json:"source,omitempty"`
	ActorType         string         `json:"actor_type,omitempty"`
	ActorID           string         `json:"actor_id,omitempty"`
	Reason            string         `json:"reason,omitempty"`
	OccurredAt        time.Time      `json:"occurred_at"`
	UninstallEvidence map[string]any `json:"uninstall_evidence,omitempty"`
}

type actionCreateResponse struct {
	Action          actionIntentJSON     `json:"action"`
	ApprovalRequest *approvalRequestJSON `json:"approval_request,omitempty"`
}

func actionIntentResponse(action runtime.Action) actionIntentJSON {
	out := actionIntentJSON{
		ID:                 action.ID,
		OrganizationID:     action.OrganizationID,
		Action:             action.Type,
		TargetType:         action.TargetType,
		TargetID:           action.TargetID,
		Reason:             action.Reason,
		Parameters:         action.Parameters,
		IntentHash:         action.IntentHash,
		RequiredCapability: action.RequiredCapability,
		State:              string(runtime.CanonicalActionStatus(action.Status)),
		ApprovalRequestID:  action.ApprovalRequestID,
		ApprovalGrantID:    action.ApprovalGrantID,
		CommandID:          action.ID,
		ParentBatchID:      action.ParentBatchID,
		IdempotencyKey:     action.IdempotencyKey,
		CreatedBy:          action.CreatedByActorID,
		CreatedAt:          action.CreatedAt,
		ExpiresAt:          action.ExpiresAt,
		CompletedAt:        action.CompletedAt,
	}
	if hash, err := runtime.ParametersHash(action.Parameters); err == nil {
		out.ParamsHash = hash
	}
	return out
}

func actionEventResponse(event runtime.ActionEvent) actionEventJSON {
	source := "system"
	switch event.ActorType {
	case "user":
		source = "http"
	case "agent":
		source = "agent_grpc"
	}
	var uninstallEvidence map[string]any
	switch event.EventType {
	case runtime.UninstallOperatorReportEvent, runtime.UninstallCredentialRevokedEvent:
		uninstallEvidence = event.Payload
	case runtime.UninstallLegacyReclassifiedEvent:
		uninstallEvidence = map[string]any{"source": event.Payload["source"], "legacy_uninstall_status": event.Payload["legacy_uninstall_status"]}
	}
	return actionEventJSON{
		UninstallEvidence: uninstallEvidence,
		ID:                strconv.FormatInt(event.ID, 10),
		ActionID:          event.ActionID,
		Seq:               event.Seq,
		State:             string(runtime.CanonicalActionStatus(event.ToStatus)),
		Outcome:           event.EventType,
		Source:            source,
		ActorType:         event.ActorType,
		ActorID:           event.ActorID,
		Reason:            event.Reason,
		OccurredAt:        event.CreatedAt,
	}
}

func (s *server) handleActionCreate(w http.ResponseWriter, r *http.Request) {
	if s.actions == nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "动作服务不可用")
		return
	}
	p, _ := principalFrom(r.Context())
	var body actionIntentCreateJSON
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体需要是合法 JSON 且不能包含未知字段")
		return
	}
	if body.BreakGlass {
		writeError(w, r, http.StatusBadRequest, "break_glass_unsupported", "break_glass 需要独立审计流程，当前未启用")
		return
	}
	var expiresAt *time.Time
	if body.ExpiresInSeconds != 0 {
		if body.ExpiresInSeconds < minActionIntentExpiresSeconds || body.ExpiresInSeconds > maxActionIntentExpiresSeconds {
			writeError(w, r, http.StatusBadRequest, "invalid_request", "expires_in_seconds 需要在 30 到 86400 之间")
			return
		}
		expiry := time.Now().UTC().Add(time.Duration(body.ExpiresInSeconds) * time.Second)
		expiresAt = &expiry
	}
	intent := runtime.ActionIntent{
		Type:           body.Action,
		TargetType:     body.TargetType,
		TargetID:       body.TargetID,
		Parameters:     body.Parameters,
		Reason:         body.Reason,
		IdempotencyKey: body.IdempotencyKey,
		ExpiresAt:      expiresAt,
		RequestedBy:    p.User.ID,
	}
	result, err := s.actions.Create(r.Context(), authorizationPrincipal(p), intent)
	if err != nil {
		s.writeActionError(w, r, err)
		return
	}
	out := actionCreateResponse{Action: actionIntentResponse(result.Action)}
	if result.ApprovalRequest != nil {
		request := approvalRequestResponse(*result.ApprovalRequest)
		out.ApprovalRequest = &request
		if out.Action.ApprovalRequestID == "" {
			out.Action.ApprovalRequestID = request.ID
		}
	}
	writeJSON(w, http.StatusAccepted, out)
}

func (s *server) handleActionList(w http.ResponseWriter, r *http.Request) {
	if s.actions == nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "动作服务不可用")
		return
	}
	p, _ := principalFrom(r.Context())
	q := r.URL.Query()
	statuses := make([]runtime.ActionStatus, 0, len(q["status"]))
	for _, raw := range q["status"] {
		raw = strings.TrimSpace(raw)
		if raw != "" {
			statuses = append(statuses, runtime.ActionStatus(raw))
		}
	}
	filter := runtime.ActionListFilter{
		Statuses:          statuses,
		Type:              strings.TrimSpace(q.Get("type")),
		TargetType:        strings.TrimSpace(q.Get("target_type")),
		TargetID:          strings.TrimSpace(q.Get("target_id")),
		ApprovalRequestID: strings.TrimSpace(q.Get("approval_request_id")),
		CommandID:         strings.TrimSpace(q.Get("command_id")),
		Cursor:            q.Get("cursor"),
		Limit:             parseLimit(r),
	}
	actions, next, err := s.actions.List(r.Context(), p.User.OrganizationID, filter)
	if err != nil {
		s.writeActionError(w, r, err)
		return
	}
	items := make([]actionIntentJSON, 0, len(actions))
	for _, action := range actions {
		items = append(items, actionIntentResponse(action))
	}
	writeList(w, items, next)
}

func (s *server) handleActionGet(w http.ResponseWriter, r *http.Request) {
	if s.actions == nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "动作服务不可用")
		return
	}
	p, _ := principalFrom(r.Context())
	action, events, err := s.actions.Get(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		s.writeActionError(w, r, err)
		return
	}
	out := actionIntentResponse(action)
	if action.Type == "uninstall" && action.TargetType == "endpoint" {
		out.UninstallPendingReboot = action.ResultEvidence["pending_reboot"] == true
		if store, ok := s.runtime.(uninstallOperatorStore); ok {
			target, err := store.GetUninstallVerificationTarget(r.Context(), p.User.OrganizationID, action.ID, action.TargetID)
			if err != nil && !errors.Is(err, runtime.ErrNotFound) {
				s.writeActionError(w, r, err)
				return
			}
			if err == nil {
				out.UninstallTarget = &target
			}
		}
	}
	out.Events = make([]actionEventJSON, 0, len(events))
	for _, event := range events {
		out.Events = append(out.Events, actionEventResponse(event))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) handleActionCancel(w http.ResponseWriter, r *http.Request) {
	if s.actions == nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "动作服务不可用")
		return
	}
	p, _ := principalFrom(r.Context())
	var body actionCancelJSON
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体需要是合法 JSON 且不能包含未知字段")
		return
	}
	action, err := s.actions.Cancel(r.Context(), authorizationPrincipal(p), r.PathValue("id"), body.Reason)
	if err != nil {
		s.writeActionError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, actionIntentResponse(action))
}

// handleRecoverAction creates a real recover command via ActionService.Recover.
// It never rewrites the original action to recovered: the original only moves
// to recovery_requested here and reaches recovered after an Agent confirmation.
func (s *server) handleRecoverAction(w http.ResponseWriter, r *http.Request) {
	if s.actions == nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "动作服务不可用")
		return
	}
	p, _ := principalFrom(r.Context())
	var body actionRecoverJSON
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体需要是合法 JSON 且不能包含未知字段")
		return
	}
	result, err := s.actions.Recover(r.Context(), authorizationPrincipal(p), r.PathValue("id"), body.Reason, body.IdempotencyKey)
	if err != nil {
		s.writeActionError(w, r, err)
		return
	}
	out := actionCreateResponse{Action: actionIntentResponse(result.Action)}
	if result.ApprovalRequest != nil {
		request := approvalRequestResponse(*result.ApprovalRequest)
		out.ApprovalRequest = &request
		if out.Action.ApprovalRequestID == "" {
			out.Action.ApprovalRequestID = request.ID
		}
	}
	writeJSON(w, http.StatusAccepted, out)
}

func authorizationPrincipal(p principal) authorization.Principal {
	return authorization.Principal{
		Kind:   authorization.PrincipalUser,
		OrgID:  p.User.OrganizationID,
		UserID: p.User.ID,
		Role:   p.User.Role,
	}
}

// writeActionError 把授权/审批/状态机哨兵映射为稳定的 HTTP 语义。
func (s *server) writeActionError(w http.ResponseWriter, r *http.Request, err error) {
	var denied *runtime.ActionDeniedError
	switch {
	case errors.As(err, &denied):
		code := denied.ReasonCode
		if code == "" {
			code = "denied"
		}
		writeError(w, r, http.StatusForbidden, code, "授权判定拒绝了该动作")
	case errors.Is(err, runtime.ErrInvalidIntent):
		writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, runtime.ErrDuplicateAction):
		writeError(w, r, http.StatusConflict, "idempotency_conflict", "idempotency_key 已被使用")
	case errors.Is(err, runtime.ErrActionTerminal):
		writeError(w, r, http.StatusConflict, "action_terminal", "动作已处于终态或执行中，不能取消")
	case errors.Is(err, runtime.ErrInvalidActionTransition), errors.Is(err, runtime.ErrActionStateConflict):
		writeError(w, r, http.StatusConflict, "action_conflict", "动作状态已变化，不能应用该操作")
	case errors.Is(err, runtime.ErrInvalidCursor):
		writeError(w, r, http.StatusBadRequest, "invalid_cursor", "分页游标无效")
	case errors.Is(err, runtime.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "not_found", "动作不存在")
	case errors.Is(err, approval.ErrDuplicatePending):
		writeError(w, r, http.StatusConflict, "approval_exists", "同一参数已有待审批申请")
	case errors.Is(err, approval.ErrInvalidInput):
		writeError(w, r, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, approval.ErrRequestExpired), errors.Is(err, approval.ErrAlreadyDecided):
		writeError(w, r, http.StatusConflict, "approval_conflict", "审批申请已过期或已处理")
	default:
		if s.logger != nil {
			s.logger.Error("动作操作失败", "error", err, "method", r.Method, "path", r.URL.Path)
		}
		writeError(w, r, http.StatusInternalServerError, "internal_error", "动作操作失败")
	}
}
