package runtime

import (
	"strings"
	"testing"
)

// benchText 生成典型的工具输入文本：单词语句 + 少量数字/路径/JSON 片段，
// 不含任何内置规则命中，也不构造对抗性数字密集文本。
func benchText(n int) string {
	const unit = `The quick brown fox jumps over the lazy dog. ` +
		`{"path":"/tmp/build.log","retry":3,"elapsed_ms":120}. `
	out := strings.Builder{}
	out.Grow(n + len(unit))
	for out.Len() < n {
		out.WriteString(unit)
	}
	return out.String()[:n]
}

func BenchmarkScrub100KB(b *testing.B) {
	set := DefaultDetectorSet()
	text := benchText(100 << 10)
	fields := map[string]any{"tool_input": map[string]any{"content": text}}
	b.ReportAllocs()
	b.SetBytes(int64(len(text)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ScrubFieldsWith(set, fields)
	}
}

func BenchmarkScrub1MB(b *testing.B) {
	set := DefaultDetectorSet()
	text := benchText(1 << 20)
	fields := map[string]any{"tool_input": map[string]any{"content": text}}
	b.ReportAllocs()
	b.SetBytes(int64(len(text)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ScrubFieldsWith(set, fields)
	}
}

// BenchmarkScrubPrefilterNoMatch：单字段 1KB、无任何命中，衡量门本身的开销。
func BenchmarkScrubPrefilterNoMatch(b *testing.B) {
	set := DefaultDetectorSet()
	fields := map[string]any{"prompt": "plain text without any sensitive value at all"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ScrubFieldsWith(set, fields)
	}
}

// BenchmarkScrubMatchDense：每 200 字节一个 email/键值赋值，衡量命中路径不回归。
func BenchmarkScrubMatchDense(b *testing.B) {
	set := DefaultDetectorSet()
	unit := "contact alice@example.com password = \"hunter2hunter2\" "
	text := strings.Repeat(unit, (100<<10)/len(unit))
	fields := map[string]any{"tool_input": map[string]any{"content": text}}
	b.ReportAllocs()
	b.SetBytes(int64(len(text)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ScrubFieldsWith(set, fields)
	}
}

// BenchmarkScanPlain100KB 衡量“门 + 无命中”的一次完整扫描，便于对比预过滤收益。
func BenchmarkScanPlain100KB(b *testing.B) {
	set := DefaultDetectorSet()
	text := benchText(100 << 10)
	b.ReportAllocs()
	b.SetBytes(int64(len(text)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ScrubFieldsWith(set, map[string]any{"cwd": text})
	}
}
