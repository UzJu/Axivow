package runtime

import (
	"fmt"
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

// captureOriginal 只由策略字段决定：未声明 detectors 不等于允许采集原文。
// 未收到平台策略（CaptureOriginal=false）时内置规则仍生效，但不保存原文样本，
// 与 backend/internal/dlp/bundle.go 的 DefaultSensitiveSection capture=false 一致。
func TestPolicyDetectorSetHonorsCaptureOriginalWithoutCustomRules(t *testing.T) {
	const awsKey = "AKIAIOSFODNN7EXAMPLE"
	const prompt = "aws access key AKIAIOSFODNN7EXAMPLE"

	noCapture := Policy{Detectors: nil, CaptureOriginal: false}.DetectorSet()
	result := ScrubFieldsWith(noCapture, map[string]any{"prompt": prompt})
	found := false
	for _, detection := range result.Detections {
		if detection.Category == "cloud.aws_access_key" {
			found = true
			if detection.Original != "" {
				t.Fatalf("CaptureOriginal=false 时不得保存命中原文: %+v", detection)
			}
		}
	}
	if !found {
		t.Fatalf("内置规则未命中 AWS Access Key: %+v", result.Detections)
	}

	capture := Policy{Detectors: nil, CaptureOriginal: true}.DetectorSet()
	result = ScrubFieldsWith(capture, map[string]any{"prompt": prompt})
	found = false
	for _, detection := range result.Detections {
		if detection.Category == "cloud.aws_access_key" {
			found = true
			if detection.Original != awsKey {
				t.Fatalf("CaptureOriginal=true 时应保存命中原文: %+v", detection)
			}
		}
	}
	if !found {
		t.Fatalf("CaptureOriginal=true 时内置规则未命中 AWS Access Key: %+v", result.Detections)
	}
}

// 策略版本持续变化时，编译缓存必须有界，不能随历史版本无限增长。
func TestDetectorSetCacheIsBounded(t *testing.T) {
	cache := newDetectorSetCacheState()
	for i := 0; i < maxDetectorSetCacheEntries*4; i++ {
		cache.store(fmt.Sprintf("policy-%d", i), DetectorSet{})
	}
	if got := cache.len(); got > maxDetectorSetCacheEntries {
		t.Fatalf("缓存条目 = %d，超过上限 %d", got, maxDetectorSetCacheEntries)
	}
	// 最近写入的条目仍在缓存中，最旧的被淘汰。
	if _, ok := cache.load(fmt.Sprintf("policy-%d", maxDetectorSetCacheEntries*4-1)); !ok {
		t.Fatal("最新写入的条目不应被淘汰")
	}
	if _, ok := cache.load("policy-0"); ok {
		t.Fatal("最旧的条目应被淘汰")
	}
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
