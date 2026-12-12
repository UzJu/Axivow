package helper

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/antigravity"
	"github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
	"github.com/UzJu/Axivow/agent/internal/adapter/cline"
	"github.com/UzJu/Axivow/agent/internal/adapter/codex"
	"github.com/UzJu/Axivow/agent/internal/adapter/cursor"
	"github.com/UzJu/Axivow/agent/internal/adapter/hermes"
	"github.com/UzJu/Axivow/agent/internal/adapter/kilocode"
	"github.com/UzJu/Axivow/agent/internal/adapter/openclaw"
	"github.com/UzJu/Axivow/agent/internal/adapter/qoder"
	"github.com/UzJu/Axivow/agent/internal/adapter/workbuddy"
)

// mergeHookOutput applies the contextual judgment to the deterministic output.
// A deterministic deny always wins; otherwise a model deny replaces an empty
// or no-op deterministic output. A nil/empty model decision leaves the
// deterministic output untouched.
func mergeHookOutput(deterministicOutput, judgeDeny []byte) []byte {
	if len(judgeDeny) == 0 || deterministicOutputHeld(deterministicOutput) {
		return deterministicOutput
	}
	return judgeDeny
}

// deterministicOutputHeld reports whether the adapter's stdout is an actual
// block/deny. Such output is authoritative and the contextual model must never
// override it. Empty output and "{}" (WorkBuddy's explicit no-op) are not held.
// Unknown output is kept because it cannot be proven safe to replace.
func deterministicOutputHeld(output []byte) bool {
	trimmed := bytes.TrimSpace(output)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("{}")) {
		return false
	}
	var obj map[string]any
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return true
	}
	if len(obj) == 0 {
		return false
	}
	switch strings.ToLower(stringValue(obj["decision"])) {
	case "block", "deny", "redact", "modify":
		return true
	}
	switch strings.ToLower(stringValue(obj["permission"])) {
	case "deny":
		return true
	case "allow":
		if _, ok := obj["updated_input"]; ok {
			return true
		}
	}
	switch strings.ToLower(stringValue(obj["action"])) {
	case "block", "modify":
		return true
	}
	if strings.ToLower(stringValue(obj["outcome"])) == "block" {
		return true
	}
	if cancel, ok := obj["cancel"].(bool); ok && cancel {
		return true
	}
	if block, ok := obj["block"].(bool); ok && block {
		return true
	}
	if cont, ok := obj["continue"].(bool); ok && !cont {
		return true
	}
	if _, ok := obj["updated_input"]; ok {
		return true
	}
	// OpenClaw's redact returns the complete replacement params object.
	if _, ok := obj["params"]; ok {
		return true
	}
	if hso, ok := obj["hookSpecificOutput"].(map[string]any); ok {
		switch strings.ToLower(stringValue(hso["permissionDecision"])) {
		case "deny":
			return true
		case "allow":
			if raw, ok := hso["updatedInput"]; ok && raw != nil {
				return true
			}
		}
		if decision, ok := hso["decision"].(map[string]any); ok {
			if strings.ToLower(stringValue(decision["behavior"])) == "deny" {
				return true
			}
		}
	}
	return false
}

// NativeDeny is the exported product-native deny builder. The Hook CLI uses it
// for policy-driven denies outside the helper (for example oversize input).
func NativeDeny(product adapter.ProductID, eventName, reason string) []byte {
	return judgeDenyFor(product, eventName, reason)
}

func judgeDenyFor(product adapter.ProductID, eventName, reason string) []byte {
	switch product {
	case "antigravity":
		return antigravity.JudgeDeny(eventName, reason)
	case "claude-code":
		return claudecode.JudgeDeny(eventName, reason)
	case "codex":
		return codex.JudgeDeny(eventName, reason)
	case "cursor":
		return cursor.JudgeDeny(eventName, reason)
	case "kilocode":
		return kilocode.JudgeDeny(reason)
	case "qoder", "qoder-cn":
		return qoder.JudgeDeny(eventName, reason)
	case "workbuddy":
		return workbuddy.JudgeDeny(eventName, reason)
	case "hermes":
		return hermes.JudgeDeny(eventName, reason)
	case "cline":
		return cline.JudgeDeny(eventName, reason)
	case "openclaw":
		return openclaw.JudgeDeny(eventName, reason)
	case "deepseek-harness":
		// DeepSeek Harness 只接受两个同步控制点的类型化决策；输出形状与
		// adapter/deepseekharness 的 hookResponse 一致（该 adapter 未导出
		// JudgeDeny）。非同步事件不输出决策。
		switch eventName {
		case "agent/pre-step", "tools/pre-execute":
			data, err := json.Marshal(map[string]string{"action": "deny", "reason": reason})
			if err != nil {
				return nil
			}
			return append(data, '\n')
		default:
			return nil
		}
	default:
		return nil
	}
}
