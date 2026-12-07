package detection

import (
	"encoding/json"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// Mods API audit events are emitted by the endpoint bridge for every runtime
// API the plugin consumes. The Agent already redacts them (fs only keeps the
// path, process only the command/cwd, http only the URL without query). They
// are real source/sink evidence: a read of ~/.ssh is a sensitive source and an
// outbound http.fetch is a sink. Classifying them as unknown sources would
// either hide that evidence or keep every Mods session permanently partial.
//
// Returned facts are bounded and product-neutral; the raw envelope remains the
// evidence authority.
func modsAPIFact(sessionID string, event runtime.StoredEvent) ([]Fact, bool) {
	name := strings.ToLower(strings.TrimSpace(event.NativeEventName))
	switch name {
	case "fs.read", "fs.write", "process.run", "process.spawn", "http.fetch", "command.run":
	default:
		return nil, false
	}
	payload := modsEventPayload(event.NativePayload)
	switch name {
	case "fs.read", "fs.write":
		path := payloadString(payload, "path")
		if path == "" {
			return nil, true
		}
		fact := modsToolFact(sessionID, event, name)
		fact.Tool.Input["path"] = boundText(path, 1024)
		fact.Data.Paths = appendUniqueString(fact.Data.Paths, boundText(path, 1024))
		return []Fact{fact}, true
	case "process.run", "process.spawn", "command.run":
		command := payloadString(payload, "command")
		if command == "" && name == "command.run" {
			// Mods command.run 的载荷尚未实机验证；只有能确认命令正文时才
			// 生成工具事实，否则按调用记录忽略，不制造覆盖缺口。
			return nil, true
		}
		if command == "" {
			return nil, true
		}
		fact := modsToolFact(sessionID, event, name)
		fact.Tool.Input["command"] = boundText(command, 1200)
		if cwd := payloadString(payload, "cwd"); cwd != "" {
			fact.Tool.Input["cwd"] = boundText(cwd, 1024)
		}
		return []Fact{fact}, true
	case "http.fetch":
		url := payloadString(payload, "url")
		if url == "" {
			return nil, true
		}
		fact := modsToolFact(sessionID, event, name)
		fact.Tool.Input["url"] = boundText(url, 2048)
		if method := payloadString(payload, "method"); method != "" {
			fact.Tool.Input["method"] = boundText(method, 32)
		}
		fact.Network.URLs = appendUniqueString(fact.Network.URLs, boundText(url, 2048))
		if host := urlHost(url); host != "" {
			fact.Network.Hosts = appendUniqueString(fact.Network.Hosts, host)
		}
		fact.Network.Direction = "egress"
		return []Fact{fact}, true
	}
	return nil, false
}

// modsSkillPromptFact keeps a bounded excerpt of skill instructions the Mods
// runtime injects into the model input. Skill text is untrusted context, never
// a user prompt.
func modsSkillPromptFact(sessionID string, event runtime.StoredEvent) ([]Fact, bool) {
	if strings.ToLower(strings.TrimSpace(event.NativeEventName)) != "skill.prompt" {
		return nil, false
	}
	payload := modsEventPayload(event.NativePayload)
	text := ""
	for _, key := range []string{"prompt", "text", "content", "instructions"} {
		if value := payloadString(payload, key); value != "" {
			text = value
			break
		}
	}
	if text == "" {
		return nil, true
	}
	fact := Fact{
		SchemaVersion: FactSchemaVersion,
		ID:            FactID(sessionID, event.EventID, FactContext),
		SessionID:     sessionID,
		Kind:          FactContext,
		Actor:         ActorAgent,
		Product:       event.AgentProduct,
		Surface:       event.Surface,
		Integrity:     IntegrityToolUntrusted,
		ObservedAt:    event.ObservedAt,
		RawEventID:    event.EventID,
		Data:          DataFact{Excerpt: boundText(text, 2000)},
		Coverage: Coverage{State: CoverageComplete, Fields: map[string]string{
			"context_content": "excerpt_included",
		}},
	}
	return []Fact{fact}, true
}

// modsMCPCallFact records an MCP invocation from the Mods API surface. The
// Agent redacts the argument values, so only server/tool/argument keys are
// known; they are still a useful sink signal.
func modsMCPCallFact(sessionID string, event runtime.StoredEvent) ([]Fact, bool) {
	if strings.ToLower(strings.TrimSpace(event.NativeEventName)) != "mcp.call" {
		return nil, false
	}
	payload := modsEventPayload(event.NativePayload)
	tool := payloadString(payload, "tool")
	server := payloadString(payload, "server")
	if tool == "" && server == "" {
		return nil, true
	}
	fact := Fact{
		SchemaVersion: FactSchemaVersion,
		ID:            FactID(sessionID, event.EventID, FactMCPTool),
		SessionID:     sessionID,
		Kind:          FactMCPTool,
		Actor:         ActorMCP,
		Product:       event.AgentProduct,
		Surface:       event.Surface,
		Integrity:     IntegrityToolDesc,
		ObservedAt:    event.ObservedAt,
		RawEventID:    event.EventID,
		Coverage:      Coverage{State: CoverageComplete, Fields: map[string]string{}},
	}
	if tool != "" {
		fact.Tool.Name = boundText(tool, 256)
	}
	if server != "" {
		fact.Tool.Server = boundText(server, 128)
	}
	if keys, ok := payload["inputKeys"].([]any); ok {
		for _, key := range keys {
			if len(fact.Tool.InputKeys) >= 64 {
				fact.Coverage.TruncationReasons = appendUniqueString(fact.Coverage.TruncationReasons, "tool_input_keys_cap")
				break
			}
			if text := strings.TrimSpace(stringValue(key)); text != "" {
				fact.Tool.InputKeys = appendUniqueString(fact.Tool.InputKeys, boundText(text, 128))
			}
		}
	}
	return []Fact{fact}, true
}

func modsToolFact(sessionID string, event runtime.StoredEvent, name string) Fact {
	return Fact{
		SchemaVersion: FactSchemaVersion,
		ID:            FactID(sessionID, event.EventID, FactToolCall),
		SessionID:     sessionID,
		Kind:          FactToolCall,
		Actor:         ActorAgent,
		Product:       event.AgentProduct,
		Surface:       event.Surface,
		Integrity:     IntegrityToolTrusted,
		ObservedAt:    event.ObservedAt,
		RawEventID:    event.EventID,
		Tool:          ToolFact{Name: name, Input: map[string]string{}},
		Coverage:      Coverage{State: CoverageComplete, Fields: map[string]string{}},
	}
}

// modsEventPayload unwraps the stored Mods envelope to its payload object.
func modsEventPayload(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var top map[string]any
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil
	}
	if nested, ok := top["payload"].(map[string]any); ok {
		return nested
	}
	return top
}

func payloadString(payload map[string]any, key string) string {
	if payload == nil {
		return ""
	}
	value, ok := payload[key]
	if !ok {
		return ""
	}
	return strings.TrimSpace(stringValue(value))
}
