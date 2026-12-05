package detection

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func batchEvent(id, normalized string) runtime.StoredEvent {
	return productEvent(id, "claude-code", "hook", "PostToolBatch", normalized)
}

// PostToolBatch 在单个事件里携带整批调用与响应；每个调用必须成为独立的
// tool_call / tool_result 事实，且 RawEventID 仍指向原始批次事件。
func TestExtractPostToolBatchExpandsCallsAndResults(t *testing.T) {
	ev := batchEvent("b1", `{"tool_calls":[
		{"tool_name":"Read","tool_use_id":"toolu_1","tool_input":{"file_path":"/tmp/a.txt"},"tool_response":"file body"},
		{"tool_name":"Bash","tool_use_id":"toolu_2","tool_input":{"command":"ls"}}
	]}`)
	facts, reasons := ExtractFacts("s1", []runtime.StoredEvent{ev}, 80)
	if len(reasons) != 0 {
		t.Fatalf("unexpected reasons: %v", reasons)
	}
	var call1, result1, call2, result2 bool
	for _, fact := range facts {
		switch {
		case fact.Kind == FactToolCall && fact.Tool.CallID == "toolu_1":
			call1 = fact.Tool.Name == "Read" && fact.RawEventID == "b1"
		case fact.Kind == FactToolResult && fact.Actor == ActorTool && fact.Tool.CallID == "toolu_1":
			result1 = strings.Contains(fact.Data.Excerpt, "file body") && fact.RawEventID == "b1"
		case fact.Kind == FactToolCall && fact.Tool.CallID == "toolu_2":
			call2 = fact.Tool.Name == "Bash"
		case fact.Kind == FactToolResult && fact.Tool.CallID == "toolu_2":
			result2 = true
		}
	}
	if !call1 || !result1 || !call2 {
		t.Fatalf("batch facts missing: call1=%v result1=%v call2=%v facts=%+v", call1, result1, call2, facts)
	}
	if result2 {
		t.Fatalf("toolu_2 没有 tool_response，不得伪造工具结果事实")
	}
}

// 单个 PreToolUse/PostToolUse 已覆盖的调用，批次不得重复生成事实。
func TestExtractPostToolBatchSkipsFactsAlreadyCaptured(t *testing.T) {
	events := []runtime.StoredEvent{
		productEvent("e1", "claude-code", "hook", "PreToolUse",
			`{"tool_name":"Read","tool_use_id":"toolu_1","tool_input":{"file_path":"/tmp/a.txt"}}`),
		productEvent("e2", "claude-code", "hook", "PostToolUse",
			`{"tool_name":"Read","tool_use_id":"toolu_1","tool_input":{"file_path":"/tmp/a.txt"},"tool_response":"file body"}`),
		batchEvent("b1", `{"tool_calls":[
			{"tool_name":"Read","tool_use_id":"toolu_1","tool_input":{"file_path":"/tmp/a.txt"},"tool_response":"file body"}
		]}`),
	}
	facts, reasons := ExtractFacts("s1", events, 80)
	if len(reasons) != 0 {
		t.Fatalf("unexpected reasons: %v", reasons)
	}
	calls, results := 0, 0
	for _, fact := range facts {
		if fact.Tool.CallID != "toolu_1" {
			continue
		}
		switch fact.Kind {
		case FactToolCall:
			calls++
		case FactToolResult:
			results++
		}
	}
	if calls != 1 || results != 1 {
		t.Fatalf("批次重复生成事实: calls=%d results=%d", calls, results)
	}
}

// PreToolUse 已捕获但 PostToolUse 缺失时，批次用 tool_response 补齐结果事实。
func TestExtractPostToolBatchFillsMissingResult(t *testing.T) {
	events := []runtime.StoredEvent{
		productEvent("e1", "claude-code", "hook", "PreToolUse",
			`{"tool_name":"Read","tool_use_id":"toolu_1","tool_input":{"file_path":"/tmp/a.txt"}}`),
		batchEvent("b1", `{"tool_calls":[
			{"tool_name":"Read","tool_use_id":"toolu_1","tool_input":{"file_path":"/tmp/a.txt"},"tool_response":"file body"}
		]}`),
	}
	facts, reasons := ExtractFacts("s1", events, 80)
	if len(reasons) != 0 {
		t.Fatalf("unexpected reasons: %v", reasons)
	}
	calls, results := 0, 0
	for _, fact := range facts {
		if fact.Tool.CallID != "toolu_1" {
			continue
		}
		switch fact.Kind {
		case FactToolCall:
			calls++
		case FactToolResult:
			results++
			if !strings.Contains(fact.Data.Excerpt, "file body") || fact.RawEventID != "b1" {
				t.Fatalf("补齐的结果事实 = %+v", fact)
			}
		}
	}
	if calls != 1 || results != 1 {
		t.Fatalf("补齐结果失败: calls=%d results=%d", calls, results)
	}
}

// DLP 未完整扫描 tool_calls 时不能把批次事实当作完整证据。
func TestExtractPostToolBatchDeclaresIncompleteCoverage(t *testing.T) {
	ev := batchEvent("b1", `{"tool_calls":[
		{"tool_name":"Read","tool_use_id":"toolu_1","tool_input":{"file_path":"/tmp/a.txt"}}
	]}`)
	ev.FieldCoverage = json.RawMessage(`[{"path":"tool_calls","state":"not_collected","reason":"scan_budget"}]`)
	_, reasons := ExtractFacts("s1", []runtime.StoredEvent{ev}, 80)
	if !hasStringValue(reasons, "batch_tool_calls_incomplete") {
		t.Fatalf("reasons = %v", reasons)
	}
}

// 旧客户端不带 tool_calls 时记录明确缺口，不能退回 unsupported_event_kind。
func TestExtractPostToolBatchWithoutToolCallsDeclaresGap(t *testing.T) {
	facts, reasons := ExtractFacts("s1", []runtime.StoredEvent{batchEvent("b1", `{"note":"old client"}`)}, 80)
	if len(facts) != 0 {
		t.Fatalf("facts = %+v", facts)
	}
	if !hasStringValue(reasons, "posttoolbatch_without_tool_calls") {
		t.Fatalf("reasons = %v", reasons)
	}
	if hasStringValue(reasons, "unsupported_event_kind:posttoolbatch") {
		t.Fatalf("不得再报 unsupported_event_kind:posttoolbatch: %v", reasons)
	}
}
