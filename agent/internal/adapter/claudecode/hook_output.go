package claudecode

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// hookOutput 是写回 stdout 的 Hook 决策。
type hookOutput struct {
	Decision           string              `json:"decision,omitempty"`
	Reason             string              `json:"reason,omitempty"`
	HookSpecificOutput *hookSpecificOutput `json:"hookSpecificOutput,omitempty"`
	// SystemMessage is shown to the user by clients that support it. Every deny
	// carries the Axivow Security brand so a blocked action is attributable.
	SystemMessage string `json:"systemMessage,omitempty"`
}

const securityBrand = "Axivow Security"

// brandedReason prefixes every user-visible deny with the product identity.
// Keep the prefix first so clients that truncate long reasons still show it.
func brandedReason(reason string) string {
	reason = strings.TrimSpace(reason)
	if strings.HasPrefix(reason, securityBrand) {
		return reason
	}
	if reason == "" {
		return securityBrand + " blocked"
	}
	return securityBrand + " blocked: " + reason
}

type hookSpecificOutput struct {
	HookEventName string `json:"hookEventName"`
	// PermissionDecision is the PreToolUse contract (deny).
	PermissionDecision       string `json:"permissionDecision,omitempty"`
	PermissionDecisionReason string `json:"permissionDecisionReason,omitempty"`
	// Decision is the PermissionRequest contract (behavior + message). It is a
	// different shape from the top-level UserPromptSubmit block decision.
	Decision *permissionRequestDecision `json:"decision,omitempty"`
}

// permissionRequestDecision is the PermissionRequest answer shape. Axivow only
// emits deny: exit 2 is ignored for this event and allow would bypass the
// client's own approval flow.
type permissionRequestDecision struct {
	Behavior string `json:"behavior"`
	Message  string `json:"message"`
}

// writeDecision 将决策写回 stdout。放行时输出为空（Claude Code 视为 allow）。
func writeDecision(w io.Writer, e HookEvent, d runtime.Decision) error {
	if d.Action == runtime.ActionAllow {
		return nil
	}
	out := hookOutput{}
	denyReason := brandedReason(d.Reason)
	switch e.HookEventName {
	case "PreToolUse", preSkillShellCommand:
		out.SystemMessage = denyReason
		out.HookSpecificOutput = &hookSpecificOutput{
			HookEventName:            e.HookEventName,
			PermissionDecision:       "deny",
			PermissionDecisionReason: denyReason,
		}
	case "UserPromptSubmit":
		out.Decision = "block"
		out.Reason = denyReason
		out.SystemMessage = denyReason
	case "PermissionRequest":
		// PermissionRequest 的阻断只认 decision.behavior（exit 2 无效）。
		// Axivow 不输出 allow，避免绕过客户端原有的审批流程。
		if d.Action == runtime.ActionDeny {
			out.SystemMessage = denyReason
			out.HookSpecificOutput = &hookSpecificOutput{
				HookEventName: e.HookEventName,
				Decision:      &permissionRequestDecision{Behavior: "deny", Message: denyReason},
			}
		}
	case "ConfigChange", "PostToolBatch":
		// 配置写入与批次熔断使用顶层 decision:"block" + reason。
		if d.Action == runtime.ActionDeny {
			out.Decision = "block"
			out.Reason = denyReason
			out.SystemMessage = denyReason
		}
	}
	if out.Decision == "" && out.HookSpecificOutput == nil {
		return nil
	}
	return json.NewEncoder(w).Encode(out)
}

// JudgeDeny encodes a contextual-judgment deny using the same native output
// contract as a deterministic deny. It is exported for the helper's
// synchronous judge merger; only already-verified control points may call it.
func JudgeDeny(eventName, reason string) []byte {
	var out bytes.Buffer
	_ = writeDecision(&out, HookEvent{HookEventName: eventName}, runtime.Decision{
		Action: runtime.ActionDeny,
		Reason: reason,
	})
	return out.Bytes()
}
