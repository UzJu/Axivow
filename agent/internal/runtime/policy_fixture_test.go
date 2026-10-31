package runtime

import (
	"testing"
)

// policyFixtureFromBackend 是 backend/internal/dlp.RenderPolicyYAML 的真实输出。
// 后端生成的策略必须能被 Agent 的严格解析（KnownFields）接受，否则下发到端点
// 的策略会被静默丢弃；该用例防止两端 YAML 契约漂移。
const policyFixtureFromBackend = `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: 敏感信息防护
spec:
  mode: observe
  failureMode: open
  detectors:
    - category: credential.password
      name: 口令与令牌赋值
      description: 检测 password、secret、token 等键值赋值中的凭证
      pattern: (?i)(password|passwd|secret|token)\s*[:=]\s*["']?[^\s"']{8,}["']?
      validator: none
      enabled: true
      builtin: true
    - category: custom.employee_id
      name: 员工号
      description: 内部员工编号
      pattern: EMP-[0-9]{6}
      validator: none
      enabled: true
      builtin: false
      sample: EMP-000123
      counter_example: EMP-12
    - category: pii.credit_card
      name: 银行卡号
      description: 检测通过 Luhn 校验的银行卡号
      pattern: (?:\d[ -]?){12,18}\d
      validator: luhn
      enabled: true
      builtin: true
    - category: pii.email
      name: 邮箱地址
      description: 检测电子邮件地址
      pattern: '[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}'
      validator: none
      enabled: true
      builtin: true
    - category: pii.phone
      name: 电话号码
      description: 检测 8-15 位数字组成的电话号码（支持国际区号与分隔符）
      pattern: (?:\+?\d{1,3}[ -]?)?(?:\d[ -]?){7,14}\d
      validator: phone_digits
      enabled: true
      builtin: true
    - category: secret.api_key
      name: API 密钥
      description: 检测 Anthropic、OpenAI、GitHub、Google、Slack 等常见 API 密钥格式
      pattern: (sk-ant-[A-Za-z0-9_-]{8,}|sk-[A-Za-z0-9]{20,}|ghp_[A-Za-z0-9]{30,}|AIza[0-9A-Za-z_-]{30,}|xox[baprs]-[A-Za-z0-9-]{10,})
      validator: none
      enabled: true
      builtin: true
    - category: secret.private_key
      name: 私钥内容
      description: 检测 PEM 编码的私钥块
      pattern: (?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----
      validator: none
      enabled: true
      builtin: true
  rules:
    - id: block-prompt-emails
      priority: 100
      when:
        event: UserPromptSubmit
        field: prompt
        detector: pii.email
      then:
        action: deny
    - id: redact-tool-input-keys
      priority: 200
      when:
        event: PreToolUse
        field: tool_input
        detector: secret.api_key
      then:
        action: redact
        replacement: '[已脱敏]'
`

func TestParseBackendRenderedPolicy(t *testing.T) {
	p, err := ParsePolicyYAML([]byte(policyFixtureFromBackend), "rev-1-test")
	if err != nil {
		t.Fatalf("Agent 必须接受后端渲染的策略: %v", err)
	}
	if len(p.Rules) != 2 {
		t.Fatalf("规则数量不符: %d", len(p.Rules))
	}
	set := p.DetectorSet()
	found := false
	for _, c := range set.Categories() {
		if c == "custom.employee_id" {
			found = true
		}
	}
	if !found {
		t.Fatalf("后端下发的自定义分类未生效: %v", set.Categories())
	}
	result := ScrubFieldsWith(set, map[string]any{"prompt": "联系 EMP-000123 或 user@example.com"})
	if !result.Matches["custom.employee_id"] {
		t.Fatalf("自定义分类应命中: %+v", result.Detections)
	}
	if !result.Matches["pii.email"] {
		t.Fatalf("内置分类应命中: %+v", result.Detections)
	}
}
