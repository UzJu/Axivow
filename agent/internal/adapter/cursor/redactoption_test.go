package cursor

import (
	"bytes"
	"fmt"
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

// TestHandleHookObserveOnlyRedactRegardlessOfRewriteOption 验证 Cursor 未实机
// 验证时，无论改写开关如何，redact 都只记录 would_redact，不输出任何决策。
func TestHandleHookObserveOnlyRedactRegardlessOfRewriteOption(t *testing.T) {
	for _, allow := range []bool{false, true} {
		t.Run(fmt.Sprintf("allow_updated_input=%v", allow), func(t *testing.T) {
			spoolPath := filepath.Join(t.TempDir(), "events.jsonl")
			out, err := runCursorHookWithOptions(t,
				cursorToolInputPolicy(runtime.ModeBlock, runtime.ActionRedact),
				cursorPreToolInput(t, false), spoolPath,
				RuntimeOptions{RedactAllowUpdatedInput: allow},
			)
			if err != nil {
				t.Fatalf("HandleHookWithOptions: %v", err)
			}
			if out != "" {
				t.Fatalf("未实机验证时不得输出 allow/deny，实际 %q", out)
			}
			records := readSpool(t, spoolPath)
			var found bool
			for _, rec := range records {
				if rec.NativeEventName != policyDecisionEventName {
					continue
				}
				found = true
				if got := rec.Fields["execution_status"]; got != "not_applied" {
					t.Fatalf("execution_status = %v，期望 not_applied", got)
				}
				if got := rec.Fields["action"]; got != "would_redact" {
					t.Fatalf("action = %v，期望 would_redact", got)
				}
			}
			if !found {
				t.Fatal("缺少 AxivowPolicyDecision 记录")
			}
		})
	}
}
