package postgres

import (
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func TestSensitiveExcerptsPreferDetections(t *testing.T) {
	fields := map[string]any{
		"payload": map[string]any{
			"text": "请联系 [已脱敏:pii.phone] 处理",
			"note": "其他 [已脱敏:pii.email] 内容",
		},
		"_axivow_dlp": map[string]any{"categories": []any{"pii.phone"}},
	}
	detections := []runtime.SensitiveDetection{{Category: "pii.phone", Field: "payload.text", Count: 1}}
	out := sensitiveExcerpts(fields, detections)
	if len(out) == 0 {
		t.Fatal("应提取到脱敏片段")
	}
	if out[0].Field != "payload.text" || !strings.Contains(out[0].Text, "[已脱敏:pii.phone]") {
		t.Fatalf("首个片段应来自命中字段: %#v", out[0])
	}
	for _, excerpt := range out {
		if excerpt.Field == "_axivow_dlp" {
			t.Fatal("不应把 DLP 元数据当作内容片段")
		}
	}
}

func TestSensitiveExcerptsFallbackForLegacyEvents(t *testing.T) {
	fields := map[string]any{
		"prompt": "旧事件 [已脱敏:secret.api_key] 上下文",
	}
	out := sensitiveExcerpts(fields, nil)
	if len(out) != 1 || out[0].Field != "prompt" {
		t.Fatalf("旧事件应按占位符回退提取: %#v", out)
	}
}

func TestExcerptTextKeepsPlaceholderNearby(t *testing.T) {
	prefix := strings.Repeat("前", 600)
	suffix := strings.Repeat("后", 600)
	out := excerptText(prefix+"[已脱敏:pii.phone]"+suffix, 200)
	if !strings.Contains(out, "[已脱敏:pii.phone]") {
		t.Fatalf("截断后仍应保留占位符: %q", out)
	}
	if !strings.HasPrefix(out, "…") || !strings.HasSuffix(out, "…") {
		t.Fatalf("超长文本应带省略标记: %q", out)
	}
}
