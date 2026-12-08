package runtime

import (
	"testing"
)

func TestCompileDetectorSetUsesBuiltinDefaults(t *testing.T) {
	set := DefaultDetectorSet()
	cats := set.Categories()
	if len(cats) < 6 {
		t.Fatalf("内置分类数量不足: %v", cats)
	}
	found := false
	for _, c := range cats {
		if c == "secret.api_key" {
			found = true
		}
	}
	if !found {
		t.Fatalf("内置分类缺少 secret.api_key: %v", cats)
	}
	result := ScrubFieldsWith(set, map[string]any{"prompt": "token sk-ant-abcdefghijklmnop"})
	if !detected(result, "secret.api_key") {
		t.Fatalf("内置规则应命中 API 密钥: %+v", result.Detections)
	}
}

// 未收到平台策略时默认采集命中原文样本，控制台“查看原文”不依赖先发布策略。
func TestDefaultPolicyDetectorSetCapturesOriginal(t *testing.T) {
	result := ScrubFieldsWith(defaultPolicyDetectorSet(), map[string]any{
		"prompt": "token sk-ant-abcdefghijklmnop",
	})
	for _, detection := range result.Detections {
		if detection.Category == "secret.api_key" {
			if detection.Original == "" {
				t.Fatalf("默认策略规则集应上报命中原文样本: %+v", detection)
			}
			return
		}
	}
	t.Fatalf("内置规则未命中 API 密钥: %+v", result.Detections)
}

func TestCompileDetectorSetAddsCustomCategory(t *testing.T) {
	spec := DetectorSpec{Category: "custom.employee_id", Name: "员工号", Pattern: `EMP-[0-9]{6}`}
	set, err := CompileDetectorSet([]DetectorSpec{spec})
	if err != nil {
		t.Fatalf("自定义分类应可编译: %v", err)
	}
	result := ScrubFieldsWith(set, map[string]any{"prompt": "我的员工号是 EMP-000123"})
	if !detected(result, "custom.employee_id") {
		t.Fatalf("自定义规则应命中: %+v", result.Detections)
	}
}

func TestCompileDetectorSetOverridesBuiltinPattern(t *testing.T) {
	// 覆盖内置密钥规则，验证内置规则不再单独生效。
	spec := DetectorSpec{Category: "secret.api_key", Name: "自定义密钥", Pattern: `\bzzz-[a-z]{4}\b`}
	set, err := CompileDetectorSet([]DetectorSpec{spec})
	if err != nil {
		t.Fatalf("覆盖内置分类失败: %v", err)
	}
	other := ScrubFieldsWith(set, map[string]any{"prompt": "key sk-ant-abcdefgh12345678"})
	if detected(other, "secret.api_key") {
		t.Fatalf("覆盖后不应命中旧格式: %+v", other.Detections)
	}
	hit := ScrubFieldsWith(set, map[string]any{"prompt": "key zzz-abcd"})
	if !detected(hit, "secret.api_key") {
		t.Fatalf("覆盖后的规则应命中: %+v", hit.Detections)
	}
}

func TestCompileDetectorSetDisablesBuiltin(t *testing.T) {
	disabled := false
	set, err := CompileDetectorSet([]DetectorSpec{{Category: "pii.phone", Enabled: &disabled}})
	if err != nil {
		t.Fatalf("关闭内置分类失败: %v", err)
	}
	for _, c := range set.Categories() {
		if c == "pii.phone" {
			t.Fatalf("已关闭的分类不应出现在启用列表: %v", set.Categories())
		}
	}
	result := ScrubFieldsWith(set, map[string]any{"prompt": "call 13800138000"})
	if detected(result, "pii.phone") {
		t.Fatalf("已关闭的分类不应命中: %+v", result.Detections)
	}
}

func TestCompileDetectorSetRejectsInvalidSpec(t *testing.T) {
	cases := []DetectorSpec{
		{Category: "Bad Category", Pattern: `x`},
		{Category: "custom.none", Pattern: `([`},
		{Category: "custom.no_pattern"},
		{Category: "custom.validator", Pattern: `x`, Validator: "sum"},
	}
	for _, tc := range cases {
		if _, err := CompileDetectorSet([]DetectorSpec{tc}); err == nil {
			t.Fatalf("应拒绝非法探测器: %+v", tc)
		}
	}
}

func TestParsePolicyYAMLWithDetectors(t *testing.T) {
	doc := `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: sensitive-protection
spec:
  mode: observe
  detectors:
    - category: custom.employee_id
      name: 员工号
      pattern: 'EMP-[0-9]{6}'
      enabled: true
    - category: pii.phone
      enabled: false
`
	p, err := ParsePolicyYAML([]byte(doc), "rev-1")
	if err != nil {
		t.Fatalf("应接受带 detectors 的策略: %v", err)
	}
	set := p.DetectorSet()
	found := false
	for _, c := range set.Categories() {
		if c == "custom.employee_id" {
			found = true
		}
		if c == "pii.phone" {
			t.Fatalf("策略关闭的 pii.phone 不应启用: %v", set.Categories())
		}
	}
	if !found {
		t.Fatalf("策略新增分类未生效: %v", set.Categories())
	}
}
