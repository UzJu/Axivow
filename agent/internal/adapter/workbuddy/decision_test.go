package workbuddy

import (
	"bytes"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestWriteNoOpinionWritesEmptyObject(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteDecision(&buf, HookEvent{HookEventName: "PostToolUse"}, runtime.Decision{}); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(buf.String()); got != "{}" {
		t.Fatalf("no-op output = %q, want {}", got)
	}
}

func TestPreToolUseDenyGolden(t *testing.T) {
	var buf bytes.Buffer
	e := HookEvent{HookEventName: "PreToolUse", ToolName: "Bash", PermissionMode: "default"}
	d := runtime.Decision{Action: runtime.ActionDeny, Reason: "命中策略：禁止读取凭证"}
	if err := WriteDecision(&buf, e, d); err != nil {
		t.Fatal(err)
	}
	want := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"` +
		runtime.BrandReason("命中策略：禁止读取凭证") + `"}}`
	if strings.TrimSpace(buf.String()) != want {
		t.Fatalf("got %s, want %s", buf.String(), want)
	}
}

func TestPromptSubmitBlockGolden(t *testing.T) {
	var buf bytes.Buffer
	d := runtime.Decision{Action: runtime.ActionDeny, Reason: "命中策略"}
	if err := WriteDecision(&buf, HookEvent{HookEventName: "UserPromptSubmit"}, d); err != nil {
		t.Fatal(err)
	}
	want := `{"continue":false,"reason":"` + runtime.BrandReason("命中策略") + `"}`
	if strings.TrimSpace(buf.String()) != want {
		t.Fatalf("got %s, want %s", buf.String(), want)
	}
}

func TestPreToolUseDenyFallbackReason(t *testing.T) {
	var buf bytes.Buffer
	e := HookEvent{HookEventName: "PreToolUse", ToolName: "Bash"}
	if err := WriteDecision(&buf, e, runtime.Decision{Action: runtime.ActionDeny}); err != nil {
		t.Fatal(err)
	}
	want := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"` +
		runtime.BrandReason("策略拒绝，无附加原因") + `"}}`
	if strings.TrimSpace(buf.String()) != want {
		t.Fatalf("got %s, want %s", buf.String(), want)
	}
}

func TestPreToolUseAllowDecisionWritesEmptyObject(t *testing.T) {
	var buf bytes.Buffer
	e := HookEvent{HookEventName: "PreToolUse", ToolName: "Bash"}
	if err := WriteDecision(&buf, e, runtime.Decision{}); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(buf.String()); got != "{}" {
		t.Fatalf("no-op output = %q, want {}", got)
	}
}

func TestPromptSubmitNonDenyWritesEmptyObject(t *testing.T) {
	var buf bytes.Buffer
	d := runtime.Decision{WouldAction: runtime.ActionDeny}
	if err := WriteDecision(&buf, HookEvent{HookEventName: "UserPromptSubmit"}, d); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(buf.String()); got != "{}" {
		t.Fatalf("no-op output = %q, want {}", got)
	}
}

func TestPromptSubmitDenyFallbackReason(t *testing.T) {
	var buf bytes.Buffer
	d := runtime.Decision{Action: runtime.ActionDeny}
	if err := WriteDecision(&buf, HookEvent{HookEventName: "UserPromptSubmit"}, d); err != nil {
		t.Fatal(err)
	}
	want := `{"continue":false,"reason":"` + runtime.BrandReason("策略阻止，无附加原因") + `"}`
	if strings.TrimSpace(buf.String()) != want {
		t.Fatalf("got %s, want %s", buf.String(), want)
	}
}
