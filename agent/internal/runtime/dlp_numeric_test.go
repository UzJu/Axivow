package runtime

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestScrubJSONNumberFieldIsScrubbed 是回归：以 JSON 数字编码的银行卡号曾因
// scrubValue 直接放行数值而原样上传。数字按十进制文本扫描，命中后改写成
// 脱敏字符串；未命中的普通数字保持 JSON 数字类型。
func TestScrubJSONNumberFieldIsScrubbed(t *testing.T) {
	raw := []byte(`{"card":4111111111111111,"n":42}`)
	out, detections, ok := ScrubJSONWith(DefaultDetectorSet(), raw)
	if !ok {
		t.Fatal("有效 JSON 应解析成功")
	}
	if len(detections) == 0 {
		t.Fatalf("数字字段命中时应记录检测，输出: %s", out)
	}
	dec := json.NewDecoder(strings.NewReader(string(out)))
	dec.UseNumber()
	var decoded map[string]any
	if err := dec.Decode(&decoded); err != nil {
		t.Fatalf("脱敏结果应为有效 JSON: %v (%s)", err, out)
	}
	if got := decoded["card"]; got != "[已脱敏:pii.credit_card]" {
		t.Fatalf("card 应被脱敏为占位符，得到 %#v (%s)", got, out)
	}
	n, ok := decoded["n"].(json.Number)
	if !ok || n != "42" {
		t.Fatalf("未命中的数字应保持 JSON 数字类型，得到 %#v", decoded["n"])
	}
}

// TestScrubFieldsFloat64IsScrubbed 覆盖 Go 值路径中的 float64 数字字段：
// 命中的银行卡号改写为字符串，未命中的数字保持 float64 类型。
func TestScrubFieldsFloat64IsScrubbed(t *testing.T) {
	res := ScrubFieldsWith(DefaultDetectorSet(), map[string]any{
		"card":  float64(4111111111111111),
		"count": float64(42),
	})
	if !detected(res, "pii.credit_card") {
		t.Fatalf("float64 银行卡号应被检测: %+v", res.Detections)
	}
	if got := res.Fields["card"]; got != "[已脱敏:pii.credit_card]" {
		t.Fatalf("card 应被脱敏为占位符，得到 %#v", got)
	}
	if got, ok := res.Fields["count"].(float64); !ok || got != 42 {
		t.Fatalf("未命中的数字应保持 float64 类型，得到 %#v", res.Fields["count"])
	}
}
