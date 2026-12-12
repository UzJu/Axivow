package deepseekharness

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

const (
	policyDecisionEventName = "AxivowPolicyDecision"
	dlpMetadataField        = "_axivow_dlp"
)

// normalize maps one Harness payload into the product-neutral RuntimeEvent.
// Only fields the plugin actually sends are read; anything absent stays absent
// (never inferred as safe).
func normalize(event BridgeEvent) adapter.RuntimeEvent {
	ev := decodeObject(event.Event)
	ctx := decodeObject(event.Ctx)
	fields := map[string]any{}
	put := putField(fields)

	// 关联与证据字段：runtime/run/source_seq 只做附加信息，不替代 gRPC
	// sequence；生命周期标志缺失时保持缺失，不推断为完整。
	put("profile", firstString(ctx["profile"], event.Profile))
	put("harness_home", firstString(ctx["harness_home"]))
	put("cwd", firstString(ctx["cwd"], ev["cwd"]))
	put("runtime_id", firstString(ctx["runtime_id"]))
	put("source_seq", ctx["source_seq"])
	nativeSeq := ctx["native_seq"]
	if nativeSeq == nil {
		nativeSeq = ev["seq"]
	}
	put("native_seq", nativeSeq)
	put("native_time", ctx["native_time"])
	put("source", firstString(ev["source"]))
	put("status", firstString(ev["status"]))
	if value, ok := ctx["lifecycle_incomplete"].(bool); ok {
		put("lifecycle_incomplete", value)
	}
	if value, ok := ctx["start_observed"].(bool); ok {
		put("start_observed", value)
	}
	if value, ok := ctx["ambiguous_live_agents"].(bool); ok && value {
		put("ambiguous_live_agents", true)
	}
	put("turn", ev["turn"])
	put("step", ev["step"])
	if truncated, ok := ev["payload_truncated"].(bool); ok && truncated {
		put("payload_truncated", true)
	}

	switch event.EventName {
	case "session/created":
		// 子会话事实只来自 Session header；缺失保持缺失，不推断为委派。
		put("origin", firstString(ev["origin"]))
		put("parent_session", firstString(ev["parent_session"]))
		put("delegation_depth", ev["delegation_depth"])
	case "session/disposed", "agent/created", "agent/disposed", "agent/status":
		// Identity and lifecycle evidence only; no content to record.
	case "turn/end":
		put("reason", firstString(ev["reason"]))
	case "user/message":
		// 不同 Harness 版本把消息放在顶层、message 或 data 下；只读顶层会
		// 丢掉提示正文与 source.kind，使会话既无用户意图又多一条决定性缺口。
		message := ev
		if nested, ok := ev["message"].(map[string]any); ok {
			message = nested
		} else if nested, ok := ev["data"].(map[string]any); ok {
			message = nested
		}
		put("message_id", firstString(message["id"]))
		put("prompt", contentText(message["content"]))
		put("content_types", contentTypes(message["content"]))
		if source, ok := message["source"].(map[string]any); ok {
			put("source_kind", firstString(source["kind"]))
		}
	case "assistant/message":
		message, _ := ev["message"].(map[string]any)
		if message == nil {
			if data, ok := ev["data"].(map[string]any); ok {
				if nested, ok := data["message"].(map[string]any); ok {
					message = nested
				} else {
					message = data
				}
			}
		}
		if message != nil {
			put("message_id", firstString(message["id"]))
			put("output", contentText(message["content"]))
			put("content_types", contentTypes(message["content"]))
			if source, ok := message["source"].(map[string]any); ok {
				put("model", firstString(source["model"]))
				put("provider", firstString(source["provider"]))
			}
		}
		put("usage", ev["usage"])
		if interrupted, ok := ev["interrupted"].(bool); ok && interrupted {
			put("interrupted", true)
		}
	case "tool/call":
		put("tool_call_id", firstString(ev["callId"]))
		put("tool_name", firstString(ev["name"]))
		put("tool_input", parseArguments(ev["arguments"]))
	case "tool/result":
		if message, ok := ev["message"].(map[string]any); ok {
			put("message_id", firstString(message["id"]))
			put("tool_call_id", firstString(message["toolCallId"]))
			put("tool_result", contentText(message["content"]))
			put("tool_status", statusOf(message["isError"]))
		}
		if failure, ok := ev["error"].(map[string]any); ok {
			put("error", describeError(failure))
		}
	case "agent/pre-step":
		put("prompt", messagesText(ev["messages"]))
		if messages, ok := ev["messages"].([]any); ok {
			put("message_count", len(messages))
		}
	case "tools/pre-execute":
		put("tool_call_id", firstString(ev["call_id"]))
		put("tool_name", firstString(ev["name"]))
		put("tool_input", parseArguments(ev["arguments"]))
	case "AxivowToolOutcome":
		put("tool_call_id", firstString(ev["call_id"]))
		put("tool_name", firstString(ev["name"]))
		put("skill_name", firstString(ev["skill_name"]))
		put("tool_status", firstString(ev["tool_status"]))
		put("action", firstString(ev["action"]))
		put("would_action", firstString(ev["would_action"]))
		put("rule_id", firstString(ev["rule_id"]))
	}

	sessionID := firstString(ctx["session_id"], ev["session_id"])
	// v2 使用信封 ID：helper 失败后的 CLI 回退与观察批次重试复用同一份
	// 原信封，因此业务事件身份不变。v1 没有稳定 ID，只能生成新的并标 legacy。
	id := newEventID()
	if event.BridgeV2() {
		id = event.EventID
	}
	surface := event.RuntimeSurface
	if surface != "cli" && surface != "desktop" {
		surface = runtime.DetectSurfaceFor(productID)
	}
	return adapter.RuntimeEvent{
		ID:                  id,
		Product:             productID,
		AdapterVersion:      adapterVersion,
		Surface:             adapter.Surface(surface),
		ProductVersion:      runtime.VersionText(event.RuntimeVersion),
		NativeEventName:     event.EventName,
		NativeSchemaVersion: event.NativeSchemaVersion(),
		NativeSessionID:     sessionID,
		SessionSource:       sessionSource(sessionID),
		NativeAgentID:       firstString(ctx["agent_id"]),
		SessionRunID:        firstString(ctx["run_id"]),
		NativeToolID:        nativeToolID(event.EventName, ev),
		Fields:              fields,
	}
}

// nativeToolID 从实际事件位置取工具调用 ID：tool/call 用 callId，
// tool/result 用 message.toolCallId，拦截点用 call_id。三者必须与
// Fields.tool_call_id 指向同一个调用。
func nativeToolID(eventName string, ev map[string]any) string {
	switch eventName {
	case "tool/result":
		if message, ok := ev["message"].(map[string]any); ok {
			if id := firstString(message["toolCallId"]); id != "" {
				return id
			}
		}
		return firstString(ev["callId"], ev["call_id"])
	default:
		return firstString(ev["callId"], ev["call_id"])
	}
}

func sessionSource(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	return "native"
}

func putField(fields map[string]any) func(string, any) {
	return func(key string, value any) {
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
		case []string:
			if len(v) == 0 {
				return
			}
		}
		fields[key] = value
	}
}

// contentText joins text blocks. Non-text modalities are reported through
// content_types instead of being flattened into misleading text.
func contentText(value any) string {
	blocks, ok := value.([]any)
	if !ok {
		if text, ok := value.(string); ok {
			return text
		}
		return ""
	}
	var parts []string
	for _, raw := range blocks {
		block, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if block["type"] == "text" {
			if text, ok := block["text"].(string); ok && strings.TrimSpace(text) != "" {
				parts = append(parts, text)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func contentTypes(value any) []string {
	blocks, ok := value.([]any)
	if !ok {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, raw := range blocks {
		block, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if kind, ok := block["type"].(string); ok && kind != "" && !seen[kind] {
			seen[kind] = true
			out = append(out, kind)
		}
	}
	return out
}

// messagesText joins the text of every claimed message for the step gate.
func messagesText(value any) string {
	messages, ok := value.([]any)
	if !ok {
		return ""
	}
	var parts []string
	for _, raw := range messages {
		message, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if text := contentText(message["content"]); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// parseArguments records the parsed JSON arguments when the model produced a
// JSON object; otherwise the raw string is kept verbatim.
func parseArguments(value any) any {
	text, ok := value.(string)
	if !ok {
		return value
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	var parsed any
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&parsed); err == nil {
		return parsed
	}
	return text
}

func statusOf(isError any) string {
	if failed, ok := isError.(bool); ok && failed {
		return "error"
	}
	if _, ok := isError.(bool); ok {
		return "ok"
	}
	return ""
}

func describeError(failure map[string]any) string {
	parts := []string{}
	for _, key := range []string{"name", "code", "reason"} {
		if value := firstString(failure[key]); value != "" {
			parts = append(parts, value)
		}
	}
	return strings.Join(parts, ": ")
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

// recordBridgeEvents appends the scrubbed observation and, when self-protection
// fired, the policy decision. Raw payloads are scrubbed before storage;
// unparsable payloads are dropped rather than stored unchecked.
func recordBridgeEvents(spoolPath string, event BridgeEvent, normalized adapter.RuntimeEvent, raw []byte, p runtime.Policy, dlp runtime.DLPResult, decision runtime.Decision, instanceID string) {
	observedAt, timeGap := observedTimeOf(event)
	fields := make(map[string]any, len(dlp.Fields)+1)
	for key, value := range dlp.Fields {
		fields[key] = value
	}
	if metadata := dlp.Metadata(false); metadata != nil {
		fields[dlpMetadataField] = metadata
	}
	coverage := append([]runtime.FieldCoverage{}, dlp.Coverage...)
	scrubbedRaw, _, ok := runtime.ScrubJSONWith(p.DetectorSet(), raw)
	if !ok {
		scrubbedRaw = nil
		coverage = append(coverage, runtime.FieldCoverage{
			Path: "native_payload", State: runtime.CoverageNotCollected,
			Reason: "原始载荷无法解析，已丢弃以杜绝凭证泄漏",
		})
	} else {
		coverage = append(coverage, runtime.FieldCoverage{
			Path: "native_payload", State: runtime.CoverageObserved,
		})
	}
	// 缺 Session ID 是缺口，不能把事件归到别的 Session。
	if normalized.NativeSessionID == "" {
		coverage = append(coverage, runtime.FieldCoverage{
			Path: "session_id", State: runtime.CoverageNotCollected,
			Reason: "来源未提供 Session ID",
		})
	}
	if timeGap != "" {
		coverage = append(coverage, runtime.FieldCoverage{
			Path: "native_time", State: runtime.CoverageNotObserved, Reason: timeGap,
		})
	}

	versionSource := ""
	if normalized.ProductVersion != "" {
		versionSource = "dsh-runtime-manifest"
	}
	observation := runtime.EventRecord{
		EventID:             normalized.ID,
		NativeEventName:     normalized.NativeEventName,
		AgentProduct:        productID,
		ProductVersion:      normalized.ProductVersion,
		VersionSource:       versionSource,
		AdapterVersion:      adapterVersion,
		Surface:             string(normalized.Surface),
		NativeSessionID:     normalized.NativeSessionID,
		SessionSource:       normalized.SessionSource,
		SessionRunID:        normalized.SessionRunID,
		NativeAgentID:       normalized.NativeAgentID,
		NativeToolID:        normalized.NativeToolID,
		NativeSchemaVersion: normalized.NativeSchemaVersion,
		AgentInstanceID:     instanceID,
		OSUserID:            runtime.OSUserID(),
		Fields:              fields,
		Raw:                 scrubbedRaw,
		Coverage:            coverage,
		ObservedAt:          observedAt,
	}
	_ = runtime.AppendEventRecord(spoolPath, observation)

	if decision.RuleID == "" {
		return
	}
	action, execStatus := runtime.DecisionLabelsFor(productID, decision)
	decisionRecord := runtime.EventRecord{
		EventID:             decisionEventID(event.EventID, observation.EventID, p.Version, action),
		NativeEventName:     policyDecisionEventName,
		AgentProduct:        productID,
		ProductVersion:      normalized.ProductVersion,
		VersionSource:       versionSource,
		AdapterVersion:      adapterVersion,
		Surface:             string(normalized.Surface),
		NativeSessionID:     normalized.NativeSessionID,
		SessionSource:       normalized.SessionSource,
		SessionRunID:        normalized.SessionRunID,
		NativeAgentID:       normalized.NativeAgentID,
		NativeToolID:        normalized.NativeToolID,
		NativeSchemaVersion: normalized.NativeSchemaVersion,
		AgentInstanceID:     instanceID,
		OSUserID:            runtime.OSUserID(),
		Fields: map[string]any{
			"action":           action,
			"rule_id":          decision.RuleID,
			"policy_version":   p.Version,
			"control_point":    event.EventName,
			"reason":           decision.Reason,
			"execution_status": execStatus,
			"target_event_id":  observation.EventID,
			"detected":         categoriesOf(dlp),
		},
		ObservedAt: observedAt,
	}
	_ = runtime.AppendEventRecord(spoolPath, decisionRecord)
}

// recordCoverageGap records why an envelope could not be observed. It never
// fabricates a policy decision and never stores payload content.
// recordCoverageGap records why an envelope could not be observed. For a v2
// source the envelope identity is preserved, so the same gap delivered through
// helper and CLI stays one business record instead of two random ids.
func recordCoverageGap(spoolPath, eventName, reason, instanceID, eventID, schemaVersion string) {
	if spoolPath == "" {
		return
	}
	if eventID == "" {
		eventID = newEventID()
	}
	rec := runtime.EventRecord{
		EventID:             eventID,
		NativeEventName:     coverageGapEventName,
		AgentProduct:        productID,
		AdapterVersion:      adapterVersion,
		NativeSchemaVersion: schemaVersion,
		Surface:             runtime.DetectSurfaceFor(productID),
		AgentInstanceID:     instanceID,
		Fields: map[string]any{
			"reason":       "bridge_payload_rejected",
			"native_event": eventName,
			"error":        reason,
		},
		Coverage: []runtime.FieldCoverage{{
			Path: "bridge_payload", State: runtime.CoverageNotCollected, Reason: reason,
		}},
		ObservedAt: time.Now().UTC(),
	}
	_ = runtime.AppendEventRecord(spoolPath, rec)
}

func categoriesOf(dlp runtime.DLPResult) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(dlp.Detections))
	for _, detection := range dlp.Detections {
		if seen[detection.Category] {
			continue
		}
		seen[detection.Category] = true
		out = append(out, detection.Category)
	}
	return out
}

func newEventID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// observedTimeOf 优先使用来源发生时间。接收重试不得把本次到达时间当成
// 原始观察时间；无效或缺失来源时间时记录缺口，而不用伪造时间掩盖它。
func observedTimeOf(event BridgeEvent) (time.Time, string) {
	ctx := decodeObject(event.Ctx)
	if raw, ok := ctx["native_time"]; ok {
		if at, valid := millisTime(raw); valid {
			return at, ""
		}
		return fallbackObservedAt(event), "native_time_invalid"
	}
	return fallbackObservedAt(event), "native_time_missing"
}

func fallbackObservedAt(event BridgeEvent) time.Time {
	if event.ReceivedAtMS > 0 {
		if at, valid := millisTime(json.Number(strconv.FormatInt(event.ReceivedAtMS, 10))); valid {
			return at
		}
	}
	return time.Now().UTC()
}

func millisTime(raw any) (time.Time, bool) {
	var ms int64
	switch value := raw.(type) {
	case json.Number:
		parsed, err := value.Int64()
		if err != nil {
			return time.Time{}, false
		}
		ms = parsed
	case float64:
		ms = int64(value)
	default:
		return time.Time{}, false
	}
	if ms <= 0 {
		return time.Time{}, false
	}
	at := time.UnixMilli(ms).UTC()
	if at.Year() < 2000 || at.After(time.Now().Add(5*time.Minute)) {
		return time.Time{}, false
	}
	return at, true
}

// decisionEventID 对 (事件身份, 策略版本, 动作) 做确定性哈希，同一原信封
// 重试不会生成第二条策略计数；v1 没有信封 ID 时退回观察事件 ID。
func decisionEventID(envelopeID, observationID, policyVersion, action string) string {
	base := envelopeID
	if base == "" {
		base = observationID
	}
	sum := sha256.Sum256([]byte(base + "\x00" + policyVersion + "\x00" + action))
	return "policy-" + hex.EncodeToString(sum[:16])
}
