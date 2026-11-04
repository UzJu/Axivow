package agentgrpc

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
	"github.com/UzJu/Axivow/backend/internal/runtime/memory"
)

const (
	defaultJudgeDeadline = 2 * time.Second
	maxJudgeDeadline     = 180 * time.Second
)

// syncMemoryReader is the optional bounded-memory capability used by the
// synchronous judge. A disabled organization returns memory.ErrDisabled and
// the judge keeps the Agent-provided event window.
type syncMemoryReader interface {
	SessionMemorySnapshotByNative(ctx context.Context, orgID, endpointID, osUserID, agentInstanceID, product, nativeSessionID string, limit int) (memory.Snapshot, string, error)
}

// JudgeRuntimeEvent evaluates one bounded event window synchronously. The
// caller must fall back to deterministic policy on any error; this RPC never
// returns a rule deny.
func (s *Server) JudgeRuntimeEvent(ctx context.Context, req *agentv1.JudgeRuntimeEventRequest) (*agentv1.JudgeRuntimeEventResponse, error) {
	auth, ok := authContextFrom(ctx)
	if !ok {
		return nil, status.Error(codes.Unauthenticated, "缺少 Agent 身份")
	}
	if req == nil || len(req.Events) == 0 {
		return nil, status.Error(codes.InvalidArgument, "研判请求没有事件")
	}
	if s.judgments == nil {
		return &agentv1.JudgeRuntimeEventResponse{
			Verdict: string(judgment.VerdictUndetermined), ErrorCode: "judgment_unavailable",
		}, nil
	}
	deadline := time.Now().Add(defaultJudgeDeadline)
	if req.DeadlineUnixNano > 0 {
		requested := time.Unix(0, req.DeadlineUnixNano)
		// The Agent may reserve a larger synchronous budget (for example when
		// an organization enables a measured model path). Honor it up to the
		// hard maximum; only a nearer deadline shortens the default.
		if requested.After(deadline) {
			deadline = requested
		}
	}
	if max := time.Now().Add(maxJudgeDeadline); deadline.After(max) {
		deadline = max
	}
	judgeCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	events := storedEventsFromJudgeRequest(req)
	if len(events) == 0 {
		return nil, status.Error(codes.InvalidArgument, "研判事件无法解析")
	}
	currentEventID := strings.TrimSpace(req.CurrentEventId)
	if currentEventID == "" {
		currentEventID = events[len(events)-1].EventID
	}
	events = s.enrichJudgeWindow(ctx, auth, req, events)
	alert := syntheticAlert(auth, req, events, currentEventID)
	runner := s.judgments.ForOrganization(judgeCtx, auth.Installation.OrganizationID)
	var result judgment.Judgment
	usedSemantic := false
	if semantic, ok := runner.EvaluateSemantic(judgeCtx, alert, events, currentEventID,
		req.PolicyVersion, runner.Config.Shadow); ok {
		result = semantic
		usedSemantic = true
	} else {
		result = runner.Evaluate(judgeCtx, alert, events, currentEventID,
			judgment.TriggerPolicyDecision, req.PolicyVersion, runner.Config.Shadow)
	}
	// If the organization has memory enabled and the native session is already
	// known, use the bounded snapshot instead of only the small Agent window.
	// The current event is still taken verbatim from the request; projections
	// are never turned into synthetic evidence.
	if !usedSemantic {
		if reader, ok := s.runtime.(syncMemoryReader); ok {
			current, nativeSession, osUserID, instanceID, product := currentJudgeContext(req, events, currentEventID)
			if current.EventID != "" && nativeSession != "" {
				snapshot, internalSessionID, memErr := reader.SessionMemorySnapshotByNative(judgeCtx,
					auth.Installation.OrganizationID, auth.Installation.EndpointID,
					osUserID, instanceID, product, nativeSession, runner.Config.RecentWindowEvents)
				if memErr != nil && s.logger != nil {
					s.logger.Warn("同步研判记忆不可用", "native_session", nativeSession, "error", memErr)
				}
				if memErr == nil {
					if internalSessionID != "" {
						// The request carries the product-native session. Persisted
						// judgments and alerts use the internal agent_sessions id.
						alert.Scope.RuntimeSessionID = internalSessionID
					}
					maxTokens := runner.Config.SessionMemoryMaxInputTokens
					if maxTokens <= 0 {
						maxTokens = runner.Config.MaxInputTokens
					}
					bundle, buildErr := judgment.BuildContextFromMemory(alert, current, snapshot, judgment.ContextOptions{
						DataPolicy:         runner.Config.DataPolicy,
						MaxEvents:          runner.Config.MaxEvents,
						MaxInputTokens:     maxTokens,
						RecentWindowEvents: runner.Config.RecentWindowEvents,
						RelevanceLimit:     runner.Config.RelevanceLimit,
					})
					if buildErr == nil {
						result = runner.EvaluateBundle(judgeCtx, alert, bundle, currentEventID,
							judgment.TriggerPolicyDecision, req.PolicyVersion, runner.Config.Shadow)
					}
				}
			}
		}
	}
	// Persist after the model deadline with a short detached budget: a model
	// that returns near its deadline must not lose the judgment row.
	saveCtx, saveCancel := context.WithTimeout(context.WithoutCancel(judgeCtx), 5*time.Second)
	saved, saveErr := runner.Store.SaveDirect(saveCtx, result)
	saveCancel()
	if saveErr == nil {
		result = saved
	} else if s.logger != nil {
		s.logger.Warn("保存同步研判失败", "event_id", result.EventID, "session_id", result.SessionID, "error", saveErr)
	}
	resp := &agentv1.JudgeRuntimeEventResponse{
		JudgmentId:        result.ID,
		Verdict:           string(result.Verdict),
		RiskScore:         int32(result.RiskScore),
		Confidence:        result.Confidence,
		Categories:        result.Categories,
		Rationale:         result.Rationale,
		RecommendedAction: result.RecommendedAction,
		ErrorCode:         result.ErrorCode,
		LatencyMs:         result.LatencyMS,
		ModelProfile:      result.ModelProfile,
		PromptVersion:     result.PromptVersion,
		AlertId:           result.AlertID,
		EffectiveAction:   result.EffectiveAction,
		Enforceable:       result.Enforceable,
		Shadow:            result.Shadow,
		SemanticsVersion:  result.SemanticsVersion,
	}
	for _, item := range result.Evidence {
		resp.Evidence = append(resp.Evidence, &agentv1.JudgeEvidence{EventId: item.EventID, Quote: item.Quote})
	}
	return resp, nil
}

func (s *Server) enrichJudgeWindow(ctx context.Context, auth authContext, req *agentv1.JudgeRuntimeEventRequest, current []runtime.StoredEvent) []runtime.StoredEvent {
	reader, ok := s.runtime.(interface {
		SessionEventsByNative(context.Context, string, string, string, string, string, string) ([]runtime.StoredEvent, error)
	})
	if !ok || len(req.Events) == 0 {
		return current
	}
	first := req.Events[0]
	nativeSession := first.NativeSessionId
	if nativeSession == "" {
		nativeSession = first.SessionId
	}
	if nativeSession == "" {
		return current
	}
	history, err := reader.SessionEventsByNative(ctx, auth.Installation.OrganizationID,
		auth.Installation.EndpointID, first.OsUserId, first.AgentInstanceId,
		first.AgentProduct, nativeSession)
	if err != nil || len(history) == 0 {
		return current
	}
	seen := make(map[string]bool, len(current))
	for _, event := range current {
		seen[event.EventID] = true
	}
	out := make([]runtime.StoredEvent, 0, len(history)+len(current))
	for _, event := range history {
		if !seen[event.EventID] {
			out = append(out, event)
			seen[event.EventID] = true
		}
	}
	out = append(out, current...)
	return out
}

func storedEventsFromJudgeRequest(req *agentv1.JudgeRuntimeEventRequest) []runtime.StoredEvent {
	out := make([]runtime.StoredEvent, 0, len(req.Events))
	for _, event := range req.Events {
		if event == nil || event.EventId == "" {
			continue
		}
		var normalized []byte
		if event.NormalizedFields != nil {
			normalized, _ = json.Marshal(sanitizeValue(event.NormalizedFields.AsMap()))
		}
		out = append(out, runtime.StoredEvent{
			EventID:             event.EventId,
			Sequence:            int64(event.Sequence),
			AgentProduct:        event.AgentProduct,
			ProductVersion:      event.ProductVersion,
			AdapterVersion:      event.AdapterVersion,
			Surface:             event.Surface,
			NativeEventName:     event.NativeEventName,
			NativeSchemaVersion: event.NativeSchemaVersion,
			Normalized:          normalized,
			ObservedAt:          time.Unix(0, event.ObservedAtUnixNano),
			SessionRunID:        event.SessionRunId,
			NativeToolID:        event.NativeToolId,
			NativeAgentID:       event.NativeAgentId,
			FieldCoverage:       fieldCoverageJSON(event.FieldCoverage),
			AssetID:             event.AssetId,
			AssetVersionID:      event.AssetVersionId,
			AssetLinkSource:     event.AssetLinkSource,
		})
	}
	return out
}

// currentJudgeContext returns the current stored event plus the native session
// fields needed to resolve memory. StoredEvent intentionally does not carry
// endpoint/user/instance scope, so those come from the request envelope.
func currentJudgeContext(req *agentv1.JudgeRuntimeEventRequest, events []runtime.StoredEvent, currentEventID string) (runtime.StoredEvent, string, string, string, string) {
	nativeSession, osUser, instanceID, product := "", "", "", ""
	for _, event := range req.Events {
		if event == nil || event.EventId != currentEventID {
			continue
		}
		nativeSession = event.NativeSessionId
		if nativeSession == "" {
			nativeSession = event.SessionId
		}
		osUser = event.OsUserId
		instanceID = event.AgentInstanceId
		product = event.AgentProduct
		break
	}
	for _, event := range events {
		if event.EventID == currentEventID {
			return event, nativeSession, osUser, instanceID, product
		}
	}
	return runtime.StoredEvent{}, nativeSession, osUser, instanceID, product
}

func syntheticAlert(auth authContext, req *agentv1.JudgeRuntimeEventRequest, events []runtime.StoredEvent, currentEventID string) runtime.Alert {
	sessionID := ""
	product := ""
	for _, event := range events {
		if product == "" {
			product = event.AgentProduct
		}
	}
	for _, event := range req.Events {
		if event != nil && event.EventId == currentEventID {
			sessionID = event.NativeSessionId
			if sessionID == "" {
				sessionID = event.SessionId
			}
			break
		}
	}
	return runtime.Alert{
		OrganizationID: auth.Installation.OrganizationID,
		RuleID:         req.RuleId,
		ControlPoint:   req.ControlPoint,
		DecisionAction: "would_block",
		Scope: runtime.AlertScope{
			EndpointID:       auth.Installation.EndpointID,
			RuntimeSessionID: sessionID,
			AgentProduct:     product,
		},
	}
}
