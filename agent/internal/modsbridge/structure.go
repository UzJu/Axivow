package modsbridge

import (
	"encoding/json"
	"sort"
	"strings"
	"unicode/utf8"
)

// 结构化字段提取只产生标识、长度、类型和数值摘要，不复制 prompt、参数值或
// 工具描述原文。coverage state 使用与 runtime.FieldCoverage 相同的稳定字符串，
// 由 app 层转换，避免 modsbridge 依赖 runtime 包。

// Coverage 是结构化提取的字段覆盖结论。
type Coverage struct {
	Path   string
	State  string
	Reason string
}

const (
	CoverageObserved     = "observed"
	CoverageNotObserved  = "not_observed"
	CoverageNotCollected = "not_collected"
	CoverageUnknown      = "unknown"
)

const (
	maxStructureKeys = 64
	maxUsageKeys     = 32
)

// ToolDescribe 是 tool.describe 的结构化视图。Description 只返回给调用方用于
// 本地哈希，调用方不得把原文写入事件字段。
type ToolDescribe struct {
	Server           string
	ServerKnown      bool
	Tool             string
	ToolKnown        bool
	ToolRef          string
	Scope            string
	ScopeKnown       bool
	IsDeferred       bool
	DeferredKnown    bool
	Description      string
	DescriptionKnown bool
}

// splitMCPToolName 解析 mcp__<server>__<tool> 形式的工具名。server 与 tool
// 都必须非空；无法识别时返回 ok=false。
func splitMCPToolName(tool string) (server, name string, ok bool) {
	tool = strings.TrimSpace(tool)
	if !strings.HasPrefix(tool, "mcp__") {
		return "", "", false
	}
	rest := tool[len("mcp__"):]
	index := strings.Index(rest, "__")
	if index <= 0 || index+2 >= len(rest) {
		return "", "", false
	}
	return rest[:index], rest[index+2:], true
}

// IsStructuredEvent 报告事件是否由 M4b 提取了专用字段。对这些事件，调用方
// 不应再把整个 payload 重复写入规范化字段；未知字段仍保留在原始信封中。
func IsStructuredEvent(name string) bool {
	switch name {
	case "tool.describe", "tool.call", "tool.check",
		"turn.start", "turn.step", "turn.complete",
		"agent.spawn", "session.usage":
		return true
	default:
		return strings.HasPrefix(name, "prompt.")
	}
}

// StructureEvent 为除 tool.describe 之外的结构化事件生成字段与覆盖结论。
// tool.describe 需要调用方更新基线，使用 ExtractToolDescribe。
func StructureEvent(name string, parsed ParsedEvent) (map[string]any, []Coverage) {
	switch name {
	case "tool.call", "tool.check":
		return StructureToolInvocation(parsed)
	case "turn.start", "turn.step", "turn.complete":
		return StructureTurnEvent(name, parsed)
	case "agent.spawn":
		return StructureAgentSpawn(parsed)
	case "session.usage":
		return StructureSessionUsage(parsed)
	default:
		if strings.HasPrefix(name, "prompt.") {
			return StructurePromptEvent(name, parsed)
		}
	}
	return map[string]any{}, nil
}

// ExtractToolDescribe 提取 server/tool/scope/isDeferred 与描述原文。缺失字段
// 以 unknown 写入字段并记录 not_observed；描述允许为空字符串，只有字段缺失
// 或类型不符才算未采集。
func ExtractToolDescribe(parsed ParsedEvent) (map[string]any, []Coverage, ToolDescribe) {
	fields := map[string]any{}
	var coverage []Coverage
	describe := ToolDescribe{}

	server, serverOK := eventString(parsed, "server", "provider", "mcp_server", "mcpServer")
	toolRaw, toolOK := eventString(parsed, "tool", "name", "toolName", "tool_name")
	tool := toolRaw
	if toolOK {
		if parsedServer, parsedTool, ok := splitMCPToolName(toolRaw); ok {
			if !serverOK || strings.TrimSpace(server) == "" {
				server = parsedServer
				serverOK = true
			}
			tool = parsedTool
			describe.ToolRef = toolRaw
			fields["tool_ref"] = toolRaw
		}
	}
	if !serverOK || strings.TrimSpace(server) == "" {
		fields["server"] = "unknown"
		coverage = appendCoverage(coverage, Coverage{
			Path: "server", State: CoverageNotObserved, Reason: "tool.describe 未提供 server/provider",
		})
	} else {
		server = strings.TrimSpace(server)
		fields["server"] = server
		describe.ServerKnown = true
	}
	if !toolOK || strings.TrimSpace(tool) == "" {
		fields["tool"] = "unknown"
		coverage = appendCoverage(coverage, Coverage{
			Path: "tool", State: CoverageNotObserved, Reason: "tool.describe 未提供 tool 名称",
		})
	} else {
		tool = strings.TrimSpace(tool)
		fields["tool"] = tool
		describe.ToolKnown = true
	}
	scope, scopeOK := eventString(parsed, "scope")
	if !scopeOK || strings.TrimSpace(scope) == "" {
		fields["scope"] = "unknown"
		coverage = appendCoverage(coverage, Coverage{
			Path: "scope", State: CoverageNotObserved, Reason: "tool.describe 未提供 scope，使用 unknown 作为基线键",
		})
	} else {
		scope = strings.TrimSpace(scope)
		fields["scope"] = scope
		describe.ScopeKnown = true
	}
	describe.Server = fieldString(fields, "server")
	describe.Tool = fieldString(fields, "tool")
	describe.Scope = fieldString(fields, "scope")

	if isDeferred, ok := eventBool(parsed, "isDeferred", "is_deferred"); ok {
		fields["is_deferred"] = isDeferred
		describe.IsDeferred = isDeferred
		describe.DeferredKnown = true
	} else {
		fields["is_deferred"] = "unknown"
		coverage = appendCoverage(coverage, Coverage{
			Path: "is_deferred", State: CoverageNotObserved, Reason: "tool.describe 未提供 isDeferred",
		})
	}
	description, descriptionOK := eventOptionalString(parsed, "description")
	describe.Description = description
	describe.DescriptionKnown = descriptionOK
	if !descriptionOK {
		coverage = appendCoverage(coverage, Coverage{
			Path: "description", State: CoverageNotObserved, Reason: "tool.describe 未提供 description，未计算哈希或漂移",
		})
	}
	return fields, coverage, describe
}

// StructureToolInvocation 为 tool.call/tool.check 保存 server/tool、参数结构
// 摘要、agentId 与只读标记。参数值本身不写入字段。
func StructureToolInvocation(parsed ParsedEvent) (map[string]any, []Coverage) {
	fields := map[string]any{}
	var coverage []Coverage
	server, serverOK := eventString(parsed, "server", "provider", "mcp_server", "mcpServer")
	toolRaw, toolOK := eventString(parsed, "tool", "name", "toolName", "tool_name")
	tool := toolRaw
	if toolOK {
		if parsedServer, parsedTool, ok := splitMCPToolName(toolRaw); ok {
			if !serverOK || strings.TrimSpace(server) == "" {
				server = parsedServer
				serverOK = true
			}
			tool = parsedTool
			fields["tool_ref"] = toolRaw
		}
	}
	if !serverOK || strings.TrimSpace(server) == "" {
		fields["server"] = "unknown"
		coverage = appendCoverage(coverage, Coverage{
			Path: "server", State: CoverageNotObserved, Reason: "工具事件未提供 server/provider",
		})
	} else {
		fields["server"] = strings.TrimSpace(server)
	}
	if !toolOK || strings.TrimSpace(tool) == "" {
		fields["tool"] = "unknown"
		coverage = appendCoverage(coverage, Coverage{
			Path: "tool", State: CoverageNotObserved, Reason: "工具事件未提供 tool 名称",
		})
	} else {
		fields["tool"] = strings.TrimSpace(tool)
	}
	if args, ok := eventValue(parsed, "args", "input", "tool_input", "arguments"); ok {
		fields["args_type"] = jsonKind(args)
		if keys, truncated := objectKeys(args, maxStructureKeys); len(keys) > 0 {
			fields["args_keys"] = keys
			if truncated {
				fields["args_keys_truncated"] = true
			}
		}
		if size, ok := canonicalJSONBytes(args); ok {
			fields["args_bytes"] = size
		}
		switch typed := args.(type) {
		case string:
			fields["args_chars"] = utf8.RuneCountInString(typed)
		case []any:
			fields["args_items"] = len(typed)
		}
	} else {
		coverage = appendCoverage(coverage, Coverage{
			Path: "args", State: CoverageNotObserved, Reason: "工具事件未提供参数，未生成结构摘要",
		})
	}
	if agentID, ok := eventString(parsed, "agentId", "agent_id", "agentID"); ok {
		fields["agent_id"] = agentID
	} else {
		coverage = appendCoverage(coverage, Coverage{
			Path: "agent_id", State: CoverageNotObserved, Reason: "工具事件未提供 agentId",
		})
	}
	if readOnly, ok := eventBool(parsed, "isReadOnly", "is_read_only"); ok {
		fields["is_read_only"] = readOnly
	} else {
		coverage = appendCoverage(coverage, Coverage{
			Path: "is_read_only", State: CoverageNotObserved, Reason: "工具事件未提供 isReadOnly",
		})
	}
	return fields, coverage
}

// StructureTurnEvent 生成 turn.* 的 model/effort/usage/agentId/type/name 摘要。
func StructureTurnEvent(name string, parsed ParsedEvent) (map[string]any, []Coverage) {
	fields := map[string]any{}
	var coverage []Coverage
	extractCommonFields(parsed, fields, &coverage)
	if duration, ok := eventNumber(parsed, "durationMs", "duration_ms"); ok {
		fields["duration_ms"] = duration
	}
	if status, ok := eventString(parsed, "status", "finishReason", "finish_reason", "stopReason", "stop_reason"); ok {
		fields["status"] = status
	}
	coverage = addMissingCoverage(fields, coverage, expectedFields(name))
	return fields, coverage
}

// StructureAgentSpawn 生成 agent.spawn 的委派元数据。
func StructureAgentSpawn(parsed ParsedEvent) (map[string]any, []Coverage) {
	fields := map[string]any{}
	var coverage []Coverage
	extractCommonFields(parsed, fields, &coverage)
	coverage = addMissingCoverage(fields, coverage, expectedFields("agent.spawn"))
	return fields, coverage
}

// StructureSessionUsage 生成 session.usage 的模型与用量摘要。
func StructureSessionUsage(parsed ParsedEvent) (map[string]any, []Coverage) {
	fields := map[string]any{}
	var coverage []Coverage
	extractCommonFields(parsed, fields, &coverage)
	coverage = addMissingCoverage(fields, coverage, expectedFields("session.usage"))
	return fields, coverage
}

// StructurePromptEvent 生成 prompt.* 的长度与标识摘要，不保存 prompt 正文。
func StructurePromptEvent(name string, parsed ParsedEvent) (map[string]any, []Coverage) {
	fields := map[string]any{}
	var coverage []Coverage
	extractCommonFields(parsed, fields, &coverage)
	if prompt, ok := eventValue(parsed, "prompt", "text", "value", "content"); ok {
		switch typed := prompt.(type) {
		case string:
			fields["prompt_chars"] = utf8.RuneCountInString(typed)
		case []any:
			fields["prompt_items"] = len(typed)
		case map[string]any:
			if keys, truncated := objectKeys(typed, maxStructureKeys); len(keys) > 0 {
				fields["prompt_keys"] = keys
				if truncated {
					fields["prompt_keys_truncated"] = true
				}
			}
		default:
			fields["prompt_type"] = jsonKind(prompt)
		}
	} else {
		coverage = appendCoverage(coverage, Coverage{
			Path: "prompt", State: CoverageNotObserved, Reason: "prompt 事件未提供 prompt/text/content",
		})
	}
	coverage = addMissingCoverage(fields, coverage, expectedFields(name))
	return fields, coverage
}

// extractCommonFields 提取 model/effort/usage/agentId/type/name 的稳定摘要。
func extractCommonFields(parsed ParsedEvent, fields map[string]any, coverage *[]Coverage) {
	if model, ok := eventString(parsed, "model", "modelId", "model_id", "modelName", "model_name"); ok {
		fields["model"] = model
	}
	if effort, ok := eventValue(parsed, "effort", "effortLevel", "effort_level", "reasoningEffort", "reasoning_effort"); ok {
		switch typed := effort.(type) {
		case string:
			fields["effort"] = typed
		case json.Number:
			fields["effort"] = typed
		case float64:
			fields["effort"] = typed
		case bool:
			fields["effort"] = typed
		default:
			fields["effort_type"] = jsonKind(effort)
			*coverage = appendCoverage(*coverage, Coverage{
				Path: "effort", State: CoverageUnknown, Reason: "effort 不是标量，只记录了类型",
			})
		}
	}
	if usage, ok := eventValue(parsed, "usage", "tokenUsage", "token_usage"); ok {
		if summary, ok := usageSummary(usage); ok {
			fields["usage"] = summary
		} else {
			fields["usage_type"] = jsonKind(usage)
			*coverage = appendCoverage(*coverage, Coverage{
				Path: "usage", State: CoverageUnknown, Reason: "usage 不包含可记录的数值字段",
			})
		}
	}
	if agentID, ok := eventString(parsed, "agentId", "agent_id", "agentID"); ok {
		fields["agent_id"] = agentID
	}
	if eventType, ok := eventString(parsed, "type", "turnType", "turn_type", "agentType", "agent_type", "kind"); ok {
		fields["type"] = eventType
	}
	if name, ok := eventString(parsed, "name", "agentName", "agent_name", "turnName", "turn_name"); ok {
		fields["name"] = name
	}
}

func expectedFields(event string) []string {
	switch {
	case strings.HasPrefix(event, "turn."):
		return []string{"model", "effort", "usage", "agent_id"}
	case event == "agent.spawn":
		return []string{"agent_id", "type", "name", "model"}
	case event == "session.usage":
		return []string{"model", "effort", "usage", "agent_id"}
	case strings.HasPrefix(event, "prompt."):
		return []string{"type", "name", "agent_id", "model"}
	default:
		return nil
	}
}

func addMissingCoverage(fields map[string]any, coverage []Coverage, expected []string) []Coverage {
	for _, path := range expected {
		if fieldKnown(fields, path) {
			continue
		}
		coverage = appendCoverage(coverage, Coverage{
			Path: path, State: CoverageNotObserved, Reason: "该事件未提供 " + path,
		})
	}
	return coverage
}

// fieldKnown 把“字段存在但只记录了类型”的情况视为已知，避免在已写
// CoverageUnknown 之后再追加一条 not_observed。
func fieldKnown(fields map[string]any, path string) bool {
	if _, ok := fields[path]; ok {
		return true
	}
	switch path {
	case "effort":
		_, ok := fields["effort_type"]
		return ok
	case "usage":
		_, ok := fields["usage_type"]
		return ok
	default:
		return false
	}
}

// eventValue 依次读取 payload、payload.input 与信封顶层字段。
func eventValue(parsed ParsedEvent, keys ...string) (any, bool) {
	for _, key := range keys {
		if value, ok := parsed.Payload[key]; ok {
			return value, true
		}
	}
	if input, ok := parsed.Payload["input"].(map[string]any); ok {
		for _, key := range keys {
			if value, ok := input[key]; ok {
				return value, true
			}
		}
	}
	for _, key := range keys {
		if value, ok := parsed.Envelope[key]; ok {
			return value, true
		}
	}
	return nil, false
}

func eventString(parsed ParsedEvent, keys ...string) (string, bool) {
	value, ok := eventValue(parsed, keys...)
	if !ok {
		return "", false
	}
	text, ok := value.(string)
	if !ok || strings.TrimSpace(text) == "" {
		return "", false
	}
	return text, true
}

// eventOptionalString 返回字符串字段本身（允许空字符串），用于描述等“存在但
// 可以为空”的内容；字段缺失或类型不符时返回 false。
func eventOptionalString(parsed ParsedEvent, keys ...string) (string, bool) {
	value, ok := eventValue(parsed, keys...)
	if !ok {
		return "", false
	}
	text, ok := value.(string)
	return text, ok
}

func eventBool(parsed ParsedEvent, keys ...string) (bool, bool) {
	value, ok := eventValue(parsed, keys...)
	if !ok {
		return false, false
	}
	boolean, ok := value.(bool)
	return boolean, ok
}

func eventNumber(parsed ParsedEvent, keys ...string) (any, bool) {
	value, ok := eventValue(parsed, keys...)
	if !ok {
		return nil, false
	}
	switch value.(type) {
	case json.Number, float64, int, int64:
		return value, true
	default:
		return nil, false
	}
}

func usageSummary(value any) (map[string]any, bool) {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any)
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if len(out) >= maxUsageKeys {
				break
			}
			switch number := typed[key].(type) {
			case json.Number:
				out[key] = number
			case float64:
				out[key] = number
			case int:
				out[key] = number
			case int64:
				out[key] = number
			}
		}
		if len(out) == 0 {
			return nil, false
		}
		return out, true
	case json.Number, float64, int, int64:
		return map[string]any{"value": typed}, true
	default:
		return nil, false
	}
}

func objectKeys(value any, limit int) ([]string, bool) {
	object, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	truncated := false
	if limit > 0 && len(keys) > limit {
		keys = keys[:limit]
		truncated = true
	}
	return keys, truncated
}

func canonicalJSONBytes(value any) (int, bool) {
	data, err := json.Marshal(value)
	if err != nil {
		return 0, false
	}
	return len(data), true
}

func jsonKind(value any) string {
	switch value.(type) {
	case map[string]any:
		return "object"
	case []any:
		return "array"
	case string:
		return "string"
	case json.Number, float64, int, int64:
		return "number"
	case bool:
		return "boolean"
	case nil:
		return "null"
	default:
		return "unknown"
	}
}

func appendCoverage(base []Coverage, extra Coverage) []Coverage {
	for _, existing := range base {
		if existing.Path == extra.Path && existing.State == extra.State && existing.Reason == extra.Reason {
			return base
		}
	}
	return append(base, extra)
}

func fieldString(fields map[string]any, key string) string {
	value, _ := fields[key].(string)
	return value
}
