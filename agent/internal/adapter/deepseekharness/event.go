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
	"github.com/UzJu/Axivow/agent/internal/integration/ruleexec"
	"github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/runtime/rulepack"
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
		// Session header is the authoritative delegation fact: only an explicit
		// origin=subagent + parentSession is a child Agent; a plain fork is not.
		put("parent_session_id", firstString(ev["parent_session"], ev["parentSession"]))
		put("origin", firstString(ev["origin"]))
		if depth := ev["delegation_depth"]; depth != nil {
			put("delegation_depth", depth)
		} else {
			put("delegation_depth", ev["delegationDepth"])
		}
	case "session/disposed", "agent/created", "agent/disposed", "agent/status":
		// Identity and lifecycle evidence only; no content to record.
	case "turn/end":
		put("reason", firstString(ev["reason"]))
	case "user/message":
		put("message_id", firstString(ev["id"]))
		put("prompt", contentText(ev["content"]))
		put("content_types", contentTypes(ev["content"]))
		if source, ok := ev["source"].(map[string]any); ok {
			put("source_kind", firstString(source["kind"]))
			put("source_form", firstString(source["form"]))
			// 显式调用是结构化来源事实：只有 source.kind=skill-invocation 才算
			// 用户/系统一次真实加载；目录发布只记可见，正文文本不触发关联。
			if firstString(source["kind"]) == "skill-invocation" {
				if name := firstString(source["name"]); name != "" {
					put("skill_invocation", map[string]any{
						"schema_version":  skillInvocationSchema,
						"name":            name,
						"provider":        firstString(source["provider"]),
						"invocation_kind": "instructions",
						"outcome":         "loaded",
						"occurrence_id":   skillOccurrenceID(sessionKey(ctx, ev), firstString(ev["id"]), "instructions"),
						"evidence":        "skill-invocation user message",
					})
				}
			}
		}
	case "assistant/message":
		if message, ok := ev["message"].(map[string]any); ok {
			put("message_id", firstString(message["id"]))
			put("output", contentText(message["content"]))
			put("content_types", contentTypes(message["content"]))
			if source, ok := message["source"].(map[string]any); ok {
				put("model", firstString(source["model"]))
				put("provider", firstString(source["provider"]))
			}
		}
		put("usage", ev["usage"])
		if usage := normalizeUsage(ev["usage"]); usage != nil {
			put("usage_tokens", usage["tokens"])
			put("usage_source", usage["source"])
			put("usage_input", usage["input"])
			put("usage_output", usage["output"])
			put("usage_cache_read", usage["cache_read"])
			put("usage_cache_write", usage["cache_write"])
		}
		if interrupted, ok := ev["interrupted"].(bool); ok && interrupted {
			put("interrupted", true)
		}
	case "tool/call":
		put("tool_call_id", firstString(ev["callId"]))
		put("tool_name", firstString(ev["name"]))
		put("tool_input", parseArguments(ev["arguments"]))
		if skillName := skillToolArgument(ev["arguments"]); skillName != "" {
			// 工具加载先记为 attempted；只有对应结果或加载事件才升级为
			// loaded，失败保留 failed。调用身份绑定 Session+run+call。
			put("skill_invocation", map[string]any{
				"schema_version":  skillInvocationSchema,
				"name":            skillName,
				"invocation_kind": "tool",
				"outcome":         "attempted",
				"occurrence_id":   skillOccurrenceID(sessionKey(ctx, ev), firstString(ev["callId"]), "tool"),
			})
		}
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
		// 模型选择事实只用于观察；不是已阻断的控制点。
		if selection, ok := ev["modelSelection"].(map[string]any); ok {
			put("model", firstString(selection["model"]))
			put("provider", firstString(selection["provider"]))
			put("model_selection_source", "pre-step")
		}
	case "tools/pre-execute":
		put("tool_call_id", firstString(ev["call_id"]))
		put("tool_name", firstString(ev["name"]))
		put("tool_input", ev["arguments"])
	case "AxivowControlResult":
		put("command_id", firstString(ev["command_id"]))
		put("control_action", firstString(ev["action"]))
		put("control_status", firstString(ev["status"]))
		put("reason", firstString(ev["reason"]))
		put("run_id", firstString(ev["run_id"]))
	case "AxivowToolOutcome":
		put("tool_call_id", firstString(ev["call_id"]))
		put("tool_name", firstString(ev["name"]))
		put("tool_status", firstString(ev["tool_status"]))
		put("action", firstString(ev["action"]))
		put("would_action", firstString(ev["would_action"]))
		put("rule_id", firstString(ev["rule_id"]))
		if name := firstString(ev["skill_name"]); name != "" {
			outcome := "failed"
			if firstString(ev["tool_status"]) == "ok" {
				outcome = "loaded"
			}
			put("skill_invocation", map[string]any{
				"schema_version":  skillInvocationSchema,
				"name":            name,
				"invocation_kind": "tool",
				"outcome":         outcome,
				"occurrence_id":   skillOccurrenceID(sessionKey(ctx, ev), firstString(ev["call_id"]), "tool"),
				"evidence":        "tool result",
			})
		}
	}

	sessionID := firstString(ctx["session_id"], ev["session_id"])
	// v2 使用信封 ID：helper 失败后的 CLI 回退与观察批次重试复用同一份
	// 原信封，因此业务事件身份不变。v1 没有稳定 ID，只能生成新的并标 legacy。
	id := newEventID()
	if event.BridgeV2() {
		id = event.EventID
	}
	return adapter.RuntimeEvent{
		ID:                  id,
		Product:             productID,
		ProductVersion:      strings.TrimSpace(event.HarnessVersion),
		AdapterVersion:      adapterVersion,
		Surface:             adapter.Surface(runtime.DetectSurfaceFor(productID)),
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

// recordBridgeEvents appends the scrubbed observation and, when a rule fired,
// the policy decision. Raw payloads are scrubbed before storage; unparsable
// payloads are dropped rather than stored unchecked.
func recordBridgeEvents(spoolPath string, event BridgeEvent, normalized adapter.RuntimeEvent, raw []byte, p runtime.PolicyBundle, dlp runtime.DLPResult, emitted, original runtime.Decision, findings []rulepack.Finding, ruleCoverage []runtime.FieldCoverage, instanceID string) {
	observedAt, timeGap := observedTimeOf(event)
	fields := make(map[string]any, len(dlp.Fields)+1)
	for key, value := range dlp.Fields {
		fields[key] = value
	}
	if metadata := dlp.Metadata(emitted.Action == runtime.ActionRedact); metadata != nil {
		fields[dlpMetadataField] = metadata
	}
	coverage := ruleexec.AppendCoverage(append([]runtime.FieldCoverage{}, dlp.Coverage...), ruleCoverage)
	scrubbedRaw, _, ok := runtime.ScrubJSONWith(p.Sensitive.DetectorSet(), raw)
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

	observation := runtime.EventRecord{
		EventID:             normalized.ID,
		NativeEventName:     normalized.NativeEventName,
		AgentProduct:        productID,
		ProductVersion:      normalized.ProductVersion,
		AdapterVersion:      adapterVersion,
		Surface:             runtime.DetectSurfaceFor(productID),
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

	if original.RuleID == "" {
		return
	}
	action, execStatus := runtime.DecisionLabelsFor(productID, emitted)
	decision := runtime.EventRecord{
		EventID:             decisionEventID(event.EventID, observation.EventID, p.Version, action),
		NativeEventName:     policyDecisionEventName,
		AgentProduct:        productID,
		ProductVersion:      normalized.ProductVersion,
		AdapterVersion:      adapterVersion,
		Surface:             runtime.DetectSurfaceFor(productID),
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
			"rule_id":          original.RuleID,
			"policy_version":   p.Version,
			"control_point":    event.EventName,
			"reason":           emitted.Reason,
			"execution_status": execStatus,
			"target_event_id":  observation.EventID,
			"detected":         categoriesOf(dlp),
		},
		ObservedAt: observedAt,
	}
	if rendered := ruleexec.FindingsField(findings); len(rendered) > 0 {
		decision.Fields["findings"] = rendered
	}
	_ = runtime.AppendEventRecord(spoolPath, decision)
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
		AgentInstanceID: instanceID,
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

// skillInvocationSchema 是 S01 冻结的调用事实版本。调用事实只是普通字段，
// 不进入策略控制点。
const skillInvocationSchema = "axivow.skill-invocation/v1"

// skillToolArgument 只从结构化的 skill 工具参数里取 name。模型正文中的同名
// 文本不产生调用事实。
func skillToolArgument(raw any) string {
	parsed := parseArguments(raw)
	args, ok := parsed.(map[string]any)
	if !ok {
		return ""
	}
	return firstString(args["name"])
}

// sessionKey 绑定 Session 与 run：同一 call id 在恢复后的新 run 里不能复用
// 旧 run 的调用事实。
func sessionKey(ctx, ev map[string]any) string {
	return firstString(ctx["session_id"], ev["session_id"]) + "\x00" + firstString(ctx["run_id"])
}

// skillOccurrenceID 生成稳定调用身份。同一工具调用的 attempted 与结果事件
// 使用同一 ID，便于去重；不同 run 的相同 call id 不会相撞。
func skillOccurrenceID(scope, identity, kind string) string {
	if identity == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(skillInvocationSchema + "\x00" + kind + "\x00" + scope + "\x00" + identity))
	return "dsh-skill-" + hex.EncodeToString(sum[:16])
}

// normalizeUsage 把上游 usage 归一到 token 事实。优先使用权威 totalTokens；
// 否则按 input/output/cacheRead/cacheWrite 互不重叠字段推导并标 derived。
// reasoningTokens 已含在 output 中，不重复累加；缺失 usage 返回 nil（不是零）。
func normalizeUsage(raw any) map[string]any {
	usage, ok := raw.(map[string]any)
	if !ok || len(usage) == 0 {
		return nil
	}
	values := make(map[string]int64, len(usage))
	for key, value := range usage {
		number, ok := nonNegativeInt(value)
		if !ok {
			continue
		}
		values[usageKey(key)] = number
	}
	pick := func(keys ...string) (int64, bool) {
		for _, key := range keys {
			if value, ok := values[key]; ok {
				return value, true
			}
		}
		return 0, false
	}
	input, hasInput := pick("inputtokens", "prompttokens")
	output, hasOutput := pick("outputtokens", "completiontokens")
	cacheRead, hasCacheRead := pick("cachedtokens", "cachereadtokens", "cachereadinputtokens")
	cacheWrite, hasCacheWrite := pick("cachewritetokens", "cachecreationinputtokens")
	total, hasTotal := pick("totaltokens", "tokens", "tokencount")
	if !hasTotal {
		total = input + output + cacheRead + cacheWrite
	}
	if !hasInput && !hasOutput && !hasCacheRead && !hasCacheWrite && !hasTotal {
		return nil
	}
	source := "derived"
	if hasTotal {
		source = "authoritative"
	}
	return map[string]any{
		"tokens":      total,
		"source":      source,
		"input":       input,
		"output":      output,
		"cache_read":  cacheRead,
		"cache_write": cacheWrite,
	}
}

// usageKey 归一不同命名风格（input_tokens / inputTokens）。
func usageKey(key string) string {
	var builder strings.Builder
	builder.Grow(len(key))
	for _, r := range strings.ToLower(key) {
		switch r {
		case '_', '-', ' ', '.':
			continue
		default:
			builder.WriteRune(r)
		}
	}
	return builder.String()
}

// nonNegativeInt 只接受有限、非负的整数值；浮点仅在其为整数时接受。
func nonNegativeInt(value any) (int64, bool) {
	switch typed := value.(type) {
	case json.Number:
		if number, err := typed.Int64(); err == nil && number >= 0 {
			return number, true
		}
		if number, err := typed.Float64(); err == nil && number >= 0 && number == float64(int64(number)) {
			return int64(number), true
		}
	case float64:
		if typed >= 0 && typed == float64(int64(typed)) {
			return int64(typed), true
		}
	case int:
		if typed >= 0 {
			return int64(typed), true
		}
	case int64:
		if typed >= 0 {
			return typed, true
		}
	}
	return 0, false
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
