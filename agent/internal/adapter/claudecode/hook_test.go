package claudecode

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func denyPromptPolicy(mode runtime.Mode) runtime.Policy {
	return runtime.Policy{
		Version: "1",
		Mode:    mode,
		Rules: []runtime.Rule{
			{ID: "mask-api-keys", Priority: 100, Event: "UserPromptSubmit", Detector: "secret.api_key", Action: runtime.ActionDeny},
		},
	}
}

func runHook(t *testing.T, p runtime.Policy, input string) string {
	t.Helper()
	var out bytes.Buffer
	if err := HandleHook(strings.NewReader(input), &out, p, "", "inst-test"); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	return out.String()
}

func TestHookRedactsPreToolUseInput(t *testing.T) {
	p := runtime.Policy{
		Version: "1",
		Mode:    runtime.ModeBlock,
		Rules: []runtime.Rule{{
			ID: "redact-secrets", Priority: 100, Event: "PreToolUse",
			Field: "tool_input", Detector: "secret.api_key",
			Action: runtime.ActionRedact, Replacement: "[REDACTED]",
		}},
	}
	out := runHook(t, p, `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"echo sk-ant-api0123456789abcdef"}}`)
	if !strings.Contains(out, `"permissionDecision":"allow"`) {
		t.Fatalf("redact 应以 allow 放行改写后的输入，输出=%q", out)
	}
	if !strings.Contains(out, `"updatedInput"`) || !strings.Contains(out, "[REDACTED]") {
		t.Fatalf("应返回 updatedInput 且应用 replacement，输出=%q", out)
	}
	if strings.Contains(out, "sk-ant-api0123456789abcdef") {
		t.Fatalf("输出泄漏原始密钥: %q", out)
	}
}

func TestHookDoesNotRewriteUserPromptSubmit(t *testing.T) {
	// 规则只针对 PreToolUse，UserPromptSubmit 不应被改写或阻断。
	p := runtime.Policy{
		Version: "1",
		Mode:    runtime.ModeBlock,
		Rules: []runtime.Rule{{
			ID: "redact-secrets", Priority: 100, Event: "PreToolUse",
			Field: "tool_input", Detector: "secret.api_key",
			Action: runtime.ActionRedact, Replacement: "[REDACTED]",
		}},
	}
	out := runHook(t, p, `{"hook_event_name":"UserPromptSubmit","session_id":"s1","prompt":"sk-ant-api0123456789abcdef"}`)
	if strings.TrimSpace(out) != "" {
		t.Fatalf("UserPromptSubmit 不应被改写或阻断，输出=%q", out)
	}
}

func TestHookBlocksSecretOnUserPromptSubmit(t *testing.T) {
	p := denyPromptPolicy(runtime.ModeBlock)
	out := runHook(t, p, `{"hook_event_name":"UserPromptSubmit","session_id":"s1","prompt":"请用 sk-ant-api0123456789abcdef 调用"}`)
	if !strings.Contains(out, `"decision":"block"`) {
		t.Fatalf("应阻断含密钥的输入，输出=%q", out)
	}
}

func TestHookObserveDoesNotBlock(t *testing.T) {
	p := denyPromptPolicy(runtime.ModeObserve)
	out := runHook(t, p, `{"hook_event_name":"UserPromptSubmit","session_id":"s1","prompt":"请用 sk-ant-api0123456789abcdef 调用"}`)
	if strings.TrimSpace(out) != "" {
		t.Fatalf("Observe 模式不应输出阻断决策，输出=%q", out)
	}
}

func TestHookAllowsCleanPrompt(t *testing.T) {
	p := denyPromptPolicy(runtime.ModeBlock)
	out := runHook(t, p, `{"hook_event_name":"UserPromptSubmit","session_id":"s1","prompt":"普通的用户输入"}`)
	if strings.TrimSpace(out) != "" {
		t.Fatalf("无密钥输入不应阻断，输出=%q", out)
	}
}

func TestHookPreservesUnknownFields(t *testing.T) {
	// 未知字段不应导致解析失败，且策略仍能评估。
	p := denyPromptPolicy(runtime.ModeBlock)
	out := runHook(t, p, `{"hook_event_name":"UserPromptSubmit","session_id":"s1","prompt":"含 sk-ant-abc1234567890 的输入","unknown_future_field":42}`)
	if !strings.Contains(out, `"decision":"block"`) {
		t.Fatalf("未知字段不应影响阻断决策，输出=%q", out)
	}
}

func TestHookBlocksSecretInToolInput(t *testing.T) {
	p := runtime.Policy{
		Version: "1",
		Mode:    runtime.ModeBlock,
		Rules: []runtime.Rule{
			{ID: "deny-secret-tool", Priority: 100, Event: "PreToolUse", Detector: "secret.api_key", Action: runtime.ActionDeny},
		},
	}
	out := runHook(t, p, `{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"export KEY=sk-ant-0123456789abcdef"}}`)
	if !strings.Contains(out, `"permissionDecision":"deny"`) {
		t.Fatalf("tool_input 中的密钥应触发阻断，输出=%q", out)
	}
}

func TestHookSpoolContainsNoSecrets(t *testing.T) {
	dir := t.TempDir()
	spool := dir + "/events.jsonl"
	p := runtime.DefaultObservePolicy()
	var out bytes.Buffer
	if err := HandleHook(strings.NewReader(`{"hook_event_name":"PreToolUse","session_id":"s1","tool_name":"Bash","tool_input":{"command":"export KEY=sk-ant-0123456789abcdef"}}`), &out, p, spool, "inst-test"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(spool)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "sk-ant-0123456789abcdef") {
		t.Fatalf("spool 中泄漏了密钥: %s", data)
	}
	if !strings.Contains(string(data), "[已脱敏:secret.api_key]") {
		t.Fatalf("spool 未见脱敏占位符: %s", data)
	}
	if !strings.Contains(string(data), "field_coverage") {
		t.Fatal("spool 应记录字段覆盖状态")
	}
}
