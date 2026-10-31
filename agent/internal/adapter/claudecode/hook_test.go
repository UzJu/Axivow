package claudecode

import (
	"bytes"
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
	if err := HandleHook(strings.NewReader(input), &out, p, ""); err != nil {
		t.Fatalf("HandleHook: %v", err)
	}
	return out.String()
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
