package deepseekharness

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

const (
	bridgeSchemaV1 = "axivow.deepseek-harness.bridge/v1"
	bridgeSchemaV2 = "axivow.deepseek-harness.bridge/v2"
	maxHookBytes   = 1 << 20

	// coverageGapEventName is the plugin's honest report for events it could
	// not deliver or for helper/CLI failures in observe mode.
	coverageGapEventName = "AxivowCoverageGap"
)

// DeepSeek Harness native event names. Durable session events keep their
// upstream names (turn/start, tool/call, …); interception points keep their
// Cordis event names. Agent lifecycle events separate a live Agent run from
// the persistent Session. The list stays in sync with
// runtime.RegisterProductEvents and docs/architecture/deepseek-harness-adapter-hooks.md.
var observeEvents = []string{
	"session/created",
	"session/disposed",
	"agent/created",
	"agent/disposed",
	"agent/status",
	"turn/start", "turn/end",
	"step/start", "step/end",
	"user/message", "assistant/message",
	"tool/call", "tool/result",
	"agent/pre-step",
	"tools/pre-execute",
	// Axivow-produced correlation records. They never carry product payload
	// beyond the call identity and the decision that matched it.
	"AxivowToolOutcome",
	// Axivow 本地控制结果：只含命令身份与取消状态，不含会话正文。
	"AxivowControlResult",
}

// tools/post-execute and tools/result are consumed by the bundle but are not
// registered events: the durable tool/result session event already records the
// same outcome once, and blocking after execution cannot undo side effects.
// Registering them would make policies that can never fire look valid.

// synchronousEvents are the two documented waterfalls the plugin can deny
// before dispatch: the step gate and the tool gate (through a monotonic guard).
var synchronousEvents = []string{"agent/pre-step", "tools/pre-execute"}

// ErrUnknownBridgeEvent rejects events outside the frozen catalog. They are
// recorded as coverage gaps instead of being evaluated by policy.
var ErrUnknownBridgeEvent = errors.New("未知的 DeepSeek Harness 事件")

// BridgeEvent is the envelope the Axivow bundle plugin sends to the Agent.
// v1 envelopes have no event_id/run_id; v2 envelopes carry the stable identity
// generated before the first enqueue.
type BridgeEvent struct {
	RuntimeVersion string          `json:"runtime_version"`
	RuntimeSurface string          `json:"runtime_surface"`
	Schema         string          `json:"schema"`
	EventID        string          `json:"event_id"`
	EventName      string          `json:"event_name"`
	HarnessVersion string          `json:"harness_version"`
	PluginVersion  string          `json:"plugin_version"`
	Profile        string          `json:"profile"`
	ReceivedAtMS   int64           `json:"received_at_ms"`
	Event          json.RawMessage `json:"event"`
	Ctx            json.RawMessage `json:"ctx"`
}

// BridgeV2 reports whether the envelope carries the stable v2 identity.
func (e BridgeEvent) BridgeV2() bool { return e.Schema == bridgeSchemaV2 }

// NativeSchemaVersion is the value recorded on the event, so a v2 source is
// never displayed as an unversioned system.
func (e BridgeEvent) NativeSchemaVersion() string {
	if e.BridgeV2() {
		return "v2"
	}
	return "v1"
}

func parseBridgeEvent(data []byte) (BridgeEvent, error) {
	var event BridgeEvent
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&event); err != nil {
		return event, fmt.Errorf("解析 DeepSeek Harness 桥接信封: %w", err)
	}
	schema := strings.TrimSpace(event.Schema)
	switch schema {
	case bridgeSchemaV1, bridgeSchemaV2:
	default:
		return event, fmt.Errorf("不支持的桥接 schema %q", event.Schema)
	}
	event.Schema = schema
	event.EventID = strings.TrimSpace(event.EventID)
	event.EventName = strings.TrimSpace(event.EventName)
	if !knownBridgeEvent(event.EventName) {
		return event, fmt.Errorf("%w: %s", ErrUnknownBridgeEvent, event.EventName)
	}
	if len(event.Event) == 0 || len(event.Ctx) == 0 {
		return event, errors.New("桥接信封缺少 event 或 ctx")
	}
	if event.BridgeV2() {
		if event.EventID == "" {
			return event, errors.New("v2 信封缺少稳定 event_id")
		}
		ctx := decodeObject(event.Ctx)
		if sessionID := firstString(ctx["session_id"]); sessionID != "" {
			if firstString(ctx["run_id"]) == "" {
				return event, errors.New("v2 信封缺少 run_id")
			}
			if sourceSeq, ok := ctx["source_seq"].(json.Number); ok {
				if value, err := sourceSeq.Int64(); err != nil || value <= 0 {
					return event, errors.New("v2 信封 source_seq 无效")
				}
			} else {
				return event, errors.New("v2 信封缺少 source_seq")
			}
		}
	}
	return event, nil
}

func knownBridgeEvent(name string) bool {
	if name == coverageGapEventName || name == inventoryObservationEventName {
		return true
	}
	for _, candidate := range observeEvents {
		if candidate == name {
			return true
		}
	}
	return false
}
