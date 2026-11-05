package runtime_test

import (
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
	// 注册内置规则校验器；bundle 解析必须能校验 runtime section 的 builtinRules。
	_ "github.com/UzJu/Axivow/agent/internal/runtime/rulepack"
)

const bundlePolicyYAML = `apiVersion: axivow/v1
kind: RuntimePolicyBundle
metadata:
  name: axivow-protection
spec:
  runtime:
    version: rev-3-abc
    mode: block
    scope:
      products: [claude-code]
    builtinRules:
      - id: rt.command.download_exec
        enabled: false
        mode: ""
  sensitive:
    version: rev-7-def
    mode: observe
    scope:
      products: [claude-code]
    detectors:
      - category: pii.email
        pattern: '[a-z]+@[a-z]+\.[a-z]+'
        validator: none
        enabled: true
    rules:
      - id: rule-1
        priority: 100
        when: {event: UserPromptSubmit, field: prompt, detector: pii.email}
        then: {action: deny}
    captureOriginal: true
`

func TestParsePolicyBundleSections(t *testing.T) {
	bundle, err := runtime.ParsePolicyBundle([]byte(bundlePolicyYAML), "bundle-3-7", 123456789)
	if err != nil {
		t.Fatalf("合法 bundle 不应解析失败: %v", err)
	}
	if bundle.Version != "bundle-3-7" || bundle.Legacy {
		t.Fatalf("bundle 头错误: %+v", bundle)
	}
	if bundle.Runtime.Mode != runtime.ModeBlock || bundle.Runtime.Version != "rev-3-abc" {
		t.Fatalf("runtime section 错误: %+v", bundle.Runtime)
	}
	if len(bundle.Runtime.BuiltinRules) != 1 || bundle.Runtime.BuiltinRules[0].ID != "rt.command.download_exec" {
		t.Fatalf("runtime builtinRules 错误: %+v", bundle.Runtime.BuiltinRules)
	}
	if len(bundle.Runtime.Detectors) != 0 || len(bundle.Runtime.Rules) != 0 {
		t.Fatalf("runtime 不应携带 DLP 字段: %+v", bundle.Runtime)
	}
	if bundle.Sensitive.Mode != runtime.ModeObserve || bundle.Sensitive.Version != "rev-7-def" {
		t.Fatalf("sensitive section 错误: %+v", bundle.Sensitive)
	}
	if len(bundle.Sensitive.Detectors) != 1 || bundle.Sensitive.Detectors[0].Category != "pii.email" {
		t.Fatalf("sensitive detectors 错误: %+v", bundle.Sensitive.Detectors)
	}
	if len(bundle.Sensitive.Rules) != 1 || bundle.Sensitive.Rules[0].ID != "rule-1" {
		t.Fatalf("sensitive rules 错误: %+v", bundle.Sensitive.Rules)
	}
	if !bundle.Sensitive.CaptureOriginal {
		t.Fatal("sensitive captureOriginal 应为 true")
	}
	if len(bundle.Sensitive.BuiltinRules) != 0 {
		t.Fatalf("sensitive 不应携带 builtinRules: %+v", bundle.Sensitive.BuiltinRules)
	}
	// 快照过期时间应用到两个 section。
	if bundle.Runtime.ExpiresAtUnixNano != 123456789 || bundle.Sensitive.ExpiresAtUnixNano != 123456789 {
		t.Fatalf("section 过期时间错误: runtime=%d sensitive=%d",
			bundle.Runtime.ExpiresAtUnixNano, bundle.Sensitive.ExpiresAtUnixNano)
	}
	if bundle.BuiltinModeFallback() != runtime.ModeBlock {
		t.Fatalf("新 bundle 的内置规则 fallback 应为 runtime.mode，得到 %q", bundle.BuiltinModeFallback())
	}
}

func TestParsePolicyBundleAcceptsLegacyRuntimePolicy(t *testing.T) {
	legacy := `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: legacy
spec:
  mode: block
  scope:
    products: [claude-code]
  failureMode: closed
  builtinRules:
    - id: rt.command.download_exec
      mode: block
  detectors:
    - category: pii.email
      pattern: '[a-z]+@[a-z]+\.[a-z]+'
      validator: none
  rules:
    - id: rule-1
      priority: 100
      when: {event: UserPromptSubmit, field: prompt, detector: pii.email}
      then: {action: deny}
  captureOriginal: true
`
	bundle, err := runtime.ParsePolicyBundle([]byte(legacy), "rev-old")
	if err != nil {
		t.Fatalf("旧快照必须继续可解析: %v", err)
	}
	if !bundle.Legacy {
		t.Fatal("旧快照应标记 Legacy")
	}
	if bundle.Runtime.Mode != runtime.ModeBlock || bundle.Sensitive.Mode != runtime.ModeBlock {
		t.Fatalf("旧快照两个 section 应共享 mode: runtime=%q sensitive=%q",
			bundle.Runtime.Mode, bundle.Sensitive.Mode)
	}
	if len(bundle.Runtime.Products) != 1 || len(bundle.Sensitive.Products) != 1 {
		t.Fatalf("旧快照两个 section 应共享 scope: runtime=%v sensitive=%v",
			bundle.Runtime.Products, bundle.Sensitive.Products)
	}
	if len(bundle.Runtime.BuiltinRules) != 1 || len(bundle.Sensitive.Rules) != 1 {
		t.Fatalf("旧快照字段拆分错误: runtime=%+v sensitive=%+v", bundle.Runtime, bundle.Sensitive)
	}
	if bundle.Runtime.FailureMode != runtime.FailureModeClosed || bundle.Sensitive.FailureMode != runtime.FailureModeClosed {
		t.Fatalf("failureMode 应复制到两个 section")
	}
	if bundle.BuiltinModeFallback() != "" {
		t.Fatalf("旧快照不得把共享 mode 作为内置规则 fallback，得到 %q", bundle.BuiltinModeFallback())
	}
}

func TestParsePolicyBundleRejectsInvalidDocuments(t *testing.T) {
	cases := map[string]string{
		"未知 kind": `apiVersion: axivow/v1
kind: SomethingElse
spec:
  runtime: {mode: observe}
  sensitive: {mode: observe}
`,
		"bundle 顶层未知字段": `apiVersion: axivow/v1
kind: RuntimePolicyBundle
bogus: true
spec:
  runtime: {mode: observe}
  sensitive: {mode: observe}
`,
		"runtime section 未知字段": `apiVersion: axivow/v1
kind: RuntimePolicyBundle
spec:
  runtime:
    mode: observe
    bogus: true
  sensitive:
    mode: observe
`,
		"runtime mode 非法": `apiVersion: axivow/v1
kind: RuntimePolicyBundle
spec:
  runtime: {mode: enforce}
  sensitive: {mode: observe}
`,
		"sensitive mode 缺失": `apiVersion: axivow/v1
kind: RuntimePolicyBundle
spec:
  runtime: {mode: observe}
  sensitive: {}
`,
		"sensitive 引用未知 detector": `apiVersion: axivow/v1
kind: RuntimePolicyBundle
spec:
  runtime: {mode: observe}
  sensitive:
    mode: observe
    detectors:
      - category: pii.email
        pattern: '[a-z]+@[a-z]+\.[a-z]+'
        validator: none
    rules:
      - id: r1
        priority: 1
        when: {event: UserPromptSubmit, detector: pii.unknown}
        then: {action: redact, replacement: x}
`,
	}
	for name, text := range cases {
		if _, err := runtime.ParsePolicyBundle([]byte(text), "bundle-x"); err == nil {
			t.Errorf("%s：应拒绝", name)
		}
	}
}

func TestParsePolicyBundleRejectsMultipleDocuments(t *testing.T) {
	text := bundlePolicyYAML + "---\napiVersion: axivow/v1\nkind: RuntimePolicyBundle\nspec:\n  runtime: {mode: observe}\n  sensitive: {mode: observe}\n"
	if _, err := runtime.ParsePolicyBundle([]byte(text), "bundle-x"); err == nil {
		t.Fatal("多文档 bundle 应被拒绝")
	}
}

func TestParsePolicyBundleSectionVersionFallsBackToOuter(t *testing.T) {
	text := strings.Replace(bundlePolicyYAML, "    version: rev-3-abc\n", "", 1)
	bundle, err := runtime.ParsePolicyBundle([]byte(text), "bundle-outer")
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Runtime.Version != "bundle-outer" {
		t.Fatalf("缺少 section version 时应回退外层 version，得到 %q", bundle.Runtime.Version)
	}
	if bundle.Sensitive.Version != "rev-7-def" {
		t.Fatalf("sensitive 自己的 version 应保留，得到 %q", bundle.Sensitive.Version)
	}
}
