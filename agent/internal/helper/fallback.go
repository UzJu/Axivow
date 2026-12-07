package helper

import (
	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// FailClosedFallback is used by the Hook CLI when the per-user helper is
// unavailable (stopped, crashed, timed out or --no-helper). It never denies
// before reading the local policy: the D1=C matrix decides between an explicit
// deny and an honest degraded allow.
//
// It returns product-native deny bytes only when:
//
//   - the session/agent is in the persisted block projection, or
//   - the local policy requires enforce, the control point is a verified
//     synchronous one and integrations.<product>.fail_closed is true.
//
// Observe policies, backend.offline, read-only tools and products without an
// explicit fail_closed always allow and record a coverage gap instead.
func FailClosedFallback(opts Options, product adapter.ProductID, payload []byte, instanceID string) []byte {
	envelope, raw := normalizePayload(payload)
	if len(raw) == 0 {
		return nil
	}
	if product == "antigravity" && !runtime.IsSynchronousEvent(string(product), envelope.EventName) {
		return nil
	}
	policy := runtime.LoadPolicyBundle(opts.PolicyPath)
	if deny := persistentBlockDecision(opts, product, envelope, instanceID, policy); len(deny) > 0 {
		recordDenyDecision(opts, DecisionAudit{
			Product:    product,
			EventName:  envelope.EventName,
			SessionID:  envelope.SessionID,
			InstanceID: instanceID,
			Reason:     persistentBlockMarker,
			Trigger:    FailurePersistentBlock,
		}, payload)
		return deny
	}
	if !toolAuthorizationEvents[envelope.EventName] {
		return nil
	}
	toolName, input := extractToolCall(raw)
	if toolName == "" {
		return nil
	}
	trigger := opts.FallbackTrigger
	if trigger == "" {
		trigger = FailureHelperUnavailable
	}
	failClosed := opts.FailClosed != nil && opts.FailClosed[product]
	syncEvent := runtime.IsSynchronousEvent(string(product), envelope.EventName)

	// MCP 来源必须保留：没有后端授权就没有放行依据，不能退回原生只读白名单。
	toolName = normalizeMCPToolName(raw, input, toolName)
	// MCP 调用在 helper 不可用时一律拒绝：名称不能证明无副作用。
	if isMCPToolIdentifier(toolName) {
		recordDegradedGap(opts, product, envelope.EventName, envelope.SessionID, instanceID,
			"mcp_authorization_unavailable_denied",
			"MCP 调用在 helper 不可用时拒绝（不按名称放行）")
		return judgeDenyFor(product, envelope.EventName, "tool authorization unavailable for MCP (fail closed)")
	}
	// 只读白名单工具在授权不可用时始终放行；记录缺口说明未取得后端判定。
	if isBuiltinReadOnlyTool(toolName) {
		recordDegradedGap(opts, product, envelope.EventName, envelope.SessionID, instanceID,
			trigger.String()+"_read_only_allowed",
			"内置只读工具在 helper 不可用时放行，未取得后端授权判定")
		return nil
	}

	outcome := DecideFailure(trigger, FailurePolicy{
		Observe:    PolicyObserve(policy),
		FailClosed: failClosed,
		Offline:    opts.Offline,
		SyncEvent:  syncEvent,
	})
	if outcome.Deny {
		deny := judgeDenyFor(product, envelope.EventName, outcome.Reason)
		if len(deny) == 0 {
			// 事件名未知或产品无法表达该事件的 deny：保持无意见并显式记缺口。
			recordDegradedGap(opts, product, envelope.EventName, envelope.SessionID, instanceID,
				"native_deny_shape_unavailable",
				"该产品/事件无法构造原生 deny，保持无意见并记录缺口")
			return nil
		}
		recordDenyDecision(opts, DecisionAudit{
			Product:       product,
			EventName:     envelope.EventName,
			SessionID:     envelope.SessionID,
			InstanceID:    instanceID,
			Reason:        outcome.Reason,
			PolicyVersion: policy.Version,
			Trigger:       trigger,
		}, payload)
		return deny
	}
	if outcome.GapReason != "" {
		recordDegradedGap(opts, product, envelope.EventName, envelope.SessionID, instanceID,
			outcome.GapReason, outcome.Detail)
	}
	return nil
}
