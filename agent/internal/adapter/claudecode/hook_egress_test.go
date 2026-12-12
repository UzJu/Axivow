package claudecode

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

const egressBlockBundleDoc = `apiVersion: axivow/v1
kind: RuntimePolicyBundle
spec:
  runtime:
    version: rev-1
    mode: block
    egress:
      revision: "1"
      default_action: allow
      unknown_class_action: observe
      rules:
        - id: block-deepseek
          action: block
          hosts: ["api.deepseek.com"]
          ports: [443]
      enforcement:
        config: off
        dns: enforce
        ip_rules: observe
        proxy: off
        fail_mode: hold
  sensitive:
    version: none
    mode: observe
`

const egressIPRulesBundleDoc = `apiVersion: axivow/v1
kind: RuntimePolicyBundle
spec:
  runtime:
    version: rev-1
    mode: block
    egress:
      revision: "1"
      default_action: allow
      unknown_class_action: observe
      notice:
        blocked: "自定义拦截：{address}（{rule}）"
      rules:
        - id: block-deepseek
          action: block
          hosts: ["api.deepseek.com"]
          ports: [443]
      enforcement:
        config: off
        dns: enforce
        ip_rules: enforce
        proxy: off
        fail_mode: hold
  sensitive:
    version: none
    mode: observe
`

const egressNoLayerBundleDoc = `apiVersion: axivow/v1
kind: RuntimePolicyBundle
spec:
  runtime:
    version: rev-1
    mode: block
    egress:
      revision: "1"
      default_action: allow
      unknown_class_action: observe
      rules:
        - id: block-deepseek
          action: block
          hosts: ["api.deepseek.com"]
          ports: [443]
      enforcement:
        config: off
        dns: off
        ip_rules: off
        proxy: off
        fail_mode: hold
  sensitive:
    version: none
    mode: observe
`

const egressObserveModeBundleDoc = `apiVersion: axivow/v1
kind: RuntimePolicyBundle
spec:
  runtime:
    version: rev-1
    mode: observe
    egress:
      revision: "1"
      default_action: allow
      unknown_class_action: observe
      rules:
        - id: block-deepseek
          action: block
          hosts: ["api.deepseek.com"]
          ports: [443]
      enforcement:
        config: off
        dns: enforce
        ip_rules: off
        proxy: off
        fail_mode: hold
  sensitive:
    version: none
    mode: observe
`

// TestEgressBlockNoticeOnPromptSubmit：模型地址命中拦截策略时，用户继续提问
// 必须得到可见提示，但提问本身不被阻断。提示只能按实际启用的执行层描述拦截
// 效果，不能把仅配置 DNS 层或未启用执行层的策略说成已拦截。
func TestEgressBlockNoticeOnPromptSubmit(t *testing.T) {
	const input = `{"hook_event_name":"UserPromptSubmit","session_id":"s1","prompt":"继续"}`
	t.Setenv("ANTHROPIC_BASE_URL", "https://api.deepseek.com/anthropic")

	run := func(t *testing.T, doc, want, reject string) string {
		t.Helper()
		bundle, err := runtime.ParsePolicyBundle([]byte(doc), "v1")
		if err != nil {
			t.Fatalf("ParsePolicyBundle: %v", err)
		}
		var out bytes.Buffer
		if err := HandleHook(strings.NewReader(input), &out, bundle, "", "inst-test"); err != nil {
			t.Fatalf("HandleHook: %v", err)
		}
		var parsed map[string]any
		if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
			t.Fatalf("输出不是有效 JSON: %q %v", out.String(), err)
		}
		msg, _ := parsed["systemMessage"].(string)
		if !strings.Contains(msg, want) {
			t.Fatalf("systemMessage = %q, want contains %q", msg, want)
		}
		if reject != "" && strings.Contains(msg, reject) {
			t.Fatalf("systemMessage = %q, must not contain %q", msg, reject)
		}
		if _, blocked := parsed["decision"]; blocked {
			t.Fatalf("提示不应阻断提问: %q", out.String())
		}
		return msg
	}

	t.Run("dns only warns about proxied clients", func(t *testing.T) {
		run(t, egressBlockBundleDoc, "仅启用 DNS/hosts 层", "")
		run(t, egressBlockBundleDoc, "代理", "已被平台策略拦截")
	})

	t.Run("ip rules enforced uses policy notice", func(t *testing.T) {
		msg := run(t, egressIPRulesBundleDoc, "自定义拦截", "")
		if !strings.Contains(msg, "api.deepseek.com:443") ||
			!strings.Contains(msg, "block-deepseek") {
			t.Fatalf("systemMessage 缺少地址或规则: %q", msg)
		}
	})

	t.Run("no enforcement layer is reported honestly", func(t *testing.T) {
		run(t, egressNoLayerBundleDoc, "请求不会被拦截", "命中平台拦截策略，当前")
	})

	t.Run("observe mode does not claim block", func(t *testing.T) {
		bundle, err := runtime.ParsePolicyBundle([]byte(egressObserveModeBundleDoc), "v1")
		if err != nil {
			t.Fatalf("ParsePolicyBundle: %v", err)
		}
		var out bytes.Buffer
		if err := HandleHook(strings.NewReader(input), &out, bundle, "", "inst-test"); err != nil {
			t.Fatalf("HandleHook: %v", err)
		}
		if out.Len() != 0 {
			t.Fatalf("观察模式不应输出拦截提示: %q", out.String())
		}
	})

	t.Run("allowed host", func(t *testing.T) {
		t.Setenv("ANTHROPIC_BASE_URL", "https://api.anthropic.com")
		bundle, err := runtime.ParsePolicyBundle([]byte(egressBlockBundleDoc), "v1")
		if err != nil {
			t.Fatalf("ParsePolicyBundle: %v", err)
		}
		var out bytes.Buffer
		if err := HandleHook(strings.NewReader(input), &out, bundle, "", "inst-test"); err != nil {
			t.Fatalf("HandleHook: %v", err)
		}
		if out.Len() != 0 {
			t.Fatalf("允许的地址不应输出提示: %q", out.String())
		}
	})

	t.Run("default host", func(t *testing.T) {
		t.Setenv("ANTHROPIC_BASE_URL", "")
		bundle, err := runtime.ParsePolicyBundle([]byte(egressBlockBundleDoc), "v1")
		if err != nil {
			t.Fatalf("ParsePolicyBundle: %v", err)
		}
		var out bytes.Buffer
		if err := HandleHook(strings.NewReader(input), &out, bundle, "", "inst-test"); err != nil {
			t.Fatalf("HandleHook: %v", err)
		}
		if out.Len() != 0 {
			t.Fatalf("官方默认地址不应输出提示: %q", out.String())
		}
	})
}
