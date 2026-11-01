package rulepack

import (
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// TestMemoryEventCoverageObserved 验证 InstructionsLoaded/FileChanged 字段
// 齐备时逐项标记 observed，且不新增规则命中。
func TestMemoryEventCoverageObserved(t *testing.T) {
	event := adapter.RuntimeEvent{
		Product:         "claude-code",
		NativeEventName: "InstructionsLoaded",
		Fields: map[string]any{
			"file_path":         "/repo/CLAUDE.md",
			"memory_type":       "project",
			"load_reason":       "session_start",
			"globs":             []any{"**/*.md"},
			"trigger_file_path": "/repo/AGENTS.md",
			"parent_file_path":  "/repo/.claude/CLAUDE.md",
			"file_hash":         "abc123",
		},
	}
	result := Evaluate(event, nil)
	if len(result.Findings) != 0 {
		t.Fatalf("记忆事件不应命中规则：%#v", result.Findings)
	}
	states := map[string]runtime.CoverageState{}
	for _, c := range result.Coverage {
		states[c.Path] = c.State
	}
	for _, field := range memoryEventFields["InstructionsLoaded"] {
		if states[field] != runtime.CoverageObserved {
			t.Errorf("%s 覆盖 = %q，期望 observed", field, states[field])
		}
	}
}

// TestMemoryEventCoverageMissing 验证字段缺失时记录 not_collected 并带原因。
func TestMemoryEventCoverageMissing(t *testing.T) {
	event := adapter.RuntimeEvent{
		Product:         "claude-code",
		NativeEventName: "FileChanged",
		Fields:          map[string]any{"event": "change", "file_path": "/repo/CLAUDE.md"},
	}
	result := Evaluate(event, nil)
	states := map[string]runtime.CoverageState{}
	reasons := map[string]string{}
	for _, c := range result.Coverage {
		states[c.Path] = c.State
		reasons[c.Path] = c.Reason
	}
	if states["event"] != runtime.CoverageObserved {
		t.Fatalf("event 覆盖 = %q", states["event"])
	}
	for _, field := range []string{"directory", "file_hash", "trigger_file_path", "parent_file_path"} {
		if states[field] != runtime.CoverageNotCollected {
			t.Errorf("缺失字段 %s 覆盖 = %q，期望 not_collected", field, states[field])
		}
		if !strings.Contains(reasons[field], "未") && !strings.Contains(reasons[field], "无法") {
			t.Errorf("缺失字段 %s 原因 = %q", field, reasons[field])
		}
	}
}

// TestMemoryEventCoverageIgnoresOtherEvents 验证普通事件不产生记忆字段覆盖。
func TestMemoryEventCoverageIgnoresOtherEvents(t *testing.T) {
	result := Evaluate(bash("ls"), nil)
	for _, c := range result.Coverage {
		for _, field := range memoryEventFields["InstructionsLoaded"] {
			if c.Path == field {
				t.Fatalf("PreToolUse 不应产生记忆字段覆盖 %q", field)
			}
		}
	}
}
