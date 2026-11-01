package modsbridge

import (
	"encoding/json"
	"strings"
	"testing"
)

func parsedWithPayload(payload map[string]any) ParsedEvent {
	return ParsedEvent{Payload: payload, Envelope: map[string]any{"payload": payload}}
}

func coverageByPath(items []Coverage) map[string]string {
	out := map[string]string{}
	for _, item := range items {
		out[item.Path] = item.State
	}
	return out
}

func TestExtractToolDescribe(t *testing.T) {
	fields, coverage, describe := ExtractToolDescribe(parsedWithPayload(map[string]any{
		"tool": "mcp__github__search", "description": "Search issues", "isDeferred": true,
	}))
	if fields["server"] != "github" || fields["tool"] != "search" {
		t.Fatalf("server/tool = %v/%v", fields["server"], fields["tool"])
	}
	if fields["tool_ref"] != "mcp__github__search" {
		t.Fatalf("tool_ref = %v", fields["tool_ref"])
	}
	if !describe.ServerKnown || !describe.ToolKnown || !describe.DescriptionKnown || !describe.DeferredKnown {
		t.Fatalf("describe = %+v", describe)
	}
	if describe.Description != "Search issues" || !describe.IsDeferred {
		t.Fatalf("describe 内容 = %+v", describe)
	}
	if fields["scope"] != "unknown" || fields["is_deferred"] != true {
		t.Fatalf("字段 = %+v", fields)
	}
	states := coverageByPath(coverage)
	if states["scope"] != CoverageNotObserved {
		t.Fatalf("scope coverage = %q", states["scope"])
	}
}

func TestExtractToolDescribeMissingFields(t *testing.T) {
	fields, coverage, describe := ExtractToolDescribe(parsedWithPayload(map[string]any{}))
	if fields["server"] != "unknown" || fields["tool"] != "unknown" ||
		fields["scope"] != "unknown" || fields["is_deferred"] != "unknown" {
		t.Fatalf("缺失字段未标 unknown: %+v", fields)
	}
	if describe.DescriptionKnown {
		t.Fatal("缺少 description 时不应标记已知")
	}
	states := coverageByPath(coverage)
	for _, path := range []string{"server", "tool", "scope", "is_deferred", "description"} {
		if states[path] != CoverageNotObserved {
			t.Fatalf("%s coverage = %q", path, states[path])
		}
	}
}

func TestStructureToolInvocationKeepsOnlySummary(t *testing.T) {
	fields, coverage := StructureToolInvocation(parsedWithPayload(map[string]any{
		"server": "github", "tool": "create_issue", "agentId": "a-1", "isReadOnly": false,
		"args": map[string]any{"token": "super-secret", "n": 1},
	}))
	if fields["agent_id"] != "a-1" || fields["is_read_only"] != false {
		t.Fatalf("标识字段 = %+v", fields)
	}
	keys, ok := fields["args_keys"].([]string)
	if !ok || strings.Join(keys, ",") != "n,token" {
		t.Fatalf("args_keys = %+v", fields["args_keys"])
	}
	if _, ok := fields["args_bytes"].(int); !ok {
		t.Fatalf("args_bytes = %+v", fields["args_bytes"])
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "super-secret") {
		t.Fatalf("结构摘要包含参数原文: %s", encoded)
	}
	if len(coverage) != 0 {
		t.Fatalf("完整事件不应产生覆盖缺口: %+v", coverage)
	}
}

func TestStructureTurnEventFieldsAndCoverage(t *testing.T) {
	fields, coverage := StructureTurnEvent("turn.complete", parsedWithPayload(map[string]any{
		"model": "sonnet", "effort": "high", "agentId": "a-1",
		"usage": map[string]any{"input_tokens": 10, "output_tokens": 5},
	}))
	if fields["model"] != "sonnet" || fields["effort"] != "high" || fields["agent_id"] != "a-1" {
		t.Fatalf("turn 字段 = %+v", fields)
	}
	usage, ok := fields["usage"].(map[string]any)
	if !ok || usage["input_tokens"] == nil || usage["output_tokens"] == nil {
		t.Fatalf("usage = %+v", fields["usage"])
	}
	if len(coverage) != 0 {
		t.Fatalf("完整 turn 事件不应产生覆盖缺口: %+v", coverage)
	}

	_, missing := StructureTurnEvent("turn.complete", parsedWithPayload(map[string]any{"model": "sonnet"}))
	states := coverageByPath(missing)
	for _, path := range []string{"effort", "usage", "agent_id"} {
		if states[path] != CoverageNotObserved {
			t.Fatalf("%s coverage = %q", path, states[path])
		}
	}
}

func TestStructurePromptEventKeepsLengthOnly(t *testing.T) {
	fields, _ := StructurePromptEvent("prompt.submit", parsedWithPayload(map[string]any{
		"prompt": "你好世界", "type": "user", "name": "main", "agentId": "root", "model": "sonnet",
	}))
	if fields["prompt_chars"] != 4 {
		t.Fatalf("prompt_chars = %v", fields["prompt_chars"])
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "你好世界") {
		t.Fatalf("结构字段不得包含 prompt 正文: %s", encoded)
	}
}
