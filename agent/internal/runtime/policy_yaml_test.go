package runtime

import (
	"fmt"
	"strings"
	"testing"
)

const documentedPolicyYAML = `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: redact-outbound-secrets
spec:
  mode: observe
  scope:
    groups: [engineering]
    products: [claude-code]
  failureMode: closed
  rules:
    - id: mask-api-keys-before-prompt
      priority: 100
      when:
        event: UserPromptSubmit
        field: prompt
        detector: secret.api_key
      then:
        action: redact
        replacement: "[已脱敏:API_KEY]"
`

func parsePolicy(t *testing.T, text string, version string, expires ...int64) (Policy, error) {
	t.Helper()
	return ParsePolicyYAML([]byte(text), version, expires...)
}

func TestRedactInBlockModeOnlyAllowedAtPreToolUse(t *testing.T) {
	blockRedactPrompt := `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: redact-prompt
spec:
  mode: block
  rules:
    - id: mask
      priority: 100
      when:
        event: UserPromptSubmit
        field: prompt
        detector: secret.api_key
      then:
        action: redact
        replacement: "[REDACTED]"
`
	if _, err := parsePolicy(t, blockRedactPrompt, "rev-1"); err == nil {
		t.Fatal("block 模式下 UserPromptSubmit 的 redact 应被拒绝")
	}
	// Observe 模式允许记录 would_redact，文档示例必须保持可解析。
	observe := strings.Replace(blockRedactPrompt, "mode: block", "mode: observe", 1)
	if _, err := parsePolicy(t, observe, "rev-1"); err != nil {
		t.Fatalf("observe 模式下 redact 应可解析: %v", err)
	}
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
	if len(p.Rules) != 1 {
		t.Fatalf("应解析 1 条规则，得到 %d", len(p.Rules))
	}
	r := p.Rules[0]
	if r.ID != "mask-api-keys-before-prompt" || r.Priority != 100 {
		t.Fatalf("规则字段错误: %+v", r)
	}
	if r.Event != "UserPromptSubmit" || r.Field != "prompt" || r.Detector != "secret.api_key" {
		t.Fatalf("规则 when 字段错误: %+v", r)
	}
	if r.Action != ActionRedact || r.Replacement != "[已脱敏:API_KEY]" {
		t.Fatalf("规则 then 字段错误: %+v", r)
	}
	if r.Mode != "" {
		t.Fatalf("旧策略未写规则级 mode 时应为空并继承全局，得到 %q", r.Mode)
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
		"规则未知字段": `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  rules:
    - id: r1
      priority: 1
      when:
        event: PostToolUse
      then:
        action: redact
        replacement: x
      extra: true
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
		"kind 缺失": `apiVersion: axivow/v1
spec:
  mode: observe
`,
		"mode 非法": `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: enforce
`,
		"mode 缺失": `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  rules: []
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

func TestParsePolicyYAMLValidatesRules(t *testing.T) {
	cases := map[string]string{
		"未知 action": `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  rules:
    - id: r1
      priority: 1
      when: {event: PostToolUse}
      then: {action: block}
`,
		"deny 用于非同步控制点": `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: block
  rules:
    - id: r1
      priority: 1
      when: {event: PostToolUse, detector: secret.api_key}
      then: {action: deny}
`,
		"deny 未限定事件": `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: block
  rules:
    - id: r1
      priority: 1
      when: {detector: secret.api_key}
      then: {action: deny}
`,
		"redact 缺少 replacement": `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  rules:
    - id: r1
      priority: 1
      when: {event: UserPromptSubmit, detector: secret.api_key}
      then: {action: redact}
`,
		"未知 detector": `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  rules:
    - id: r1
      priority: 1
      when: {event: UserPromptSubmit, detector: secret.unknown}
      then: {action: redact, replacement: x}
`,
		"未知事件": `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  rules:
    - id: r1
      priority: 1
      when: {event: NotARealEvent, detector: secret.api_key}
      then: {action: redact, replacement: x}
`,
		"priority 为负": `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  rules:
    - id: r1
      priority: -1
      when: {event: UserPromptSubmit, detector: secret.api_key}
      then: {action: redact, replacement: x}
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
		t.Fatalf("scope.products 应保留，得到 %v", p.Products)
	}
}

func TestParsePolicyYAMLAcceptsCodexEvents(t *testing.T) {
	text := `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  scope:
    products: [codex]
  rules:
    - id: observe-tool
      priority: 1
      when: {event: PreToolUse, detector: secret.api_key}
      then: {action: redact, replacement: "[已脱敏]"}
`
	p, err := parsePolicy(t, text, "rev-codex")
	if err != nil {
		t.Fatalf("Codex 官方事件不应被严格解析拒绝: %v", err)
	}
	if len(p.Products) != 1 || p.Products[0] != "codex" || p.Rules[0].Event != "PreToolUse" {
		t.Fatalf("解析结果错误: %+v", p)
	}
}

func TestLegacyCodexPolicyEventRejected(t *testing.T) {
	// TurnStart/TurnEnd/ToolCall/ToolResult 不是 Codex 官方事件，已从事件目录移除；
	// 引用它们的已发布策略必须得到明确的解析错误，而不是被静默忽略。
	for _, event := range []string{"TurnStart", "TurnEnd", "ToolCall", "ToolResult"} {
		text := `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  scope:
    products: [codex]
  rules:
    - id: legacy-event
      priority: 1
      when: {event: ` + event + `, detector: secret.api_key}
      then: {action: redact, replacement: "[已脱敏]"}
`
		_, err := parsePolicy(t, text, "rev-codex")
		if err == nil {
			t.Fatalf("旧事件名 %s 应被明确拒绝", event)
		}
		if !strings.Contains(err.Error(), event) {
			t.Fatalf("错误信息应包含被拒绝的事件名 %s，得到: %v", event, err)
		}
	}
}

func TestExperimentalCodexPolicyEventRejected(t *testing.T) {
	// PreModelRequest/PostModelRequest 是 experimental 且未文档化的事件，只进
	// 能力表，不注册到事件目录：策略引用它们必须得到明确的未知事件错误。
	for _, event := range []string{"PreModelRequest", "PostModelRequest"} {
		text := `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  scope:
    products: [codex]
  rules:
    - id: experimental-event
      priority: 1
      when: {event: ` + event + `, detector: secret.api_key}
      then: {action: redact, replacement: "[已脱敏]"}
`
		_, err := parsePolicy(t, text, "rev-codex")
		if err == nil {
			t.Fatalf("experimental 事件 %s 应被明确拒绝", event)
		}
		if !strings.Contains(err.Error(), event) || !strings.Contains(err.Error(), "未知事件") {
			t.Fatalf("错误信息应指明确未知事件 %s，得到: %v", event, err)
		}
	}
}

func TestParsePolicyYAMLRejectsUnverifiedCodexDeny(t *testing.T) {
	text := `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: block
  scope:
    products: [codex]
  rules:
    - id: block-codex
      priority: 1
      when: {event: Stop, detector: secret.api_key}
      then: {action: deny}
`
	if _, err := parsePolicy(t, text, "rev-codex"); err == nil {
		t.Fatal("Codex 未验证的同步阻断点不应接受 deny 规则")
	}
}

func TestSyncEventRequiresExplicitProducts(t *testing.T) {
	// PermissionRequest 被多个产品声明，其中 WorkBuddy 只观察；未限定 products
	// 的策略不能使用它，必须显式写 scope.products。
	unscoped := `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: block
  rules:
    - id: block-permission-request
      priority: 1
      when: {event: PermissionRequest, detector: secret.api_key}
      then: {action: deny}
`
	if _, err := parsePolicy(t, unscoped, "rev-1"); err == nil {
		t.Fatal("未限定 products 的 Codex 专属同步点应被拒绝")
	}
	scoped := strings.Replace(unscoped, "  rules:", "  scope:\n    products: [codex]\n  rules:", 1)
	if _, err := parsePolicy(t, scoped, "rev-1"); err != nil {
		t.Fatalf("显式限定 products: [codex] 后应可解析: %v", err)
	}
	// Claude Code 与 Codex 共同声明且都验证过的同步点不受影响。
	shared := strings.Replace(unscoped, "PermissionRequest", "PreToolUse", 1)
	if _, err := parsePolicy(t, shared, "rev-1"); err != nil {
		t.Fatalf("Claude Code 与 Codex 共有的同步控制点应可解析: %v", err)
	}
}

func TestParsePolicyYAMLAllowsKiloAfterRedact(t *testing.T) {
	// Kilo 的 tool.execute.after 可原地改写 tool_response；字段白名单必须接受
	// 该字段，真实执行仍由 redactableEventForScope 与 adapter 把关。
	text := `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: redact-kilo-tool-output
spec:
  mode: block
  scope:
    products: [kilocode]
  rules:
    - id: mask-tool-output
      priority: 10
      when:
        event: tool.execute.after
        field: tool_response
        detector: secret.api_key
      then:
        action: redact
        replacement: "[已脱敏]"
`
	p, err := parsePolicy(t, text, "rev-kilo")
	if err != nil {
		t.Fatalf("Kilo tool.execute.after 的 tool_response redact 不应被拒绝: %v", err)
	}
	if len(p.Products) != 1 || p.Products[0] != "kilocode" {
		t.Fatalf("scope.products 应保留 [kilocode]，得到 %v", p.Products)
	}
	if len(p.Rules) != 1 || p.Rules[0].Field != "tool_response" || p.Rules[0].Event != "tool.execute.after" {
		t.Fatalf("规则解析结果错误: %+v", p.Rules)
	}
}

func TestParsePolicyYAMLAllowsToolResponseSubfields(t *testing.T) {
	for _, field := range []string{"tool_input", "tool_input.args", "tool_response", "tool_response.content"} {
		text := `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: block
  scope:
    products: [kilocode]
  rules:
    - id: mask-field
      priority: 1
      when: {event: tool.execute.before, field: ` + field + `, detector: secret.api_key}
      then: {action: redact, replacement: "[已脱敏]"}
`
		if _, err := parsePolicy(t, text, "rev-kilo"); err != nil {
			t.Fatalf("字段 %q 应允许 redact: %v", field, err)
		}
	}
}

func TestParsePolicyYAMLRejectsUnrelatedRedactField(t *testing.T) {
	text := `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: block
  scope:
    products: [kilocode]
  rules:
    - id: mask-prompt
      priority: 1
      when:
        event: tool.execute.after
        field: prompt
        detector: secret.api_key
      then:
        action: redact
        replacement: "[已脱敏]"
`
	_, err := parsePolicy(t, text, "rev-kilo")
	if err == nil {
		t.Fatal("prompt 不是可重写的工具字段，redact 应被拒绝")
	}
	if !strings.Contains(err.Error(), "tool_input/tool_response") {
		t.Fatalf("错误信息应说明允许的字段，得到: %v", err)
	}
}

func TestParsePolicyYAMLAcceptsRuleWithoutEvent(t *testing.T) {
	// event 为空表示适用于任何事件；redact 不要求同步控制点。
	text := `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  rules:
    - id: r1
      priority: 1
      when: {detector: secret.api_key}
      then: {action: redact, replacement: "[已脱敏:secret.api_key]"}
`
	p := mustParsePolicy(t, text)
	if len(p.Rules) != 1 || p.Rules[0].Event != "" {
		t.Fatalf("event 为空应允许，解析结果: %+v", p.Rules)
	}
	if !strings.HasPrefix(p.Rules[0].Replacement, "[已脱敏:") {
		t.Fatalf("replacement 未保留: %q", p.Rules[0].Replacement)
	}
}

// clineUnqualifiedRedactYAML 是未限定 scope.products 的 block redact 策略。
const clineUnqualifiedRedactYAML = `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: mask-tool-input
spec:
  mode: block
  rules:
    - id: mask-tool-input
      priority: 100
      when:
        event: PreToolUse
        field: tool_input
        detector: secret.api_key
      then:
        action: redact
        replacement: "[REDACTED]"
`

func TestUnqualifiedRedactStillParsesWithNoRedactionProduct(t *testing.T) {
	// Cline 无法改写 payload，但未限定 products 的 redact 策略适用于所有产品，
	// 只要声明了 no-redaction 的产品被跳过，其余产品仍可改写，就必须保持可解析。
	if !redactableEventForAllProducts("PreToolUse") {
		t.Fatal("注册 no-redaction 产品后，PreToolUse 仍应在可改写产品上被接受")
	}
	if _, err := parsePolicy(t, clineUnqualifiedRedactYAML, "rev-cline-1"); err != nil {
		t.Fatalf("未限定 products 的 PreToolUse redact 不应解析失败: %v", err)
	}
}

func TestRedactScopeToClineRejected(t *testing.T) {
	// 显式限定到 Cline 的 redact 必须严格拒绝：Cline 不能改写入参。
	scoped := strings.Replace(
		clineUnqualifiedRedactYAML,
		"  mode: block\n",
		"  mode: block\n  scope:\n    products: [cline]\n",
		1,
	)
	if _, err := parsePolicy(t, scoped, "rev-cline-2"); err == nil {
		t.Fatal("scope.products: [cline] 的 redact 策略应被拒绝")
	}
	if redactableEventForScope("PreToolUse", []string{"cline"}) {
		t.Fatal("Cline 的 PreToolUse 不得被判定为可改写")
	}
}

// ruleModePolicyYAML 用于验证 then.mode 的解析、校验与决策。
const ruleModePolicyYAML = `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: %s
  rules:
    - id: mode-override
      priority: 1
      when: {event: %s, detector: secret.api_key}
      then: {action: deny, mode: %s}
`

func TestParsePolicyYAMLRuleModeOverride(t *testing.T) {
	cases := []struct {
		name       string
		global     Mode
		rule       Mode
		eventName  string
		wantAction Action
		wantWould  Action
	}{
		// 有效 observe 可用于任意已注册事件：全局 block 下该 deny 只记录 would_deny。
		{"规则 observe 覆盖全局 block", ModeBlock, ModeObserve, "PostToolUse", ActionAllow, ActionDeny},
		// 有效 block 在已验证同步控制点实际阻断。
		{"规则 block 覆盖全局 observe", ModeObserve, ModeBlock, "PreToolUse", ActionDeny, ActionAllow},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := mustParsePolicy(t, fmt.Sprintf(ruleModePolicyYAML, tc.global, tc.eventName, tc.rule))
			if p.Mode != tc.global {
				t.Fatalf("全局 mode 应保持 %q，得到 %q", tc.global, p.Mode)
			}
			if len(p.Rules) != 1 || p.Rules[0].Mode != tc.rule {
				t.Fatalf("应解析规则级 mode=%q，得到 %+v", tc.rule, p.Rules)
			}
			d := Decide(p, event(tc.eventName), map[string]bool{"secret.api_key": true})
			if d.Action != tc.wantAction || d.WouldAction != tc.wantWould {
				t.Fatalf("决策不符: %+v", d)
			}
		})
	}
}

func TestParsePolicyYAMLRuleBlockDenyRequiresSynchronousPoint(t *testing.T) {
	// 规则级 block 覆盖全局 observe 后，deny 仍必须落在已验证的同步控制点。
	for _, name := range []string{"PostToolUse", "Notification"} {
		text := fmt.Sprintf(ruleModePolicyYAML, ModeObserve, name, ModeBlock)
		if _, err := parsePolicy(t, text, "rev-1"); err == nil {
			t.Fatalf("有效 block 的 deny 在 %s 上应被拒绝", name)
		}
	}
}

// ruleModeRedactYAML 是 UserPromptSubmit 上的 redact 规则，mode 由用例指定。
const ruleModeRedactYAML = `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: %s
  rules:
    - id: redact-prompt
      priority: 1
      when: {event: UserPromptSubmit, field: prompt, detector: secret.api_key}
      then: {action: redact, mode: %s, replacement: "[REDACTED]"}
`

func TestParsePolicyYAMLRuleModeAppliesToRedactValidation(t *testing.T) {
	// 规则级 block（覆盖全局 observe）的 redact 仍必须落在可改写控制点。
	if _, err := parsePolicy(t, fmt.Sprintf(ruleModeRedactYAML, ModeObserve, ModeBlock), "rev-1"); err == nil {
		t.Fatal("有效 block 的 redact 在 UserPromptSubmit 上应被拒绝")
	}

	// 规则级 observe（覆盖全局 block）允许在任意事件记录 would_redact。
	p := mustParsePolicy(t, fmt.Sprintf(ruleModeRedactYAML, ModeBlock, ModeObserve))
	if len(p.Rules) != 1 || p.Rules[0].Mode != ModeObserve {
		t.Fatalf("解析结果错误: %+v", p.Rules)
	}
	d := Decide(p, event("UserPromptSubmit"), map[string]bool{"prompt\x00secret.api_key": true})
	if d.Action != ActionAllow || d.WouldAction != ActionRedact {
		t.Fatalf("规则 observe 应只记录 would_redact，得到 %+v", d)
	}
}

func TestParsePolicyYAMLRejectsInvalidRuleMode(t *testing.T) {
	for _, ruleMode := range []string{"monitor", "enforce", "Block"} {
		text := fmt.Sprintf(ruleModePolicyYAML, ModeObserve, "UserPromptSubmit", ruleMode)
		_, err := parsePolicy(t, text, "rev-1")
		if err == nil {
			t.Fatalf("规则 mode %q 应被拒绝", ruleMode)
		}
		if !strings.Contains(err.Error(), "mode") {
			t.Fatalf("错误信息应说明 mode 无效，得到: %v", err)
		}
	}
}
