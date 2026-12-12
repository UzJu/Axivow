package runtime

import (
	"strings"
	"testing"
)

const capturePolicy = `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: sensitive-protection
spec:
  mode: observe
  captureOriginal: true
  detectors:
    - category: pii.email
      name: 邮箱地址
      pattern: '[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}'
      validator: none
      enabled: true
`

func TestCaptureOriginalSample(t *testing.T) {
	p, err := ParsePolicyYAML([]byte(capturePolicy), "rev-capture")
	if err != nil {
		t.Fatalf("解析策略失败: %v", err)
	}
	res := ScrubFieldsWith(p.DetectorSet(), map[string]any{
		"prompt": "contact alice@example.com for details",
	})
	var found *Detection
	for i := range res.Detections {
		if res.Detections[i].Category == "pii.email" {
			found = &res.Detections[i]
		}
	}
	if found == nil {
		t.Fatalf("应命中 pii.email: %+v", res.Detections)
	}
	if found.Original != "alice@example.com" {
		t.Fatalf("原文样本 = %q", found.Original)
	}
	if found.Truncated {
		t.Fatal("短样本不应标记截断")
	}

	meta := res.Metadata(false)
	detections, _ := meta["detections"].([]any)
	if len(detections) == 0 {
		t.Fatalf("元数据缺少 detections: %+v", meta)
	}
	item, _ := detections[0].(map[string]any)
	if item["original"] != "alice@example.com" {
		t.Fatalf("元数据 original = %v", item["original"])
	}
}

// 未声明 captureOriginal 的策略不得采集原文：默认行为与 backend
// DefaultSensitiveSection capture=false 一致，不再由“没有规则”推断。
func TestPolicyWithoutFlagDoesNotCaptureByDefault(t *testing.T) {
	p, err := ParsePolicyYAML([]byte(`apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: sensitive-protection
spec:
  mode: observe
`), "rev-plain")
	if err != nil {
		t.Fatalf("解析策略失败: %v", err)
	}
	res := ScrubFieldsWith(p.DetectorSet(), map[string]any{
		"prompt": "contact +8613800138000",
	})
	var found *Detection
	for i := range res.Detections {
		if res.Detections[i].Category == "pii.phone" {
			found = &res.Detections[i]
		}
	}
	if found == nil {
		t.Fatalf("应命中 pii.phone: %+v", res.Detections)
	}
	if found.Original != "" {
		t.Fatalf("未声明 captureOriginal 时不应上报原文样本，得到 %q", found.Original)
	}
	meta := res.Metadata(false)
	detections, _ := meta["detections"].([]any)
	if len(detections) == 0 {
		t.Fatalf("元数据缺少 detections: %+v", meta)
	}
	item, _ := detections[0].(map[string]any)
	if _, exists := item["original"]; exists {
		t.Fatalf("元数据不应包含 original: %v", item["original"])
	}
}

func TestExplicitCaptureFalseWithRulesDoesNotCapture(t *testing.T) {
	p := Policy{
		Detectors: []DetectorSpec{
			{Category: "pii.email", Name: "邮箱", Pattern: `[a-z]+@example\.com`},
		},
		CaptureOriginal: false,
	}
	res := ScrubFieldsWith(p.DetectorSet(), map[string]any{
		"prompt": "contact alice@example.com",
	})
	for _, d := range res.Detections {
		if d.Original != "" {
			t.Fatalf("显式关闭 captureOriginal 时不应上报原文: %+v", d)
		}
	}
}

func TestCaptureOriginalTruncates(t *testing.T) {
	p, err := ParsePolicyYAML([]byte(capturePolicy), "rev-truncate")
	if err != nil {
		t.Fatalf("解析策略失败: %v", err)
	}
	long := strings.Repeat("a", 600) + "@example.com"
	res := ScrubFieldsWith(p.DetectorSet(), map[string]any{"prompt": long})
	var found *Detection
	for i := range res.Detections {
		if res.Detections[i].Category == "pii.email" {
			found = &res.Detections[i]
		}
	}
	if found == nil {
		t.Fatalf("应命中 pii.email: %+v", res.Detections)
	}
	if !found.Truncated {
		t.Fatal("超长样本应标记截断")
	}
	if len(found.Original) > maxCapturedOriginalBytes {
		t.Fatalf("原文样本超过上限: %d", len(found.Original))
	}
}
