package runtime

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// disablePrefilter 返回关闭全部门的副本；必须深拷贝内部切片，避免污染
// DefaultDetectorSet 的共享状态。
func disablePrefilter(set DetectorSet) DetectorSet {
	out := DetectorSet{specs: append([]DetectorSpec(nil), set.specs...), captureOriginal: set.captureOriginal}
	out.detectors = make([]detector, len(set.detectors))
	copy(out.detectors, set.detectors)
	for i := range out.detectors {
		out.detectors[i].gate = prefilter{}
	}
	return out
}

func TestScrubPrefilterPreservesSemantics(t *testing.T) {
	set := DefaultDetectorSet()
	plain := disablePrefilter(set)
	texts := []string{
		"", "plain text", "AKIAABCDEFGHIJKLMNOP",
		"postgres://app:hunter2hunter2@db.internal:5432/app",
		"call +8613812345678 or 13812345678",
		"card 4111 1111 1111 1111",
		`password = "hunter2hunter2"`,
		"contact alice@example.com",
		"-----BEGIN RSA PRIVATE KEY-----\nMIIEow\n-----END RSA PRIVATE KEY-----",
	}
	for _, text := range texts {
		fields := map[string]any{"tool_input": map[string]any{"text": text, "url": "https://user:pass@host/x"}}
		gated := ScrubFieldsWith(set, fields)
		want := ScrubFieldsWith(plain, fields)
		if !reflect.DeepEqual(gated.Fields, want.Fields) || !reflect.DeepEqual(gated.Detections, want.Detections) {
			t.Fatalf("text %q: 门改变了结果\n gated=%+v\n want=%+v", text, gated, want)
		}
		if !reflect.DeepEqual(gated.Scan, want.Scan) {
			t.Fatalf("text %q: 门改变了扫描统计\n gated=%+v\n want=%+v", text, gated.Scan, want.Scan)
		}
	}
}

func FuzzPrefilterNeverMisses(f *testing.F) {
	seeds := []string{
		"", "a", "AKIA", "password=", "alice@example.com", "4111 1111 1111 1111",
		"-----BEGIN ", "https://u:p@h/", "13812345678", "ſccountkey",
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 4096 {
			s = s[:4096]
		}
		set := DefaultDetectorSet()
		gated := ScrubFieldsWith(set, map[string]any{"text": s})
		plain := ScrubFieldsWith(disablePrefilter(set), map[string]any{"text": s})
		if !reflect.DeepEqual(gated.Fields, plain.Fields) {
			t.Fatalf("输入 %q: 门改变了脱敏输出\n gated=%q\n plain=%q", s, gated.Fields["text"], plain.Fields["text"])
		}
		if !reflect.DeepEqual(gated.Detections, plain.Detections) {
			t.Fatalf("输入 %q: 门改变了检测集合\n gated=%+v\n plain=%+v", s, gated.Detections, plain.Detections)
		}
	})
}

func TestScrubPrefilterConcurrent(t *testing.T) {
	set := DefaultDetectorSet()
	done := make(chan struct{})
	for w := 0; w < 8; w++ {
		go func() {
			defer func() { done <- struct{}{} }()
			for i := 0; i < 50; i++ {
				_ = ScrubFieldsWith(set, map[string]any{
					"prompt": "contact alice@example.com key sk-ant-abcdefgh12345678",
				})
			}
		}()
	}
	for i := 0; i < 8; i++ {
		<-done
	}
}

// TestScrubUsesGate 通过测试钩子直接观测“实际执行了几条正则”：无门规则与
// 门对当前文本成立之外的规则都必须被跳过。
func TestScrubUsesGate(t *testing.T) {
	set := DefaultDetectorSet()
	text := "plain text 42 without any sensitive value at all"
	var scratch scanScratch
	expect := 0
	for _, d := range set.detectors {
		if d.gate.empty() || d.gate.mayMatch(text, &scratch) {
			expect++
		}
		scratch.reset()
	}
	if expect >= len(set.detectors) {
		t.Fatalf("门未覆盖任何规则：%d/%d 都会执行", expect, len(set.detectors))
	}
	runs := 0
	scrubRegexRunHook = func() { runs++ }
	defer func() { scrubRegexRunHook = nil }()
	_ = ScrubFieldsWith(set, map[string]any{"prompt": text})
	if runs != expect {
		t.Fatalf("实际执行正则 %d 次，期望 %d 次（门未接线或接线错误）", runs, expect)
	}
}

func TestScrubTruncatesLongFieldWithCoverage(t *testing.T) {
	set := DefaultDetectorSet()
	// "cwd" 使用默认 64KiB 上限（大文本叶子如 prompt/content 为 128KiB）。
	long := strings.Repeat("x", maxScrubStringBytes+1024)
	res := ScrubFieldsWith(set, map[string]any{"cwd": long})
	got := res.Fields["cwd"].(string)
	if !strings.HasSuffix(got, truncatedTailMarker) {
		t.Fatalf("超长字段未被截断: tail=%q", got[len(got)-40:])
	}
	if res.Scan.BytesSkipped < 1024 {
		t.Fatalf("BytesSkipped=%d，期望 ≥1024", res.Scan.BytesSkipped)
	}
	if res.Scan.Truncated != 1 {
		t.Fatalf("Truncated=%d，期望 1", res.Scan.Truncated)
	}
	found := false
	for _, c := range res.Coverage {
		if c.Path == "cwd" && c.State == CoverageTruncated {
			found = true
		}
		if c.Path == "cwd" && c.State == CoverageObserved {
			t.Fatal("被截断的字段不得同时声明 observed")
		}
	}
	if !found {
		t.Fatalf("Coverage 缺少 cwd=truncated: %+v", res.Coverage)
	}
}

func TestScrubBudgetExhaustionMarksNotCollected(t *testing.T) {
	set := DefaultDetectorSet()
	// 8 个“content”大文本叶子各 128KiB，合计 1MiB，超过 512KiB 总预算。
	toolInput := map[string]any{}
	for i := 0; i < 8; i++ {
		toolInput["file"+strconv.Itoa(i)] = map[string]any{
			"content": strings.Repeat("y", maxScrubLargeStringBytes),
		}
	}
	res := ScrubFieldsWith(set, map[string]any{"tool_input": toolInput})
	if res.Scan.BytesSkipped == 0 {
		t.Fatal("总预算耗尽必须记录 BytesSkipped")
	}
	if res.Scan.NotCollected == 0 {
		t.Fatalf("预算耗尽必须记录 NotCollected: %+v", res.Scan)
	}
	notCollected := 0
	for _, c := range res.Coverage {
		if c.State == CoverageNotCollected {
			notCollected++
		}
	}
	if notCollected < res.Scan.NotCollected {
		t.Fatalf("预算耗尽的覆盖声明不足: %+v", res.Coverage)
	}
}

func TestScrubTruncationKeepsDetectionsInPrefix(t *testing.T) {
	set := DefaultDetectorSet()
	prefix := "password = \"hunter2hunter2\" "
	text := prefix + strings.Repeat("z", maxScrubStringBytes)
	res := ScrubFieldsWith(set, map[string]any{"cwd": text}) // 默认 64KiB 上限
	cats := map[string]bool{}
	for _, d := range res.Detections {
		cats[d.Category] = true
	}
	if !cats["credential.password"] {
		t.Fatalf("截断前缀内的命中丢失: %+v", res.Detections)
	}
}

func TestScanMemoReusesIdenticalStrings(t *testing.T) {
	set := DefaultDetectorSet()
	memo := NewScanMemo()
	text := "contact alice@example.com key sk-ant-abcdefgh12345678"
	fields1 := ScrubFieldsWithMemo(set, memo, map[string]any{"prompt": text})
	if fields1.Scan.BytesScanned == 0 {
		t.Fatal("首次扫描必须记录 BytesScanned")
	}
	fields2 := ScrubFieldsWithMemo(set, memo, map[string]any{"output": text})
	if fields2.Scan.BytesScanned != 0 {
		t.Fatalf("相同内容第二次不应全量扫描，BytesScanned=%d", fields2.Scan.BytesScanned)
	}
	if fields2.Scan.MemoHits == 0 {
		t.Fatal("第二次必须命中 memo")
	}
	if fields2.Fields["output"] != fields1.Fields["prompt"] {
		t.Fatalf("memo 复用改变了脱敏结果: %q vs %q", fields2.Fields["output"], fields1.Fields["prompt"])
	}
	// 检测计数必须与独立扫描一致。
	alone := ScrubFieldsWith(set, map[string]any{"output": text})
	if !reflect.DeepEqual(fields2.Detections, alone.Detections) {
		t.Fatalf("memo 检测重放不一致\n got=%+v\nwant=%+v", fields2.Detections, alone.Detections)
	}
	// spans 也必须随 memo 重放：相同字符串的命中位置相对原文不变。
	d := findDetection(t, fields2, "output", "pii.email")
	if len(d.Spans) != 1 || runeSubstring(t, text, d.Spans[0]) != "alice@example.com" {
		t.Fatalf("memo 重放的 spans 错误: %+v", d.Spans)
	}
}

func TestScanMemoKeyIncludesURLField(t *testing.T) {
	set := DefaultDetectorSet()
	memo := NewScanMemo()
	// email 命中跨过 userinfo 与 host 的分界：URL 字段走结构化保留，
	// 非 URL 字段走整段占位符，两者输出必须不同。
	text := "https://alice:s3cret@example.com/x"
	a := ScrubFieldsWithMemo(set, memo, map[string]any{"url": text})
	b := ScrubFieldsWithMemo(set, memo, map[string]any{"prompt": text})
	if a.Fields["url"].(string) == b.Fields["prompt"].(string) {
		t.Fatalf("URL 字段与非 URL 字段的脱敏结果必须区分，memo 键必须包含 isURLField: %q", a.Fields["url"])
	}
	if !strings.Contains(a.Fields["url"].(string), "@example.com") {
		t.Fatalf("URL userinfo 结构未保留: %q", a.Fields["url"])
	}
}

func TestScanMemoDisabledForCaptureOriginal(t *testing.T) {
	set, err := CompileDetectorSetWithCapture(nil, true)
	if err != nil {
		t.Fatal(err)
	}
	memo := NewScanMemo()
	text := "contact alice@example.com"
	first := ScrubFieldsWithMemo(set, memo, map[string]any{"prompt": text})
	second := ScrubFieldsWithMemo(set, memo, map[string]any{"output": text})
	if len(first.Detections) == 0 || len(second.Detections) == 0 {
		t.Fatalf("应命中 pii.email: %+v / %+v", first.Detections, second.Detections)
	}
	if second.Detections[0].Original != first.Detections[0].Original {
		t.Fatal("captureOriginal 模式下原文样本应逐字段重新捕获")
	}
	if second.Scan.MemoHits != 0 {
		t.Fatal("captureOriginal 模式下 MemoHits 必须为 0")
	}
	if second.Scan.BytesScanned == 0 {
		t.Fatal("captureOriginal 模式下第二次仍必须真实扫描")
	}
}

func TestScanMemoBounded(t *testing.T) {
	memo := NewScanMemo()
	set := DefaultDetectorSet()
	for i := 0; i < 20000; i++ {
		_ = ScrubFieldsWithMemo(set, memo, map[string]any{"prompt": strconv.Itoa(i) + " alice@example.com"})
		if memo.bytes > maxScanMemoBytes {
			t.Fatalf("memo 超过上限: %d", memo.bytes)
		}
		if len(memo.entries) > maxScanMemoEntries {
			t.Fatalf("memo 条目超过上限: %d", len(memo.entries))
		}
	}
}

// TestScanMemoSharesBudgetAcrossFieldsAndRaw 确认共享 memo 时，512KiB 预算是
// fields 与 raw 的合计，而不是每次调用各一份。
func TestScanMemoSharesBudgetAcrossFieldsAndRaw(t *testing.T) {
	set := DefaultDetectorSet()
	memo := NewScanMemo()
	fields := map[string]any{}
	for i := 0; i < 4; i++ {
		// 内容必须互不相同，否则 memo 会去重，预算不会被消耗。
		fields["k"+strconv.Itoa(i)] = map[string]any{
			"content": strings.Repeat(string(rune('a'+i)), maxScrubLargeStringBytes),
		}
	}
	_ = ScrubFieldsWithMemo(set, memo, fields) // 4×128KiB 恰好耗尽 512KiB
	if memo.budget.remaining != 0 {
		t.Fatalf("fields 扫描后预算余量=%d，期望 0", memo.budget.remaining)
	}
	raw := []byte(`{"content":"` + strings.Repeat("z", 256) + `"}`)
	if _, _, ok := ScrubJSONWithMemo(set, memo, raw); !ok {
		t.Fatal("raw 仍应可解析")
	}
	if memo.budget.remaining != 0 {
		t.Fatalf("raw 扫描不应获得新预算，剩余=%d", memo.budget.remaining)
	}
}

// TestScrubJSONWithMemoReusesFieldsScan 确认 raw 中与 fields 相同的字符串命中 memo。
func TestScrubJSONWithMemoReusesFieldsScan(t *testing.T) {
	set := DefaultDetectorSet()
	memo := NewScanMemo()
	value := "contact alice@example.com"
	_ = ScrubFieldsWithMemo(set, memo, map[string]any{"prompt": value})
	raw := []byte(`{"prompt":"` + value + `"}`)
	out, detections, ok := ScrubJSONWithMemo(set, memo, raw)
	if !ok {
		t.Fatal("raw 应可解析")
	}
	if strings.Contains(string(out), "alice@example.com") {
		t.Fatalf("raw 未脱敏: %s", out)
	}
	if len(detections) == 0 {
		t.Fatal("memo 重放后仍应产生检测计数")
	}
	for _, d := range detections {
		if d.Category == "pii.email" && d.Count != 1 {
			t.Fatalf("memo 重放计数错误: %+v", d)
		}
	}
}
