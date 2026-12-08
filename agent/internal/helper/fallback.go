package helper

import (
	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// FailClosedFallback is used by the Hook CLI when the per-user helper is
// unavailable (stopped, crashed, timed out or --no-helper). It never denies
// before reading the local policy: only the persisted block projection can
// produce a deny. Tool and data authorization were removed from the product,
// so the fallback no longer grants or denies tool calls by tool name.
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
	// 工具与数据授权已从产品移除：helper 不可用时不再按工具授权失败策略
	// 拒绝工具调用，也不依据工具名放行或阻断。这里只保留持久阻断投影，
	// 其余情况由客户端按自身失败策略处理，并记录覆盖缺口。
	return nil
}
