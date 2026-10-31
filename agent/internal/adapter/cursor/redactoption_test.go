package cursor

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func runCursorHookWithOptions(t *testing.T, p runtime.Policy, input, spoolPath string, opts RuntimeOptions) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := HandleHookWithOptions(strings.NewReader(input), &out, p, spoolPath, "cursor-inst", opts)
	return out.String(), err
}

// TestHandleHookDisablesUpdatedInputRewrite 验证配置开关为 false 时，redact 不得
// 输出 allow+updated_input：无法改写就必须显式降级为 deny，事件记录同样反映真实
// 输出，不能声称已脱敏。
func TestHandleHookDisablesUpdatedInputRewrite(t *testing.T) {
	spoolPath := filepath.Join(t.TempDir(), "events.jsonl")
	out, err := runCursorHookWithOptions(t,
		cursorToolInputPolicy(runtime.ModeBlock, runtime.ActionRedact),
		cursorPreToolInput(t, false), spoolPath,
		RuntimeOptions{RedactAllowUpdatedInput: false},
	)
	if err != nil {
		t.Fatalf("HandleHookWithOptions: %v", err)
	}
	var decision map[string]any
	if err := json.Unmarshal([]byte(out), &decision); err != nil {
		t.Fatalf("决策输出不是 JSON: %v (%q)", err, out)
	}
	if decision["permission"] != "deny" {
		t.Fatalf("允许改写关闭时应 deny，输出 = %q", out)
	}
	if _, ok := decision["updated_input"]; ok {
		t.Fatalf("允许改写关闭时不得输出 updated_input: %q", out)
	}
	records := readSpool(t, spoolPath)
	var found bool
	for _, rec := range records {
		if rec.NativeEventName != policyDecisionEventName {
			continue
		}
		found = true
		if got := rec.Fields["execution_status"]; got != "emitted_deny" {
			t.Fatalf("execution_status = %v，期望 emitted_deny", got)
		}
		if got := rec.Fields["action"]; got != "denied" {
			t.Fatalf("action = %v，期望 denied", got)
		}
	}
	if !found {
		t.Fatal("缺少 AxivowPolicyDecision 记录")
	}
}

// TestHandleHookAllowsUpdatedInputRewriteByDefault 验证默认行为保持不变。
func TestHandleHookAllowsUpdatedInputRewriteByDefault(t *testing.T) {
	out, err := runCursorHookWithOptions(t,
		cursorToolInputPolicy(runtime.ModeBlock, runtime.ActionRedact),
		cursorPreToolInput(t, false), "",
		RuntimeOptions{RedactAllowUpdatedInput: true},
	)
	if err != nil {
		t.Fatalf("HandleHookWithOptions: %v", err)
	}
	if !strings.Contains(out, `"permission":"allow"`) || !strings.Contains(out, `"updated_input"`) {
		t.Fatalf("允许改写时应输出 allow 与 updated_input，输出 = %q", out)
	}
}
