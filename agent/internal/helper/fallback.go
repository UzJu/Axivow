package helper

import (
	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// FailClosedFallback is used by the Hook CLI when the per-user helper is
// unavailable (stopped, crashed, timed out or --no-helper). The local adapter
// cannot see Backend ToolGrants, so it must not silently allow a high-risk tool
// just because the helper is down. It returns product-native deny bytes when:
//
//   - the session/agent is in the persisted block projection, or
//   - this is a tool control point for a non-read-only tool.
//
// Read-only tools and non-tool events return nil and may continue to the
// adapter's deterministic path. A missing block file means "no block"; an
// unreadable/corrupt file fails closed through persistentBlockDecision.
func FailClosedFallback(opts Options, product adapter.ProductID, payload []byte, instanceID string) []byte {
	envelope, raw := normalizePayload(payload)
	if len(raw) == 0 {
		return nil
	}
	if deny := persistentBlockDecision(opts, product, envelope, instanceID); len(deny) > 0 {
		return deny
	}
	if !toolAuthorizationEvents[envelope.EventName] {
		return nil
	}
	toolName, input := extractToolCall(raw)
	if toolName == "" {
		return nil
	}
	// MCP 来源必须保留：没有后端授权就没有放行依据，不能退回原生只读白名单。
	toolName = normalizeMCPToolName(raw, input, toolName)
	if isBuiltinReadOnlyTool(toolName) {
		return nil
	}
	return judgeDenyFor(product, envelope.EventName,
		"Axivow helper unavailable; high-risk tool denied (fail closed)")
}
