package openclaw

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/integration/ruleexec"
	"github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/runtime/rulepack"
)

// HandleHook evaluates one bridge envelope. Observation events always record to
// spool; only before_tool_call and before_agent_run can emit a block or rewrite.
// Malformed input is recorded as a coverage gap and never treated as a safe
// observation.
func HandleHook(stdin io.Reader, stdout io.Writer, source runtime.PolicySource, spoolPath, instanceID string) error {
	policy := source.AsPolicyBundle()
	data, err := io.ReadAll(io.LimitReader(stdin, maxHookBytes+1))
	if err != nil {
		return err
	}
	if len(data) > maxHookBytes {
		recordCoverageGap(spoolPath, "", "载荷超过 1 MiB，已丢弃", instanceID)
		return nil
	}
	event, err := parseBridgeEvent(data)
	if err != nil {
		recordCoverageGap(spoolPath, "", err.Error(), instanceID)
		return nil
	}

	normalized := normalize(event)
	dlp := runtime.ScrubFieldsWithFor(policy.Sensitive.DetectorSet(), productID, normalized.Fields)
	// 平台策略、内置运行时规则与 always-on 自保护在共享 ruleexec 中合并。
	// OpenClaw 只在已验证同步点 before_agent_run/before_tool_call 阻断；其他
	// 事件上的 block 只记录 would_block。会话型规则需要 session 与 spool 目录。
	stateDir := ""
	if spoolPath != "" {
		stateDir = filepath.Dir(spoolPath)
	}
	rules := ruleexec.Evaluate(normalized, policy, ruleexec.Options{
		Matches:         dlp.Matches,
		SessionID:       normalized.NativeSessionID,
		StateDir:        stateDir,
		RulesUnverified: true,
		// before_tool_call 与 before_agent_run 已完成 OpenClaw 实机阻断验证；
		// 对应同步点上的所有已实现规则共用同一决策与输出契约。
		VerifiedBlockRules: rulepack.RuleIDsAtControlPoints("PreToolUse", "UserPromptSubmit"),
		Now:                time.Now(),
	})
	decision := rules.Decision

	emitted := decision
	var redacted map[string]any
	if decision.Action == runtime.ActionRedact && event.EventName == "before_tool_call" {
		redacted = redactedParams(dlp.Fields["tool_input"], decision.Replacement)
		if redacted == nil {
			emitted = runtime.Decision{
				Action: runtime.ActionDeny,
				RuleID: decision.RuleID,
				Reason: "无法安全改写工具参数，已拒绝执行",
			}
		}
	}

	recordBridgeEvents(spoolPath, event, normalized, data, policy, dlp, emitted, decision, rules.Findings, rules.Coverage, instanceID)
	return writeDecision(stdout, event.EventName, emitted, redacted)
}

// normalize maps the OpenClaw event/ctx into the product-neutral RuntimeEvent.
func normalize(event BridgeEvent) adapter.RuntimeEvent {
	ev := decodeObject(event.Event)
	ctx := decodeObject(event.Ctx)
	fields := map[string]any{}
	put := func(key string, value any) {
		switch v := value.(type) {
		case nil:
			return
		case string:
			if strings.TrimSpace(v) == "" {
				return
			}
		case map[string]any:
			if len(v) == 0 {
				return
			}
		case []any:
			if len(v) == 0 {
				return
			}
		}
		fields[key] = value
	}

	put("session_key", firstString(ev["sessionKey"], ctx["sessionKey"]))
	put("agent_id", firstString(ctx["agentId"]))
	put("run_id", firstString(ev["runId"], ctx["runId"]))
	put("workspace_dir", firstString(ctx["workspaceDir"]))
	put("trigger", firstString(ctx["trigger"]))
	if v, ok := ctx["sandboxed"].(bool); ok {
		put("sandboxed", v)
	}
	put("model", firstString(ev["model"], ctx["modelId"]))
	put("provider", firstString(ev["provider"], ctx["modelProviderId"]))

	switch event.EventName {
	case "session_end":
		put("reason", firstString(ev["reason"]))
		put("message_count", ev["messageCount"])
		if v, ok := ev["transcriptArchived"].(bool); ok {
			put("transcript_archived", v)
		}
	case "before_agent_run":
		put("prompt", firstString(ev["prompt"]))
		put("system_prompt", firstString(ev["systemPrompt"]))
		put("messages", ev["messages"])
		if v, ok := ev["senderIsOwner"].(bool); ok {
			put("sender_is_owner", v)
		}
	case "llm_input":
		put("system_prompt", firstString(ev["systemPrompt"]))
		put("prompt", firstString(ev["prompt"]))
		put("history", ev["historyMessages"])
	case "llm_output":
		put("output", firstString(ev["lastAssistant"]))
		put("messages", ev["assistantTexts"])
		put("usage", ev["usage"])
	case "before_tool_call", "after_tool_call":
		put("tool_name", firstString(ev["toolName"], ctx["toolName"]))
		put("tool_call_id", firstString(ev["toolCallId"], ctx["toolCallId"]))
		put("tool_input", ev["params"])
		if event.EventName == "after_tool_call" {
			put("tool_result", ev["result"])
			put("error", firstString(ev["error"]))
			put("duration_ms", ev["durationMs"])
			if result, ok := ev["result"].(map[string]any); ok {
				if details, ok := result["details"].(map[string]any); ok {
					put("tool_status", firstString(details["status"]))
					put("tool_denied_reason", firstString(details["deniedReason"]))
				}
			}
		}
		if requester, ok := ctx["requester"].(map[string]any); ok {
			put("channel_id", firstString(requester["channel"]))
			put("account_id", firstString(requester["accountId"]))
			put("sender_id", firstString(requester["senderId"]))
			if v, ok := requester["senderIsOwner"].(bool); ok {
				put("sender_is_owner", v)
			}
		}
	case "agent_end":
		if v, ok := ev["success"].(bool); ok {
			put("success", v)
		}
		put("duration_ms", ev["durationMs"])
		put("messages", ev["messages"])
	case "message_received":
		put("from", firstString(ev["from"]))
		put("content", firstString(ev["content"]))
		put("channel_id", firstString(ev["channelId"]))
		put("account_id", firstString(ev["accountId"]))
		put("message_id", firstString(ev["messageId"]))
		if metadata, ok := ev["metadata"].(map[string]any); ok {
			put("sender_id", firstString(metadata["senderId"]))
		}
	case "message_sent":
		put("to", firstString(ev["to"]))
		put("content", firstString(ev["content"]))
		put("channel_id", firstString(ev["channelId"]))
		put("account_id", firstString(ev["accountId"]))
		put("message_id", firstString(ev["messageId"]))
		put("error", firstString(ev["error"]))
		if v, ok := ev["success"].(bool); ok {
			put("success", v)
		}
	case "before_compaction":
		put("message_count", ev["messageCount"])
		put("tokens_before", ev["tokenCount"])
	case "after_compaction":
		put("compacted_count", ev["compactedCount"])
		put("tokens_before", ev["tokensBefore"])
		put("tokens_after", ev["tokensAfter"])
	case "subagent_spawned":
		put("child_session_key", firstString(ev["childSessionKey"]))
		put("model", firstString(ev["resolvedModel"]))
		put("provider", firstString(ev["resolvedProvider"]))
	case "subagent_ended":
		put("target_session_key", firstString(ev["targetSessionKey"]))
		put("target_kind", firstString(ev["targetKind"]))
		put("reason", firstString(ev["reason"]))
		put("outcome", firstString(ev["outcome"]))
		put("error", firstString(ev["error"]))
	}

	sessionID, sessionSource := sessionIdentity(ev, ctx)
	return adapter.RuntimeEvent{
		ID:              newEventID(),
		Product:         productID,
		ProductVersion:  strings.TrimSpace(event.GatewayVersion),
		AdapterVersion:  adapterVersion,
		Surface:         adapter.Surface(runtime.DetectSurfaceFor(productID)),
		NativeEventName: event.EventName,
		NativeSessionID: sessionID,
		SessionSource:   sessionSource,
		NativeAgentID:   firstString(ctx["agentId"]),
		NativeToolID:    firstString(ev["toolCallId"], ctx["toolCallId"]),
		Fields:          fields,
	}
}

func sessionIdentity(ev, ctx map[string]any) (string, string) {
	if id := firstString(ev["sessionId"], ctx["sessionId"]); id != "" {
		return id, "native"
	}
	key := firstString(ev["sessionKey"], ctx["sessionKey"])
	if key == "" {
		return "", ""
	}
	sum := sha256.Sum256([]byte("openclaw-session\x00" + key))
	return "openclaw-" + hex.EncodeToString(sum[:8]), "synthetic"
}

func decodeObject(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return map[string]any{}
	}
	var value map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&value); err != nil {
		return map[string]any{}
	}
	return value
}

func firstString(values ...any) string {
	for _, value := range values {
		if s, ok := value.(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// redactedParams rewrites Axivow's DLP placeholders in tool params. The result
// must remain a JSON object; otherwise the caller emits an explicit block.
func redactedParams(value any, replacement string) map[string]any {
	params, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	if replacement != "" {
		value = runtime.ReplaceRedactionPlaceholders(params, replacement)
	}
	out, ok := value.(map[string]any)
	if !ok {
		return nil
	}
	return out
}

// writeDecision emits the OpenClaw typed-hook return object. Empty output means
// allow (the plugin returns undefined).
func writeDecision(w io.Writer, eventName string, d runtime.Decision, redacted map[string]any) error {
	if d.Action == runtime.ActionAllow {
		return nil
	}
	var out map[string]any
	switch eventName {
	case "before_tool_call":
		switch d.Action {
		case runtime.ActionDeny:
			out = map[string]any{"block": true, "blockReason": ruleexec.BrandReason(d.Reason)}
		case runtime.ActionRedact:
			if redacted == nil {
				out = map[string]any{"block": true, "blockReason": ruleexec.BrandReason("脱敏失败，拒绝执行")}
			} else {
				out = map[string]any{"params": redacted}
			}
		}
	case "before_agent_run":
		if d.Action == runtime.ActionDeny {
			out = map[string]any{"outcome": "block", "reason": ruleexec.BrandReason(d.Reason)}
		}
	}
	if out == nil {
		return nil
	}
	return json.NewEncoder(w).Encode(out)
}

// JudgeDeny encodes a contextual-judgment deny for OpenClaw.
func JudgeDeny(eventName, reason string) []byte {
	var out bytes.Buffer
	_ = writeDecision(&out, eventName, runtime.Decision{Action: runtime.ActionDeny, Reason: reason}, nil)
	return out.Bytes()
}
