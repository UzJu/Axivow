package runtime

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

// findDetection 返回指定 (field, category) 的检测；不存在时测试失败。
func findDetection(t *testing.T, res DLPResult, field, category string) *Detection {
	t.Helper()
	for i := range res.Detections {
		if res.Detections[i].Field == field && res.Detections[i].Category == category {
			return &res.Detections[i]
		}
	}
	t.Fatalf("缺少检测 %s/%s: %+v", field, category, res.Detections)
	return nil
}

// runeSubstring 按 rune 偏移从原文取片段，用于验证 span 指向正确的位置。
func runeSubstring(t *testing.T, text string, sp Span) string {
	t.Helper()
	runes := []rune(text)
	if sp.Start < 0 || sp.End > len(runes) || sp.Start >= sp.End {
		t.Fatalf("span %+v 超出 rune 范围 [0,%d)", sp, len(runes))
	}
	return string(runes[sp.Start:sp.End])
}

func TestScrubSpansASCII(t *testing.T) {
	text := "mail alice@example.com now"
	res := ScrubFieldsWith(emailDetectorSet(t, false), map[string]any{"prompt": text})
	d := findDetection(t, res, "prompt", "pii.email")
	if d.Count != 1 {
		t.Fatalf("count=%d，期望 1", d.Count)
	}
	want := []Span{{Start: 5, End: 22}}
	if len(d.Spans) != 1 || d.Spans[0] != want[0] {
		t.Fatalf("spans=%+v，期望 %+v", d.Spans, want)
	}
	if got := runeSubstring(t, text, d.Spans[0]); got != "alice@example.com" {
		t.Fatalf("span 指向 %q", got)
	}
}

func TestScrubSpansMultipleMatches(t *testing.T) {
	text := "a@b.co and c@d.co"
	res := ScrubFieldsWith(emailDetectorSet(t, false), map[string]any{"prompt": text})
	d := findDetection(t, res, "prompt", "pii.email")
	if d.Count != 2 || len(d.Spans) != 2 {
		t.Fatalf("count=%d spans=%+v，期望 2/2", d.Count, d.Spans)
	}
	if d.Spans[0] != (Span{Start: 0, End: 6}) || d.Spans[1] != (Span{Start: 11, End: 17}) {
		t.Fatalf("spans 顺序或偏移错误: %+v", d.Spans)
	}
	if got := runeSubstring(t, text, d.Spans[1]); got != "c@d.co" {
		t.Fatalf("第二个 span 指向 %q", got)
	}
}

func TestScrubSpansCJKUsesRuneOffsets(t *testing.T) {
	text := "联系张三，邮箱 alice@example.com"
	res := ScrubFieldsWith(emailDetectorSet(t, false), map[string]any{"prompt": text})
	d := findDetection(t, res, "prompt", "pii.email")
	if len(d.Spans) != 1 {
		t.Fatalf("spans=%+v", d.Spans)
	}
	sp := d.Spans[0]
	// 前缀“联系张三，邮箱 ”是 8 个 rune（22 字节），span 必须是 rune 偏移。
	if wantStart := utf8.RuneCountInString("联系张三，邮箱 "); sp.Start != wantStart {
		t.Fatalf("start=%d，期望 rune 偏移 %d（字节偏移为 %d）", sp.Start, wantStart, len("联系张三，邮箱 "))
	}
	if got := runeSubstring(t, text, sp); got != "alice@example.com" {
		t.Fatalf("span 指向 %q", got)
	}
}

func TestScrubSpansPerCategoryOnSameField(t *testing.T) {
	// secret.api_key 规则先于 pii.email 执行；两类命中的 span 分别归属。
	text := "key sk-ant-abcdefgh12345678 mail alice@example.com"
	res := ScrubFieldsWith(emailDetectorSet(t, false), map[string]any{"prompt": text})
	api := findDetection(t, res, "prompt", "secret.api_key")
	email := findDetection(t, res, "prompt", "pii.email")
	if len(api.Spans) != 1 || runeSubstring(t, text, api.Spans[0]) != "sk-ant-abcdefgh12345678" {
		t.Fatalf("api_key spans=%+v", api.Spans)
	}
	if len(email.Spans) != 1 || runeSubstring(t, text, email.Spans[0]) != "alice@example.com" {
		t.Fatalf("email spans=%+v", email.Spans)
	}
}

// TestScrubSpansAfterPriorRuleRewrite 验证文本被前面的规则替换后，后续规则
// 的命中仍能通过偏移映射指回字段原文。
func TestScrubSpansAfterPriorRuleRewrite(t *testing.T) {
	text := `password = "hunter2hunter2" mail alice@example.com`
	res := ScrubFieldsWith(emailDetectorSet(t, false), map[string]any{"prompt": text})
	pw := findDetection(t, res, "prompt", "credential.password")
	if len(pw.Spans) != 1 || runeSubstring(t, text, pw.Spans[0]) != `password = "hunter2hunter2"` {
		t.Fatalf("password spans=%+v", pw.Spans)
	}
	email := findDetection(t, res, "prompt", "pii.email")
	if len(email.Spans) != 1 {
		t.Fatalf("email spans=%+v", email.Spans)
	}
	if got := runeSubstring(t, text, email.Spans[0]); got != "alice@example.com" {
		t.Fatalf("email span 指向 %q（替换后偏移未映射回原文）", got)
	}
}

func TestScrubSpansCappedAtTwenty(t *testing.T) {
	const hits = 25
	text := strings.Repeat("a@b.co ", hits)
	res := ScrubFieldsWith(emailDetectorSet(t, false), map[string]any{"prompt": text})
	d := findDetection(t, res, "prompt", "pii.email")
	if d.Count != hits {
		t.Fatalf("count=%d，期望完整命中数 %d（span 上限不应减少计数）", d.Count, hits)
	}
	if len(d.Spans) != maxDetectionSpans {
		t.Fatalf("spans=%d，期望上限 %d", len(d.Spans), maxDetectionSpans)
	}
	for i, sp := range d.Spans {
		if got := runeSubstring(t, text, sp); got != "a@b.co" {
			t.Fatalf("第 %d 个 span 指向 %q", i, got)
		}
		if i > 0 && sp.Start <= d.Spans[i-1].Start {
			t.Fatalf("spans 未按出现顺序: %+v", d.Spans)
		}
	}
	if d.Spans[0] != (Span{Start: 0, End: 6}) {
		t.Fatalf("首个 span=%+v", d.Spans[0])
	}
	wantLast := Span{Start: (maxDetectionSpans - 1) * 7, End: (maxDetectionSpans-1)*7 + 6}
	if d.Spans[maxDetectionSpans-1] != wantLast {
		t.Fatalf("末个 span=%+v，期望 %+v", d.Spans[maxDetectionSpans-1], wantLast)
	}
}

// TestScrubSpansURLUserinfoPreservedSuffix：URL userinfo 分支保留结构性后缀，
// 命中区间仍映射到原文中的真实片段。
func TestScrubSpansURLUserinfoPreservedSuffix(t *testing.T) {
	text := "https://alice:s3cret@example.com/x"
	fields := map[string]any{"tool_input": map[string]any{"url": text}}
	res := ScrubFieldsWith(emailDetectorSet(t, false), fields)
	d := findDetection(t, res, "tool_input.url", "pii.email")
	if len(d.Spans) != 1 {
		t.Fatalf("spans=%+v", d.Spans)
	}
	if got := runeSubstring(t, text, d.Spans[0]); got != "s3cret@example.com" {
		t.Fatalf("URL userinfo span 指向 %q", got)
	}
	scrubbed := res.Fields["tool_input"].(map[string]any)["url"].(string)
	if strings.Contains(scrubbed, "s3cret") || !strings.Contains(scrubbed, "@example.com") {
		t.Fatalf("URL 结构或脱敏改变: %q", scrubbed)
	}
}

// TestScrubSpansOmittedForSyntheticMatch：命中替换后的合成 token 时无法映射回
// 原文，必须只计数、不输出错误 span。
func TestScrubSpansOmittedForSyntheticMatch(t *testing.T) {
	set, err := CompileDetectorSet([]DetectorSpec{
		{Category: "zz.redacted_token", Pattern: `redacted`},
		{Category: "pii.email", Pattern: `[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}`},
	})
	if err != nil {
		t.Fatalf("自定义 detector 应可编译: %v", err)
	}
	text := "https://alice:s3cret@example.com/x"
	res := ScrubFieldsWith(set, map[string]any{"tool_input": map[string]any{"url": text}})
	d := findDetection(t, res, "tool_input.url", "zz.redacted_token")
	if d.Count != 1 {
		t.Fatalf("count=%d，期望 1", d.Count)
	}
	if len(d.Spans) != 0 {
		t.Fatalf("合成内容不应产生 span: %+v", d.Spans)
	}
}

func TestDLPMetadataIncludesSpans(t *testing.T) {
	text := "mail alice@example.com now"
	res := ScrubFieldsWith(emailDetectorSet(t, false), map[string]any{"prompt": text})
	meta := res.Metadata(true)
	if meta == nil {
		t.Fatal("命中时 Metadata 不应为 nil")
	}
	items, ok := meta["detections"].([]any)
	if !ok || len(items) == 0 {
		t.Fatalf("Metadata detections 缺失: %#v", meta)
	}
	var found bool
	for _, raw := range items {
		item, _ := raw.(map[string]any)
		if item["category"] != "pii.email" {
			continue
		}
		found = true
		spans, ok := item["spans"].([]any)
		if !ok || len(spans) != 1 {
			t.Fatalf("spans 字段缺失或数量错误: %#v", item)
		}
		first, _ := spans[0].(map[string]any)
		if first["start"] != 5 || first["end"] != 22 {
			t.Fatalf("spans 内容错误: %#v", first)
		}
	}
	if !found {
		t.Fatalf("Metadata 缺少 pii.email 检测: %#v", meta)
	}

	// 序列化后包含 spans，且不泄漏命中原文。
	encoded, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	s := string(encoded)
	if !strings.Contains(s, `"spans"`) || !strings.Contains(s, `"start"`) || !strings.Contains(s, `"end"`) {
		t.Fatalf("序列化结果缺少 spans: %s", s)
	}
	if strings.Contains(s, "alice@example.com") || strings.Contains(s, "s3cret") {
		t.Fatalf("元数据泄漏原文: %s", s)
	}
}
