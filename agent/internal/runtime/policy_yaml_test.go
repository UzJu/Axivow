package runtime

import (
	"testing"

	"github.com/UzJu/Axivow/agent/internal/egress"
)

const documentedPolicyYAML = `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: sensitive-data-protection
spec:
  mode: observe
  scope:
    groups: [engineering]
    products: [claude-code]
  failureMode: closed
  detectors:
    - category: secret.api_key
      pattern: 'sk-[A-Za-z0-9]{20,}'
      validator: none
      enabled: true
  captureOriginal: true
`

func parsePolicy(t *testing.T, text string, version string, expires ...int64) (Policy, error) {
	t.Helper()
	return ParsePolicyYAML([]byte(text), version, expires...)
}

func mustParsePolicy(t *testing.T, text string) Policy {
	t.Helper()
	p, err := parsePolicy(t, text, "rev-1")
	if err != nil {
		t.Fatalf("合法策略不应解析失败: %v", err)
	}
	return p
}

func TestParsePolicyYAMLAcceptsDocumentedShape(t *testing.T) {
	p := mustParsePolicy(t, documentedPolicyYAML)
	if p.Version != "rev-1" || p.Mode != ModeObserve {
		t.Fatalf("解析结果错误: %+v", p)
	}
	if p.FailureMode != FailureModeClosed {
		t.Fatalf("应解析 failureMode=closed，得到 %q", p.FailureMode)
	}
	if p.ExpiresAtUnixNano != 0 {
		t.Fatalf("未传入过期时间时应为 0，得到 %d", p.ExpiresAtUnixNano)
	}
	if len(p.Detectors) != 1 || p.Detectors[0].Category != "secret.api_key" {
		t.Fatalf("detectors 解析错误: %+v", p.Detectors)
	}
	if !p.CaptureOriginal {
		t.Fatal("captureOriginal 应解析为 true")
	}
	if p.Status != PolicyStatusActive {
		t.Fatalf("合法策略应为 active，得到 %q", p.Status)
	}
}

func TestParsePolicyYAMLAcceptsSnapshotExpiry(t *testing.T) {
	p, err := parsePolicy(t, documentedPolicyYAML, "rev-9", 123456789)
	if err != nil {
		t.Fatal(err)
	}
	if p.ExpiresAtUnixNano != 123456789 {
		t.Fatalf("应保存快照过期时间，得到 %d", p.ExpiresAtUnixNano)
	}
}

func TestParsePolicyYAMLDefaultsFailureModeToOpen(t *testing.T) {
	text := `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
`
	p := mustParsePolicy(t, text)
	if p.FailureMode != FailureModeOpen {
		t.Fatalf("failureMode 缺省应为 open，得到 %q", p.FailureMode)
	}
}

func TestParsePolicyYAMLRejectsUnknownFields(t *testing.T) {
	cases := map[string]string{
		"顶层未知字段": `apiVersion: axivow/v1
kind: RuntimePolicy
unknownTop: true
spec:
  mode: observe
`,
		"spec 未知字段": `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  bogus: true
`,
		"已移除的 rules 字段": `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  rules:
    - id: r1
`,
		"已移除的 builtinRules 字段": `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  builtinRules:
    - id: rt.command.download_exec
`,
	}
	for name, text := range cases {
		if _, err := parsePolicy(t, text, "rev-1"); err == nil {
			t.Errorf("%s：应拒绝未知字段", name)
		}
	}
}

func TestParsePolicyYAMLValidatesHeaderAndMode(t *testing.T) {
	cases := map[string]string{
		"apiVersion 错误": `apiVersion: axivow/v2
kind: RuntimePolicy
spec:
  mode: observe
`,
		"kind 错误": `apiVersion: axivow/v1
kind: Other
spec:
  mode: observe
`,
		"mode 非法": `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: enforce
`,
		"failureMode 非法": `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  failureMode: maybe
`,
	}
	for name, text := range cases {
		if _, err := parsePolicy(t, text, "rev-1"); err == nil {
			t.Errorf("%s：应拒绝", name)
		}
	}
}

func TestParsePolicyYAMLRejectsMultipleDocuments(t *testing.T) {
	text := documentedPolicyYAML + "---\napiVersion: axivow/v1\nkind: RuntimePolicy\nspec:\n  mode: observe\n"
	if _, err := parsePolicy(t, text, "rev-1"); err == nil {
		t.Fatal("多文档策略应被拒绝")
	}
}

func TestParsePolicyYAMLKeepsScopeProducts(t *testing.T) {
	p := mustParsePolicy(t, documentedPolicyYAML)
	if len(p.Products) != 1 || p.Products[0] != "claude-code" {
		t.Fatalf("scope.products 解析错误: %+v", p.Products)
	}
}

func TestParsePolicyYAMLValidatesJudgment(t *testing.T) {
	text := `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  judgment:
    sync:
      enabled: true
      events: [PreToolUse]
      timeout_ms: 30000
      min_confidence: 0.8
      failure_mode: open
      risk_block_threshold: 70
      canary_percent: 100
`
	p := mustParsePolicy(t, text)
	if p.Judgment == nil || !p.Judgment.Sync.Enabled {
		t.Fatalf("judgment 解析错误: %+v", p.Judgment)
	}
	if p.Judgment.Sync.TimeoutMS != 30000 || p.Judgment.Sync.RiskBlockThreshold != 70 {
		t.Fatalf("judgment 字段错误: %+v", p.Judgment.Sync)
	}
}

func TestParsePolicyYAMLRejectsInvalidJudgment(t *testing.T) {
	cases := map[string]string{
		"timeout 越界": `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  judgment:
    sync: {enabled: true, timeout_ms: 1}
`,
		"confidence 越界": `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  judgment:
    sync: {enabled: true, timeout_ms: 1000, min_confidence: 2}
`,
	}
	for name, text := range cases {
		if _, err := parsePolicy(t, text, "rev-1"); err == nil {
			t.Errorf("%s：应拒绝", name)
		}
	}
}

func egressPolicyDoc(egressMode string) string {
	modeLine := ""
	if egressMode != "" {
		modeLine = "    mode: " + egressMode + "\n"
	}
	return `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: egress-only
spec:
  mode: observe
  egress:
    revision: "1"
` + modeLine + `    default_action: allow
    unknown_class_action: observe
    enforcement:
      config: off
      dns: off
      ip_rules: enforce
      proxy: off
      fail_mode: hold
    rules:
      - id: r1
        action: block
        hosts: ["blocked.example.com"]
        ports: [443]
`
}

// 仅发布 egress 策略时，bundle 的 runtime mode 仍是默认 observe；解析必须用
// egress 自己的发布模式，不能把 block 规则提前降级。
func TestParsePolicyYAMLEgressUsesPublishedMode(t *testing.T) {
	p := mustParsePolicy(t, egressPolicyDoc("block"))
	if p.Egress == nil {
		t.Fatal("egress section 丢失")
	}
	if p.Egress.Mode != "block" {
		t.Fatalf("egress.mode = %q", p.Egress.Mode)
	}
	if len(p.Egress.Rules) != 1 || p.Egress.Rules[0].Action != egress.ActionBlock {
		t.Fatalf("block 规则在解析期被降级: %+v", p.Egress.Rules)
	}
}

// 旧后端不携带 egress.mode 时仍按 runtime mode 回退（默认 observe）。
func TestParsePolicyYAMLEgressFallsBackToRuntimeMode(t *testing.T) {
	p := mustParsePolicy(t, egressPolicyDoc(""))
	if len(p.Egress.Rules) != 1 || p.Egress.Rules[0].Action != egress.ActionObserve {
		t.Fatalf("缺省模式应回退 observe: %+v", p.Egress.Rules)
	}
}
