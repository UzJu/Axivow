package dlp

import (
	"strings"
	"testing"

	yaml "go.yaml.in/yaml/v3"

	"github.com/UzJu/Axivow/backend/internal/policy"
)

func bundleTestDetector() Detector {
	return Detector{
		Category:  "pii.email",
		Pattern:   `[a-z]+@[a-z]+\.[a-z]+`,
		Validator: ValidatorNone,
		Enabled:   true,
	}
}

func bundleTestRules() []Rule {
	return []Rule{{
		ID:       "rule-1",
		Priority: 100,
		Event:    "UserPromptSubmit",
		Field:    "prompt",
		Detector: "pii.email",
		Action:   ActionDeny,
	}}
}

func runtimePolicyYAMLForTest(mode string) string {
	return `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: 运行时防护
spec:
  mode: ` + mode + `
`
}

func TestRenderPolicyBundleKeepsSectionsIndependent(t *testing.T) {
	runtime := RuntimeSection{
		Version:  "rev-3-abc",
		Mode:     ModeBlock,
		Products: []string{"claude-code"},
	}
	sensitive := SensitiveSection{
		Version:         "rev-7-def",
		Mode:            ModeObserve,
		Products:        []string{},
		Detectors:       []Detector{bundleTestDetector()},
		Rules:           bundleTestRules(),
		CaptureOriginal: true,
	}
	yamlText, err := RenderPolicyBundle(runtime, sensitive)
	if err != nil {
		t.Fatalf("RenderPolicyBundle: %v", err)
	}
	for _, want := range []string{
		"kind: RuntimePolicyBundle",
		"name: axivow-protection",
		"version: rev-3-abc",
		"version: rev-7-def",
		"captureOriginal: true",
	} {
		if !strings.Contains(yamlText, want) {
			t.Fatalf("bundle YAML 缺少 %q:\n%s", want, yamlText)
		}
	}
	if strings.Contains(yamlText, "builtinRules") {
		t.Fatalf("bundle 不应渲染已退役的 builtinRules:\n%s", yamlText)
	}
	if strings.Count(yamlText, "mode: block") != 1 || strings.Count(yamlText, "mode: observe") != 1 {
		t.Fatalf("runtime 与 sensitive 的 mode 必须独立渲染:\n%s", yamlText)
	}

	parsed, err := ParsePolicyBundle(yamlText)
	if err != nil {
		t.Fatalf("ParsePolicyBundle: %v", err)
	}
	if parsed.Kind != PolicyBundleKind {
		t.Fatalf("kind = %q", parsed.Kind)
	}
	if parsed.Runtime.Mode != ModeBlock || parsed.Runtime.Version != "rev-3-abc" {
		t.Fatalf("runtime section = %+v", parsed.Runtime)
	}
	if parsed.Sensitive.Mode != ModeObserve || parsed.Sensitive.Version != "rev-7-def" {
		t.Fatalf("sensitive section = %+v", parsed.Sensitive)
	}
	if len(parsed.Sensitive.Detectors) != 1 || len(parsed.Sensitive.Rules) != 0 || !parsed.Sensitive.CaptureOriginal {
		t.Fatalf("sensitive 配置 = %+v", parsed.Sensitive)
	}
}

func TestRenderPolicyBundleDefaults(t *testing.T) {
	yamlText, err := RenderPolicyBundle(DefaultRuntimeSection(), DefaultSensitiveSection())
	if err != nil {
		t.Fatalf("RenderPolicyBundle defaults: %v", err)
	}
	parsed, err := ParsePolicyBundle(yamlText)
	if err != nil {
		t.Fatalf("ParsePolicyBundle defaults: %v", err)
	}
	if parsed.Runtime.Mode != ModeObserve || parsed.Sensitive.Mode != ModeObserve {
		t.Fatalf("默认 mode = %q/%q，期望 observe/observe", parsed.Runtime.Mode, parsed.Sensitive.Mode)
	}
	if len(parsed.Sensitive.Detectors) != 0 || len(parsed.Sensitive.Rules) != 0 {
		t.Fatalf("默认 section 不应包含规则: %+v", parsed)
	}
	if parsed.Sensitive.CaptureOriginal {
		t.Fatal("默认 captureOriginal 必须为 false")
	}
	if parsed.Runtime.Version != BundleVersionNone || parsed.Sensitive.Version != BundleVersionNone {
		t.Fatalf("默认 version = %q/%q，期望 none", parsed.Runtime.Version, parsed.Sensitive.Version)
	}
}

func TestSensitiveSectionFromLegacyPolicyYAML(t *testing.T) {
	legacy := `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: 敏感信息防护
spec:
  mode: block
  scope:
    products:
      - cursor
  detectors:
    - category: pii.email
      pattern: '[a-z]+@[a-z]+\.[a-z]+'
      validator: none
      enabled: true
  rules:
    - id: rule-1
      priority: 100
      when:
        event: UserPromptSubmit
        field: prompt
        detector: pii.email
      then:
        action: deny
  captureOriginal: true
`
	sensitiveSection, err := SensitiveSectionFromPolicyYAML("rev-2-bbb", legacy)
	if err != nil {
		t.Fatalf("SensitiveSectionFromPolicyYAML: %v", err)
	}
	if sensitiveSection.Mode != ModeBlock || len(sensitiveSection.Detectors) != 1 ||
		len(sensitiveSection.Rules) != 1 || !sensitiveSection.CaptureOriginal {
		t.Fatalf("sensitive section = %+v", sensitiveSection)
	}
	if len(sensitiveSection.Products) != 1 || sensitiveSection.Products[0] != "cursor" {
		t.Fatalf("sensitive products = %v", sensitiveSection.Products)
	}

	// Runtime section ignores legacy detectors/rules when reading an already
	// published document; they are never copied into the bundle.
	runtimeSection, err := RuntimeSectionFromPolicyYAML("rev-1-aaa", legacy)
	if err != nil {
		t.Fatalf("legacy runtime section read: %v", err)
	}
	if runtimeSection.Mode != ModeBlock || len(runtimeSection.Products) != 1 {
		t.Fatalf("legacy runtime section = %+v", runtimeSection)
	}
}

func TestRuntimeSectionIgnoresRetiredRuleFieldsOnRead(t *testing.T) {
	cases := map[string]string{
		"builtinRules": `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  builtinRules:
    - id: rt.command.privilege
      enabled: false
`,
		"rules": `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  rules: []
`,
		"detectors": `apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  detectors: []
`,
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			section, err := RuntimeSectionFromPolicyYAML("rev-1", text)
			if err != nil {
				t.Fatalf("legacy runtime policy with %s should be readable: %v", name, err)
			}
			if section.Mode != ModeObserve {
				t.Fatalf("mode = %q", section.Mode)
			}
		})
	}
}

func TestParsePolicyBundleRejectsRetiredRuntimeFields(t *testing.T) {
	bundle := `apiVersion: axivow/v1
kind: RuntimePolicyBundle
metadata:
  name: axivow-protection
spec:
  runtime:
    version: rev-1
    mode: observe
    scope:
      products: []
    builtinRules:
      - id: rt.command.privilege
        enabled: false
  sensitive:
    version: none
    mode: observe
    scope:
      products: []
    detectors: []
    rules: []
    captureOriginal: false
`
	if _, err := ParsePolicyBundle(bundle); err == nil {
		t.Fatal("bundle runtime section 带 builtinRules 时应被拒绝")
	}
}

func TestParsePolicyBundleAcceptsLegacySinglePolicy(t *testing.T) {
	legacy := runtimePolicyYAMLForTest(ModeObserve)
	bundle, err := ParsePolicyBundle(legacy)
	if err != nil {
		t.Fatalf("ParsePolicyBundle legacy: %v", err)
	}
	if bundle.Kind != PolicyKind {
		t.Fatalf("kind = %q，期望 %q", bundle.Kind, PolicyKind)
	}
	if bundle.Runtime.Mode != ModeObserve || bundle.Sensitive.Mode != ModeObserve {
		t.Fatalf("旧快照两个 section 应共用 mode: %+v", bundle)
	}
	if len(bundle.Sensitive.Detectors) != 0 || len(bundle.Sensitive.Rules) != 0 {
		t.Fatalf("旧快照不应包含规则: %+v", bundle)
	}
}

func TestParsePolicyBundleRejectsUnknownKind(t *testing.T) {
	if _, err := ParsePolicyBundle("apiVersion: axivow/v1\nkind: SomethingElse\n"); err == nil {
		t.Fatal("未知 kind 应被拒绝")
	}
}

func TestBuildPolicyBundleFromPublished(t *testing.T) {
	runtimeYAML := runtimePolicyYAMLForTest(ModeBlock)
	sensitiveYAML, err := RenderPolicyYAMLWithCapture("敏感信息防护", ModeObserve, nil,
		[]Detector{bundleTestDetector()}, bundleTestRules(), true)
	if err != nil {
		t.Fatalf("RenderPolicyYAMLWithCapture: %v", err)
	}

	t.Run("runtime only", func(t *testing.T) {
		yamlText, err := BuildPolicyBundleFromPublished("rev-3-aaa", runtimeYAML, true, "none", "", false)
		if err != nil {
			t.Fatalf("BuildPolicyBundleFromPublished: %v", err)
		}
		bundle, err := ParsePolicyBundle(yamlText)
		if err != nil {
			t.Fatalf("ParsePolicyBundle: %v", err)
		}
		if bundle.Runtime.Mode != ModeBlock || bundle.Runtime.Version != "rev-3-aaa" {
			t.Fatalf("runtime section = %+v", bundle.Runtime)
		}
		if bundle.Sensitive.Mode != ModeObserve || len(bundle.Sensitive.Detectors) != 0 ||
			len(bundle.Sensitive.Rules) != 0 || bundle.Sensitive.CaptureOriginal {
			t.Fatalf("sensitive 默认 section = %+v", bundle.Sensitive)
		}
	})

	t.Run("sensitive only", func(t *testing.T) {
		yamlText, err := BuildPolicyBundleFromPublished("none", "", false, "rev-7-bbb", sensitiveYAML, true)
		if err != nil {
			t.Fatalf("BuildPolicyBundleFromPublished: %v", err)
		}
		bundle, err := ParsePolicyBundle(yamlText)
		if err != nil {
			t.Fatalf("ParsePolicyBundle: %v", err)
		}
		if bundle.Runtime.Mode != ModeObserve {
			t.Fatalf("runtime 默认 section = %+v", bundle.Runtime)
		}
		if bundle.Sensitive.Mode != ModeObserve || bundle.Sensitive.Version != "rev-7-bbb" ||
			len(bundle.Sensitive.Detectors) != 1 || !bundle.Sensitive.CaptureOriginal {
			t.Fatalf("sensitive section = %+v", bundle.Sensitive)
		}
	})

	t.Run("both published keep independent modes", func(t *testing.T) {
		yamlText, err := BuildPolicyBundleFromPublished("rev-3-aaa", runtimeYAML, true, "rev-7-bbb", sensitiveYAML, true)
		if err != nil {
			t.Fatalf("BuildPolicyBundleFromPublished: %v", err)
		}
		bundle, err := ParsePolicyBundle(yamlText)
		if err != nil {
			t.Fatalf("ParsePolicyBundle: %v", err)
		}
		if bundle.Runtime.Mode != ModeBlock || bundle.Sensitive.Mode != ModeObserve {
			t.Fatalf("两个 section 的 mode 必须独立: %q/%q", bundle.Runtime.Mode, bundle.Sensitive.Mode)
		}
	})
}

func TestRenderPolicyBundleIncludesJudgmentSync(t *testing.T) {
	runtimeSection := DefaultRuntimeSection()
	runtimeSection.Judgment = &JudgmentSection{Sync: JudgmentSyncSection{
		Enabled: true, Events: []string{"PreToolUse"}, TimeoutMS: 2000, MinConfidence: 0.85,
	}}
	yamlText, err := RenderPolicyBundle(runtimeSection, DefaultSensitiveSection())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(yamlText, "judgment:") || !strings.Contains(yamlText, "PreToolUse") {
		t.Fatalf("bundle missing judgment sync: %s", yamlText)
	}
}

func TestPublishedRuntimeKeepsJudgmentSection(t *testing.T) {
	runtimeYAML := runtimePolicyYAMLForTest(ModeObserve)
	judgment := &JudgmentSection{Sync: JudgmentSyncSection{
		Enabled: true, Events: []string{"PreToolUse"}, TimeoutMS: 30000,
		MinConfidence: 0.75, FailureMode: "observe",
	}}
	text, err := BuildPolicyBundleFromPublishedWithJudgment(
		"rev-1", runtimeYAML, true, "", "", false, judgment)
	if err != nil {
		t.Fatalf("BuildPolicyBundleFromPublishedWithJudgment: %v", err)
	}
	parsed, err := ParsePolicyBundle(text)
	if err != nil {
		t.Fatalf("ParsePolicyBundle: %v", err)
	}
	if parsed.Runtime.Judgment == nil || !parsed.Runtime.Judgment.Sync.Enabled ||
		parsed.Runtime.Judgment.Sync.TimeoutMS != 30000 {
		t.Fatalf("published runtime 丢失 judgment: %+v", parsed.Runtime.Judgment)
	}
}

// 仅发布 egress 策略（无 runtime 策略）时，bundle 必须带上 egress 自己的
// 发布模式，否则 Agent 会按默认 observe 把 block 规则降级。
func TestBuildPolicyBundleCarriesEgressPublishMode(t *testing.T) {
	section := &EgressSection{
		Mode: "block",
		EgressPolicy: policy.EgressPolicy{
			Revision:           "1",
			DefaultAction:      "allow",
			UnknownClassAction: "observe",
			Rules: []policy.EgressRuleSpec{{
				ID: "r1", Action: "block", Hosts: []string{"blocked.example.com"}, Ports: []int{443},
			}},
			Enforcement: policy.EgressEnforcement{
				Config: "off", DNS: "off", IPRules: "enforce", Proxy: "off", FailMode: "hold",
			},
		},
	}
	text, err := BuildPolicyBundleFromPublishedWithJudgmentAndEgress("", "", false, "", "", false, nil, section)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Spec struct {
			Runtime struct {
				Egress struct {
					Mode  string `yaml:"mode"`
					Rules []struct {
						Action string `yaml:"action"`
					} `yaml:"rules"`
				} `yaml:"egress"`
			} `yaml:"runtime"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		t.Fatal(err)
	}
	if got := doc.Spec.Runtime.Egress.Mode; got != "block" {
		t.Fatalf("egress.mode = %q，期望 block", got)
	}
	if len(doc.Spec.Runtime.Egress.Rules) != 1 || doc.Spec.Runtime.Egress.Rules[0].Action != "block" {
		t.Fatalf("egress 规则丢失或降级: %+v", doc.Spec.Runtime.Egress.Rules)
	}
}

// 控制台配置的拦截文案必须随 egress section 一起下发，终端才能替换提示。
func TestBuildPolicyBundleCarriesEgressNotice(t *testing.T) {
	section := &EgressSection{
		Mode: "block",
		EgressPolicy: policy.EgressPolicy{
			Revision:           "2",
			DefaultAction:      "allow",
			UnknownClassAction: "observe",
			Notice:             &policy.EgressNotice{Blocked: "企业策略拦截：{address}（{rule}）。"},
			Rules: []policy.EgressRuleSpec{{
				ID: "r1", Action: "block", Hosts: []string{"blocked.example.com"}, Ports: []int{443},
			}},
			Enforcement: policy.EgressEnforcement{
				Config: "off", DNS: "off", IPRules: "enforce", Proxy: "off", FailMode: "hold",
			},
		},
	}
	text, err := BuildPolicyBundleFromPublishedWithJudgmentAndEgress("", "", false, "", "", false, nil, section)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Spec struct {
			Runtime struct {
				Egress struct {
					Notice struct {
						Blocked string `yaml:"blocked"`
					} `yaml:"notice"`
				} `yaml:"egress"`
			} `yaml:"runtime"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		t.Fatal(err)
	}
	if got := doc.Spec.Runtime.Egress.Notice.Blocked; got != "企业策略拦截：{address}（{rule}）。" {
		t.Fatalf("egress.notice.blocked = %q", got)
	}
}
