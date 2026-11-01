package workbuddy

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/integration/ruleexec"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestWriteNoOpinionWritesEmptyObject(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteDecision(&buf, HookEvent{HookEventName: "PostToolUse"}, runtime.Decision{}, nil); err != nil {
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
	if err := WriteDecision(&buf, e, d, nil); err != nil {
		t.Fatal(err)
	}
	want := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"` +
		ruleexec.BrandReason("命中策略：禁止读取凭证") + `"}}`
	if strings.TrimSpace(buf.String()) != want {
		t.Fatalf("got %s, want %s", buf.String(), want)
	}
}

func TestRedactRequiresUnattendedMode(t *testing.T) {
	e := HookEvent{HookEventName: "PreToolUse", ToolName: "Bash", PermissionMode: "default"}
	redacted := json.RawMessage(`{"command":"echo sk-[已脱敏:api_key]"}`)
	if reason := UpdatedInputRejection(e, redacted); reason == "" {
		t.Fatal("default mode must reject automatic rewrite")
	}
	e.PermissionMode = "bypassPermissions"
	if reason := UpdatedInputRejection(e, redacted); reason != "" {
		t.Fatalf("bypassPermissions should allow rewrite, got %q", reason)
	}
}

func TestPromptSubmitBlockGolden(t *testing.T) {
	var buf bytes.Buffer
	d := runtime.Decision{Action: runtime.ActionDeny, Reason: "命中策略"}
	if err := WriteDecision(&buf, HookEvent{HookEventName: "UserPromptSubmit"}, d, nil); err != nil {
		t.Fatal(err)
	}
	want := `{"continue":false,"reason":"` + ruleexec.BrandReason("命中策略") + `"}`
	if strings.TrimSpace(buf.String()) != want {
		t.Fatalf("got %s, want %s", buf.String(), want)
	}
}

func TestPreToolUseRedactAllowGolden(t *testing.T) {
	var buf bytes.Buffer
	e := HookEvent{HookEventName: "PreToolUse", ToolName: "Bash", PermissionMode: "bypassPermissions"}
	d := runtime.Decision{Action: runtime.ActionRedact, Reason: "命中 DLP 规则"}
	redacted := json.RawMessage(`{"command":"grep -rn 'sk-[REDACTED]' src/"}`)
	if err := WriteDecision(&buf, e, d, redacted); err != nil {
		t.Fatal(err)
	}
	want := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","updatedInput":{"command":"grep -rn 'sk-[REDACTED]' src/"}}}`
	if strings.TrimSpace(buf.String()) != want {
		t.Fatalf("got %s, want %s", buf.String(), want)
	}
}

func TestPreToolUseRedactDeniedInDefaultMode(t *testing.T) {
	var buf bytes.Buffer
	e := HookEvent{HookEventName: "PreToolUse", ToolName: "Bash", PermissionMode: "default"}
	d := runtime.Decision{Action: runtime.ActionRedact, Reason: "命中策略"}
	redacted := json.RawMessage(`{"command":"echo [REDACTED]"}`)
	if err := WriteDecision(&buf, e, d, redacted); err != nil {
		t.Fatal(err)
	}
	want := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"` +
		ruleexec.BrandReason("脱敏决策需要用户审批，无法自动改写工具输入（命中策略）") + `"}}`
	if strings.TrimSpace(buf.String()) != want {
		t.Fatalf("got %s, want %s", buf.String(), want)
	}
}

func TestPreToolUseDenyFallbackReason(t *testing.T) {
	var buf bytes.Buffer
	e := HookEvent{HookEventName: "PreToolUse", ToolName: "Bash"}
	if err := WriteDecision(&buf, e, runtime.Decision{Action: runtime.ActionDeny}, nil); err != nil {
		t.Fatal(err)
	}
	want := `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"` +
		ruleexec.BrandReason("策略拒绝，无附加原因") + `"}}`
	if strings.TrimSpace(buf.String()) != want {
		t.Fatalf("got %s, want %s", buf.String(), want)
	}
}

func TestPreToolUseAllowDecisionWritesEmptyObject(t *testing.T) {
	var buf bytes.Buffer
	e := HookEvent{HookEventName: "PreToolUse", ToolName: "Bash"}
	if err := WriteDecision(&buf, e, runtime.Decision{}, nil); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(buf.String()); got != "{}" {
		t.Fatalf("no-op output = %q, want {}", got)
	}
}

func TestPromptSubmitNonDenyWritesEmptyObject(t *testing.T) {
	var buf bytes.Buffer
	d := runtime.Decision{Action: runtime.ActionRedact}
	if err := WriteDecision(&buf, HookEvent{HookEventName: "UserPromptSubmit"}, d, nil); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(buf.String()); got != "{}" {
		t.Fatalf("no-op output = %q, want {}", got)
	}
}

func TestPromptSubmitDenyFallbackReason(t *testing.T) {
	var buf bytes.Buffer
	d := runtime.Decision{Action: runtime.ActionDeny}
	if err := WriteDecision(&buf, HookEvent{HookEventName: "UserPromptSubmit"}, d, nil); err != nil {
		t.Fatal(err)
	}
	want := `{"continue":false,"reason":"` + ruleexec.BrandReason("策略阻止，无附加原因") + `"}`
	if strings.TrimSpace(buf.String()) != want {
		t.Fatalf("got %s, want %s", buf.String(), want)
	}
}

func TestUpdatedInputRejection(t *testing.T) {
	valid := json.RawMessage(`{"command":"echo [REDACTED]"}`)
	tests := []struct {
		name     string
		event    HookEvent
		redacted json.RawMessage
		want     string
	}{
		{
			name:     "unknown permission mode",
			event:    HookEvent{ToolName: "Bash", PermissionMode: "default"},
			redacted: valid,
			want:     reasonRedactNeedsApproval,
		},
		{
			name:     "missing tool name",
			event:    HookEvent{PermissionMode: "bypassPermissions"},
			redacted: valid,
			want:     reasonRedactMissingTool,
		},
		{
			name:     "empty redacted input",
			event:    HookEvent{ToolName: "Bash", PermissionMode: "bypassPermissions"},
			redacted: nil,
			want:     reasonRedactSerialize,
		},
		{
			name:     "invalid json",
			event:    HookEvent{ToolName: "Bash", PermissionMode: "bypassPermissions"},
			redacted: json.RawMessage(`{`),
			want:     reasonRedactSerialize,
		},
		{
			name:     "trailing garbage after object",
			event:    HookEvent{ToolName: "Bash", PermissionMode: "bypassPermissions"},
			redacted: json.RawMessage(`{"command":"x"}garbage`),
			want:     reasonRedactSerialize,
		},
		{
			name:     "non object input",
			event:    HookEvent{ToolName: "Bash", PermissionMode: "bypassPermissions"},
			redacted: json.RawMessage(`["ls"]`),
			want:     reasonRedactNonObject,
		},
		{
			name:     "command tool with args only",
			event:    HookEvent{ToolName: "Bash", PermissionMode: "bypassPermissions"},
			redacted: json.RawMessage(`{"args":["ls"]}`),
			want:     reasonRedactCommand,
		},
		{
			name:     "command tool with non-string command",
			event:    HookEvent{ToolName: "execute_command", PermissionMode: "acceptEdits"},
			redacted: json.RawMessage(`{"command":42}`),
			want:     reasonRedactCommand,
		},
		{
			name:     "bash allows rewrite",
			event:    HookEvent{ToolName: "Bash", PermissionMode: "acceptEdits"},
			redacted: valid,
			want:     "",
		},
		{
			name:     "single value with trailing whitespace allows rewrite",
			event:    HookEvent{ToolName: "Bash", PermissionMode: "bypassPermissions"},
			redacted: json.RawMessage("{\"command\":\"x\"}\n"),
			want:     "",
		},
		{
			name:     "execute_command allows rewrite",
			event:    HookEvent{ToolName: "execute_command", PermissionMode: "bypassPermissions"},
			redacted: valid,
			want:     "",
		},
		{
			name:     "PowerShell allows rewrite",
			event:    HookEvent{ToolName: "PowerShell", PermissionMode: "bypassPermissions"},
			redacted: valid,
			want:     "",
		},
		{
			name:     "powershell allows rewrite",
			event:    HookEvent{ToolName: "powershell", PermissionMode: "bypassPermissions"},
			redacted: valid,
			want:     "",
		},
		{
			name:     "other tool allows object rewrite",
			event:    HookEvent{ToolName: "Read", PermissionMode: "acceptEdits"},
			redacted: json.RawMessage(`{"file_path":"/tmp/notes.txt"}`),
			want:     "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := UpdatedInputRejection(tt.event, tt.redacted); got != tt.want {
				t.Fatalf("UpdatedInputRejection() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRedactedToolInputReplacesPlaceholders(t *testing.T) {
	in := map[string]any{"command": "echo [已脱敏:api_key]"}
	got := RedactedToolInput(in, "[REDACTED]")
	want := `{"command":"echo [REDACTED]"}`
	if string(got) != want {
		t.Fatalf("RedactedToolInput() = %s, want %s", got, want)
	}
	if in["command"] != "echo [已脱敏:api_key]" {
		t.Fatalf("input map was mutated: %v", in)
	}
}

func TestRedactedToolInputUnencodable(t *testing.T) {
	if got := RedactedToolInput(nil, ""); got != nil {
		t.Fatalf("nil input = %s, want nil", got)
	}
	if got := RedactedToolInput(map[string]any{"f": func() {}}, ""); got != nil {
		t.Fatalf("unencodable input = %s, want nil", got)
	}
}
