package helper

import (
	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// FailClosedFallback is used by the Hook CLI when the per-user helper is
// unavailable (stopped, crashed, timed out or --no-helper). It never denies
// before reading the local policy: the persisted block projection and the
// explicit fail_closed decision for a verified synchronous control point can
// produce a deny. Tool and data authorization were removed from the product,
// so the fallback no longer grants or denies tool calls by tool name.
func FailClosedFallback(opts Options, product adapter.ProductID, payload []byte, instanceID string) []byte {
	envelope, raw := normalizePayloadForProduct(payload, string(product))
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
	// Helper transport failures follow the same D1=C matrix as the helper:
	// observe/offline/no explicit fail_closed/observe-only event allows and
	// records a gap; an enforce policy with explicit fail_closed on a verified
	// synchronous control point denies with the product-native shape.
	trigger := opts.FallbackTrigger
	if trigger == "" || trigger == FailurePersistentBlock {
		trigger = FailureHelperUnavailable
	}
	outcome := DecideFailure(trigger, FailurePolicy{
		Observe:    PolicyObserve(policy),
		FailClosed: explicitFailClosed(opts, product),
		Offline:    opts.Offline,
		SyncEvent:  runtime.IsSynchronousEvent(string(product), envelope.EventName),
	})
	if outcome.GapReason != "" {
		recordDegradedGap(opts, product, envelope.EventName, envelope.SessionID, instanceID,
			outcome.GapReason, outcome.Detail)
	}
	if !outcome.Deny {
		return nil
	}
	deny := judgeDenyFor(product, envelope.EventName, outcome.Reason)
	if len(deny) == 0 {
		recordDegradedGap(opts, product, envelope.EventName, envelope.SessionID, instanceID,
			"fail_closed_deny_shape_unavailable", "该控制点没有可用的原生拒绝形状，未输出阻断决策")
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

func explicitFailClosed(opts Options, product adapter.ProductID) bool {
	if opts.FailClosed == nil {
		return false
	}
	return opts.FailClosed[product]
}
