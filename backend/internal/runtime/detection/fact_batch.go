package detection

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// maxBatchToolCalls bounds one PostToolBatch event so a single batch cannot
// consume the whole fact budget; the caller still enforces the session cap.
const maxBatchToolCalls = 32

// isPostToolBatchEvent reports the normalized Claude Code batch event.
func isPostToolBatchEvent(event runtime.StoredEvent) bool {
	return strings.EqualFold(strings.TrimSpace(event.NativeEventName), "PostToolBatch")
}

// extractBatchFacts converts one PostToolBatch event into per-call facts.
//
// The adapter stores tool_calls as normalized fields, one object per call with
// the same names as the per-tool hook events (tool_name, tool_input,
// tool_use_id, optional tool_response). Each call is re-extracted through the
// normal PreToolUse/PostToolUse paths so paths, URLs, MCP upgrades and
// coverage follow exactly the same rules as individual tool events.
//
// seenCalls/seenResults hold tool_use_ids already covered by individual hook
// events; the batch only fills what the per-tool events did not capture. The
// returned handled flag reports whether the event carried a usable array.
func extractBatchFacts(sessionID string, event runtime.StoredEvent, seenCalls, seenResults map[string]struct{}) (facts []Fact, reasons []string, handled bool) {
	fields := normalizedFields(event)
	rawCalls, ok := fields["tool_calls"].([]any)
	if !ok {
		return nil, nil, false
	}
	handled = true
	for _, reason := range batchCoverageReasons(event.FieldCoverage) {
		reasons = appendUniqueString(reasons, reason)
	}
	for i, raw := range rawCalls {
		if i >= maxBatchToolCalls {
			reasons = appendUniqueString(reasons, "batch_tool_calls_cap")
			break
		}
		call, ok := raw.(map[string]any)
		if !ok {
			reasons = appendUniqueString(reasons, "batch_tool_call_invalid")
			continue
		}
		callID := firstString(call, "tool_use_id", "tool_call_id")
		response, hasResponse := call["tool_response"]
		if response == nil {
			hasResponse = false
		}
		callSeen, resultSeen := false, false
		if callID != "" {
			_, callSeen = seenCalls[callID]
			_, resultSeen = seenResults[callID]
		}
		callFields := map[string]any{
			"tool_name":   firstString(call, "tool_name", "tool", "name"),
			"tool_use_id": callID,
			"tool_input":  call["tool_input"],
		}
		emit := func(name, suffix string, extra map[string]any) {
			payload := make(map[string]any, len(callFields)+len(extra))
			for key, value := range callFields {
				payload[key] = value
			}
			for key, value := range extra {
				payload[key] = value
			}
			normalized, err := json.Marshal(payload)
			if err != nil {
				reasons = appendUniqueString(reasons, "batch_tool_call_invalid")
				return
			}
			synthetic := runtime.StoredEvent{
				EventID:         event.EventID + "#batch" + strconv.Itoa(i) + suffix,
				Sequence:        event.Sequence,
				AgentProduct:    event.AgentProduct,
				ProductVersion:  event.ProductVersion,
				AdapterVersion:  event.AdapterVersion,
				Surface:         event.Surface,
				NativeEventName: name,
				Normalized:      normalized,
				ObservedAt:      event.ObservedAt,
			}
			extracted, reason := ExtractFact(sessionID, synthetic)
			if reason != "" {
				reasons = appendUniqueString(reasons, reason)
			}
			for _, fact := range extracted {
				// Evidence must stay anchored to the stored batch event, not the
				// synthetic per-call id used only for deterministic fact ids.
				fact.RawEventID = event.EventID
				facts = append(facts, fact)
			}
		}
		if !callSeen {
			emit("PreToolUse", "#call", nil)
		}
		if hasResponse && !resultSeen {
			emit("PostToolUse", "#result", map[string]any{"tool_response": response})
		}
	}
	return facts, reasons, handled
}

// batchCoverageReasons reports when DLP could not fully scan tool_calls, so the
// batch facts are not presented as complete evidence.
func batchCoverageReasons(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var entries []struct {
		Path  string `json:"path"`
		State string `json:"state"`
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		return []string{"batch_tool_calls_incomplete"}
	}
	for _, entry := range entries {
		if entry.Path != "tool_calls" && !strings.HasPrefix(entry.Path, "tool_calls.") {
			continue
		}
		switch entry.State {
		case "not_collected", "not_supported", "truncated":
			return []string{"batch_tool_calls_incomplete"}
		}
	}
	return nil
}

// trackToolIDs records which tool_use_ids individual events already produced so
// a later batch event does not duplicate their facts.
func trackToolIDs(facts []Fact, seenCalls, seenResults map[string]struct{}) {
	for _, fact := range facts {
		if fact.Tool.CallID == "" {
			continue
		}
		switch {
		case fact.Kind == FactToolCall:
			seenCalls[fact.Tool.CallID] = struct{}{}
		case fact.Kind == FactToolResult && fact.Actor != ActorAgent:
			seenResults[fact.Tool.CallID] = struct{}{}
		}
	}
}
