package openclaw

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const (
	bridgeSchema = "axivow.openclaw.bridge/v1"
	maxHookBytes = 1 << 20
)

// ErrUnknownBridgeEvent rejects events outside the frozen P0 catalog. They are
// recorded as coverage gaps instead of being evaluated by policy.
var ErrUnknownBridgeEvent = errors.New("未知的 OpenClaw 事件")

// BridgeEvent is the envelope the OpenClaw bridge plugin sends to the Agent.
type BridgeEvent struct {
	Schema         string          `json:"schema"`
	EventName      string          `json:"event_name"`
	GatewayVersion string          `json:"gateway_version"`
	PluginVersion  string          `json:"plugin_version"`
	ReceivedAtMS   int64           `json:"received_at_ms"`
	Event          json.RawMessage `json:"event"`
	Ctx            json.RawMessage `json:"ctx"`
}

func parseBridgeEvent(data []byte) (BridgeEvent, error) {
	var event BridgeEvent
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&event); err != nil {
		return event, fmt.Errorf("解析 OpenClaw 桥接信封: %w", err)
	}
	if strings.TrimSpace(event.Schema) != bridgeSchema {
		return event, fmt.Errorf("不支持的桥接 schema %q", event.Schema)
	}
	event.EventName = strings.TrimSpace(event.EventName)
	if !knownBridgeEvent(event.EventName) {
		return event, fmt.Errorf("%w: %s", ErrUnknownBridgeEvent, event.EventName)
	}
	if len(event.Event) == 0 || len(event.Ctx) == 0 {
		return event, errors.New("桥接信封缺少 event 或 ctx")
	}
	return event, nil
}

func knownBridgeEvent(name string) bool {
	switch name {
	case "session_start", "session_end",
		"before_agent_run", "llm_input", "llm_output",
		"before_tool_call", "after_tool_call", "agent_end",
		"message_received", "message_sent",
		"before_compaction", "after_compaction",
		"subagent_spawned", "subagent_ended",
		// 旧版兼容事件（2026.4.x 无 before_agent_run）：只观察，不参与决策。
		"before_agent_start", "before_prompt_build":
		return true
	default:
		return false
	}
}
