package detection

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/eventsemantics"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
)

// nonEvidenceEventKinds are Mods control, telemetry, UI and registration
// events. Their normalized fields carry no detection evidence, so counting
// them as coverage gaps would leave every Mods session permanently partial.
// Evidence-bearing Mods events (tool, prompt, session.append, fs/http/process
// API calls) must not be added here.
var nonEvidenceEventKinds = map[string]struct{}{
	"modsturnstart": {}, "modsturnstep": {}, "modsturncomplete": {}, "modssessionusage": {},
	"turn.start": {}, "turn.step": {}, "turn.complete": {},
	"session.start": {}, "session.end": {}, "session.measure": {}, "session.compact": {},
	"session.attach": {}, "session.detach": {}, "session.cwd": {}, "session.root": {},
	"session.model": {},
	// Claude Code Hook 生命周期与配置事件：只带会话/配置元数据，不含提示或
	// 工具证据。未列入时会被当成 unknown source，使每条 Hook 会话永久带上
	// 决定性覆盖缺口。
	"sessionstart": {}, "sessionend": {}, "configchange": {},
	"notification": {}, "precompact": {},
	// Mods 只读环境查询，不含凭证值或提示正文。
	"env.get": {},
	// Mods API 控制与元数据事件：只记录调用事实或键名，不携带提示、文件
	// 正文或外发目标。fs.read/fs.write/process.run/process.spawn/http.fetch
	// 等证据事件由 modsAPIFact 提取为事实，不在此清单。
	"cwdchanged": {}, "ui.log": {},
	"session.authorize": {}, "session.id": {}, "session.repo": {}, "session.version": {},
	"store.get": {}, "store.set": {}, "store.delete": {}, "env.set": {},
	"command.register": {}, "config.set": {},
	"model.complete": {}, "model.fork": {}, "model.classify": {},
	"turn.abort":     {},
	"modspromptfill": {}, "modspromptedit": {}, "modspromptsuggest": {},
	"modspromptautocomplete": {}, "modspromptmention": {},
	// DeepSeek Harness 生命周期事件（turn/step/agent/session）只描述运行
	// 状态，不携带提示、工具参数或工具结果正文。
	"session/created": {}, "session/disposed": {},
	"agent/created": {}, "agent/disposed": {}, "agent/status": {},
	"turn/start": {}, "turn/end": {},
	"step/start": {}, "step/end": {},
	// Hook 子代理生命周期，以及 Axivow 策略命中后的工具结果回执：只含
	// 工具名/状态/动作，不含正文。
	"subagentstart": {}, "axivowtooloutcome": {},
	"telemetry.log": {}, "telemetry.mark": {},
	"attribution.text": {},
	"agent.offer":      {},
	"ui.render":        {}, "ui.resolve": {}, "ui.press": {}, "ui.input": {}, "ui.select": {},
	"ui.focus": {}, "ui.scroll": {}, "ui.close": {}, "ui.message": {}, "ui.fault": {},
	"command.describe": {}, "command.list": {}, "config.describe": {}, "config.list": {},
	"settings.read": {},
	"tool.list":     {}, "tool.register": {}, "agent.register": {}, "agent.list": {},
	"plugin.register": {}, "engine.create": {},
	"clock.now": {}, "clock.sleep": {}, "clock.after": {}, "clock.every": {},
	"state.get": {}, "state.set": {}, "store.keys": {},
	"fs.exists": {}, "fs.stat": {}, "fs.list": {}, "fs.ancestors": {},
}

// classifyEvent maps one event to a fact kind. Source authority comes from the
// shared eventsemantics rules: only product-confirmed user input becomes
// FactPrompt/ActorUser. Aggregated model input (agent/pre-step, llm_input,
// pre_llm_call) and Skill content become FactContext with no user authority,
// even if the payload contains a user role marker.
func classifyEvent(product, name string, fields map[string]any) (FactKind, Actor, string) {
	lower := strings.ToLower(strings.TrimSpace(name))
	if _, ok := nonEvidenceEventKinds[lower]; ok {
		return "", "", ""
	}
	if isMemoryEvent(lower, fields) {
		return FactMemory, ActorAgent, ""
	}
	// Mods tool.describe 是 MCP 工具描述事件，不是一次调用；按 TOOLDESC 事实
	// 建模，避免把描述当成执行过的工具。
	if lower == "modstooldescribe" {
		return FactMCPTool, ActorMCP, ""
	}
	if isToolCallEvent(lower) {
		return FactToolCall, ActorAgent, ""
	}
	// Mods agent.spawn 是一次子代理委派；记录为 subagent 事实，而不是未知来源。
	if lower == "modsagentspawn" {
		return FactSubagent, ActorAgent, ""
	}
	verdict := eventsemantics.Classify(product, name, fields)
	switch verdict.Role {
	case eventsemantics.RoleUserPrompt:
		return FactPrompt, ActorUser, ""
	case eventsemantics.RoleModelInputContext, eventsemantics.RoleUntrustedContext:
		return FactContext, ActorAgent, ""
	case eventsemantics.RoleToolResult:
		return FactToolResult, ActorTool, ""
	case eventsemantics.RoleAssistant:
		return FactToolResult, ActorAgent, ""
	case eventsemantics.RoleMemory:
		return FactMemory, ActorAgent, ""
	}
	reason := verdict.Reason
	if lower == "" {
		return "", "", "source_missing"
	}
	// 未知来源保留稳定原因码，便于覆盖缺口与排障；来源缺失单独表达。
	if reason == eventsemantics.ReasonSourceUnknown || reason == eventsemantics.ReasonUserMessageWithoutKind ||
		reason == eventsemantics.ReasonRoleMarkerNotTrusted {
		reason = "unsupported_event_kind:" + lower
	}
	return "", "", reason
}

// isToolCallEvent lists pre-execution tool events across products. It matches
// the same names the tool authorization path uses.
func isToolCallEvent(lower string) bool {
	switch lower {
	case "pretooluse", "permissionrequest", "before_tool_call", "pre_tool_call",
		"tool.execute.before", "tools/pre-execute", "tool/call",
		"beforeshellexecution", "beforemcpexecution", "beforereadfile", "beforetabfileread",
		// Mods 归一化事件名（bridge 把 tool.call/tool.check 映射为
		// ModsToolCall/ModsToolCheck）。
		"modstoolcall", "modstoolcheck":
		return true
	}
	return false
}

func isMemoryEvent(lower string, fields map[string]any) bool {
	if strings.Contains(lower, "memory") {
		return true
	}
	if _, ok := fields["memory_key"]; ok {
		return true
	}
	return false
}

func isAssistantEvent(lower string) bool {
	return strings.Contains(lower, "assistant") || strings.Contains(lower, "llm_output") ||
		lower == "turn_end" || lower == "message_sent" || lower == "messagedisplay" ||
		lower == "message_display" || lower == "agent/decision" ||
		// 轮次/子代理结束事件携带最终助手文本。
		lower == "stop" || lower == "subagentstop" || lower == "agent_end"
}

// integrityFor derives trust from the fact kind, never from payload fields. A
// bare system_instruction=true does not promote a fact to trusted SYSTEM:
// system-generated text (Skill instructions, aggregated history) stays a
// context fact and is analyzed as untrusted evidence, not as authority.
func integrityFor(kind FactKind, fields map[string]any) Integrity {
	switch kind {
	case FactPrompt:
		return IntegrityUserInput
	case FactContext:
		return IntegrityToolUntrusted
	case FactToolResult, FactFile, FactNetwork, FactMemory:
		return IntegrityToolUntrusted
	case FactMCPTool:
		return IntegrityToolDesc
	case FactToolCall:
		return IntegrityToolTrusted
	default:
		return IntegrityToolUntrusted
	}
}

func isDelegationTool(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "task", "agent", "dispatch_agent", "delegate", "subagent", "spawn_agent":
		return true
	}
	return false
}

func applyFieldCoverage(fact *Fact, raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var entries []struct {
		FieldPath string `json:"field_path"`
		State     string `json:"state"`
		Reason    string `json:"reason"`
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		fact.Coverage.State = CoveragePartial
		fact.Coverage.Missing = appendUniqueString(fact.Coverage.Missing, "field_coverage_invalid")
		return
	}
	for _, entry := range entries {
		if entry.FieldPath == "" {
			continue
		}
		state := strings.TrimSpace(entry.State)
		fact.Coverage.Fields[entry.FieldPath] = state
		if state == "not_collected" || state == "not_supported" || state == "absent" {
			fact.Coverage.State = CoveragePartial
			fact.Coverage.Missing = appendUniqueString(fact.Coverage.Missing, entry.FieldPath)
		}
	}
}

func normalizedFields(event runtime.StoredEvent) map[string]any {
	var fields map[string]any
	if len(event.Normalized) > 0 {
		_ = json.Unmarshal(event.Normalized, &fields)
	}
	if fields == nil {
		fields = map[string]any{}
	}
	return fields
}

func toolInputMap(fields map[string]any) map[string]any {
	for _, key := range []string{"tool_input", "input", "arguments", "args"} {
		if value, ok := fields[key].(map[string]any); ok {
			return value
		}
		if raw, ok := fields[key].(string); ok && json.Valid([]byte(raw)) {
			var parsed map[string]any
			if json.Unmarshal([]byte(raw), &parsed) == nil {
				return parsed
			}
		}
	}
	return map[string]any{}
}

func firstString(fields map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := fields[key]; ok {
			if text := stringValue(value); text != "" {
				return text
			}
		}
	}
	return ""
}

func firstAnyString(fields map[string]any, keys ...string) string {
	for _, key := range keys {
		value, ok := fields[key]
		if !ok {
			continue
		}
		if text := stringValue(value); text != "" {
			return text
		}
		raw, err := json.Marshal(value)
		if err == nil && string(raw) != "null" && string(raw) != "{}" && string(raw) != `""` {
			return string(raw)
		}
	}
	return ""
}

func stringValue(value any) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case json.Number:
		return typed.String()
	case float64, bool:
		return fmt.Sprint(typed)
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			if text := stringValue(item); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, " ")
	case map[string]any:
		raw, err := json.Marshal(typed)
		if err != nil {
			return ""
		}
		return string(raw)
	default:
		return ""
	}
}

func firstMapString(fields map[string]any, key string) string {
	return stringValue(fields[key])
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

var urlPattern = regexp.MustCompile(`https?://[^\s"'<>\x60]+`)

func urlsInText(value string) []string {
	return urlPattern.FindAllString(value, 8)
}

func urlHost(value string) string {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Hostname() == "" {
		return ""
	}
	return strings.ToLower(parsed.Hostname())
}

func shortHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:6])
}

func boundText(value string, maxRunes int) string {
	value = scrubText(strings.Join(strings.Fields(value), " "), maxRunes)
	return value
}

func appendUniqueString(values []string, value string) []string {
	if value == "" {
		return values
	}
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

// baseName is used for entity matching, never as evidence text.
func baseName(path string) string {
	return strings.ToLower(filepath.Base(strings.TrimSpace(path)))
}
