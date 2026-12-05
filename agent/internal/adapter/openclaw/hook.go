package openclaw

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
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
	// Always-on self-protection runs on every sync hook; the AI judgment path
	// is applied by the per-user helper after this deterministic output.
	decision, _ := runtime.SynchronousDecision(normalized, false)
	recordBridgeEvents(spoolPath, event, normalized, data, policy, dlp, decision, instanceID)
	return writeDecision(stdout, event.EventName, decision)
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
	// 旧版兼容：2026.4.x 没有 before_agent_run，用户输入只能从这些事件观察。
	// 它们不参与同步门禁，字段缺失时按未观测处理，不能据此推断已阻断。
	case "before_agent_start", "before_prompt_build":
		put("prompt", firstString(ev["prompt"]))
		put("system_prompt", firstString(ev["systemPrompt"]))
		put("messages", ev["messages"])
	case "llm_input":
		put("system_prompt", firstString(ev["systemPrompt"]))
		put("prompt", firstString(ev["prompt"]))
		put("history", ev["historyMessages"])
	case "llm_output":
		put("output", assistantOutput(ev["lastAssistant"], ev["assistantTexts"]))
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
		// 2026.4.x 把 messageId/senderId 放在 metadata 里，channelId 只在
		// ctx；4.15 的载荷没有 sessionKey/sessionId，无法绑定会话。
		metadata, _ := ev["metadata"].(map[string]any)
		put("from", firstString(ev["from"]))
		put("content", firstString(ev["content"]))
		put("channel_id", firstString(ev["channelId"], ctx["channelId"]))
		put("account_id", firstString(ev["accountId"], ctx["accountId"]))
		put("conversation_id", firstString(ctx["conversationId"]))
		put("message_id", firstString(ev["messageId"], metadata["messageId"]))
		put("sender_id", firstString(metadata["senderId"], ev["senderId"]))
		put("sender_name", firstString(metadata["senderName"]))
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

// assistantOutput extracts the assistant body from an llm_output payload.
// OpenClaw 2026.12.3 sends lastAssistant as an OpenAI-style message whose
// content is a parts array (thinking/tool_use/text); older gateways sent a
// plain string. assistantTexts is the fallback for providers that stream
// separately.
func assistantOutput(lastAssistant, assistantTexts any) string {
	if text := messageText(lastAssistant); text != "" {
		return text
	}
	return messageText(assistantTexts)
}

// messageText collects visible text from a message, a content-parts array or a
// single part. Thinking and tool parts are not assistant body text.
func messageText(value any) string {
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			if text := messageText(item); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, "\n")
	case map[string]any:
		if kind := firstString(v["type"]); kind != "" && kind != "text" {
			return ""
		}
		if text := firstString(v["text"]); text != "" {
			return text
		}
		if content, ok := v["content"]; ok {
			return messageText(content)
		}
	}
	return ""
}

// writeDecision emits the OpenClaw typed-hook return object. Empty output means
// allow (the plugin returns undefined).
func writeDecision(w io.Writer, eventName string, d runtime.Decision) error {
	if d.Action != runtime.ActionDeny {
		return nil
	}
	var out map[string]any
	switch eventName {
	case "before_tool_call":
		out = map[string]any{"block": true, "blockReason": runtime.BrandReason(d.Reason)}
	case "before_agent_run":
		out = map[string]any{"outcome": "block", "reason": runtime.BrandReason(d.Reason)}
	}
	if out == nil {
		return nil
	}
	return json.NewEncoder(w).Encode(out)
}

// JudgeDeny encodes a contextual-judgment deny for OpenClaw.
func JudgeDeny(eventName, reason string) []byte {
	var out bytes.Buffer
	_ = writeDecision(&out, eventName, runtime.Decision{Action: runtime.ActionDeny, Reason: reason})
	return out.Bytes()
}
