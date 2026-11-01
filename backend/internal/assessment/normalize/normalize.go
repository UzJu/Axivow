// Package normalize 为静态检测提供逐行文本归一化视图和列映射。
// 只做文本处理：不执行内容、不联网、不写盘。
package normalize

import (
	"strings"

	"golang.org/x/text/unicode/norm"
)

// maxClusterRunes 限制单个归一化簇的源 rune 数，避免病态输入导致高开销；
// 超过上限时强制切分，并把整行列映射降级为近似。
const maxClusterRunes = 256

// Kind 标识一种归一化视图。
type Kind string

const (
	KindRaw        Kind = "raw"
	KindNFKC       Kind = "nfkc"
	KindSkeleton   Kind = "skeleton"
	KindDelineated Kind = "delineated"
	// KindDecoded 标识解码视图；结果由 DecodeCandidates 返回，不按原始行对齐。
	KindDecoded Kind = "decoded"
)

// Document 是一种视图下按原始行切分的文本。
type Document struct {
	Kind  Kind
	Lines []Line
}

// Line 是视图中的一行文本及其列映射。
type Line struct {
	Text string
	// Cols 与 Text 的 rune 一一对应：Cols[i] 描述第 i 个 rune 在原文中的位置。
	Cols []Column
}

// Column 描述视图 rune 在原文中的位置（行号、行内 rune 列号，均从 1 起始）。
// Approx 为 true 表示只能近似映射：NFKC/骨架可能把 1 个源 rune 扩展为多个 rune，
// 或把多个源 rune 合成为 1 个 rune；解码文本没有逐字符对应关系。
type Column struct {
	Line   int
	Col    int
	Approx bool
}

// Text 按原始行拼接视图文本（行间以 \n 连接，保留末尾空行）。
func (d Document) Text() string {
	parts := make([]string, len(d.Lines))
	for i, l := range d.Lines {
		parts[i] = l.Text
	}
	return strings.Join(parts, "\n")
}

// View 生成指定视图；未知 kind 返回 ok=false。
func View(content string, kind Kind) (Document, bool) {
	switch kind {
	case KindRaw:
		return buildDocument(kind, content, identityLine), true
	case KindNFKC:
		return buildDocument(kind, content, nfkcLine), true
	case KindSkeleton:
		return buildDocument(kind, content, skeletonLine), true
	case KindDelineated:
		return buildDocument(kind, content, delineatedLine), true
	default:
		return Document{}, false
	}
}

// Views 返回 raw、nfkc、skeleton、delineated 四种逐行视图。
func Views(content string) []Document {
	kinds := []Kind{KindRaw, KindNFKC, KindSkeleton, KindDelineated}
	out := make([]Document, 0, len(kinds))
	for _, kind := range kinds {
		doc, _ := View(content, kind)
		out = append(out, doc)
	}
	return out
}

func buildDocument(kind Kind, content string, transform func(int, string) Line) Document {
	rawLines := strings.Split(content, "\n")
	lines := make([]Line, len(rawLines))
	for i, text := range rawLines {
		lines[i] = transform(i+1, text)
	}
	return Document{Kind: kind, Lines: lines}
}

// identityLine 原样保留文本，列映射恒等。
func identityLine(lineNo int, text string) Line {
	cols := make([]Column, 0, len(text))
	col := 0
	for range text {
		col++
		cols = append(cols, Column{Line: lineNo, Col: col})
	}
	return Line{Text: text, Cols: cols}
}

// nfkcLine 使用完整的 NFKC 规范化生成视图，并尽量保持列映射。
// NFKC 可能扩展（连字、方形符号）、合成（基字符+组合记号、半角假名+浊点）
// 或重排组合记号；无法逐字符对应时标记 Approx。
func nfkcLine(lineNo int, text string) Line {
	normText := norm.NFKC.String(text)
	if normText == text {
		return identityLine(lineNo, text)
	}
	src := []rune(text)
	textRunes := []rune(normText)
	cols := make([]Column, 0, len(textRunes))
	cut := false
	for i := 0; i < len(src); {
		j := i + 1
		for j < len(src) && j-i < maxClusterRunes {
			if stableBoundary(src[i:j], src[j]) {
				break
			}
			j++
		}
		if j-i == maxClusterRunes && j < len(src) {
			cut = true
		}
		cols = appendClusterCols(cols, lineNo, src[i:j], i)
		i = j
	}
	// 强制切分后映射不再可靠，整行降级为近似。
	if cut {
		for k := range cols {
			cols[k].Approx = true
		}
	}
	// 保证与 NFKC 文本的 rune 数严格对齐（正常路径不会触发）。
	if len(cols) > len(textRunes) {
		cols = cols[:len(textRunes)]
	}
	for len(cols) < len(textRunes) {
		c := Column{Line: lineNo, Col: len(src), Approx: true}
		if len(cols) > 0 {
			c.Col = cols[len(cols)-1].Col
		}
		cols = append(cols, c)
	}
	return Line{Text: normText, Cols: cols}
}

// stableBoundary 判断在 window 后追加 next 是否会改变 window 的规范化结果。
// 相等说明二者之间没有组合或重排，可以安全地作为映射簇边界。
func stableBoundary(window []rune, next rune) bool {
	w := string(window)
	n := string(next)
	return norm.NFKC.String(w+n) == norm.NFKC.String(w)+norm.NFKC.String(n)
}

// appendClusterCols 对源 rune 簇计算列映射：逐前缀规范化并对比公共前缀，
// 置换/合成部分标记 Approx；簇只有 1 个源 rune 且输出 1 个 rune 时视为精确。
func appendClusterCols(cols []Column, lineNo int, src []rune, start int) []Column {
	base := len(cols)
	prev := []rune{}
	for k := range src {
		cur := []rune(norm.NFKC.String(string(src[:k+1])))
		p := commonPrefixLen(prev, cur)
		// prev 尾部被组合/重排改写，对应列只能近似。
		for idx := p; idx < len(prev); idx++ {
			cols[base+idx].Approx = true
		}
		oldTail := len(prev) - p
		newTail := len(cur) - p
		srcCol := start + k + 1
		switch {
		case newTail > oldTail:
			for n := 0; n < newTail-oldTail; n++ {
				cols = append(cols, Column{Line: lineNo, Col: srcCol, Approx: true})
			}
		case newTail < oldTail:
			cols = cols[:len(cols)-(oldTail-newTail)]
		}
		prev = cur
	}
	if len(src) == 1 && len(prev) == 1 && len(cols) == base+1 {
		cols[base].Approx = false
	}
	return cols
}

func commonPrefixLen(a, b []rune) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	for i := 0; i < n; i++ {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}

// skeletonLine 先做 NFKC 子集，再套用同形字骨架映射。
func skeletonLine(lineNo int, text string) Line {
	base := nfkcLine(lineNo, text)
	var b strings.Builder
	b.Grow(len(base.Text))
	cols := make([]Column, 0, len(base.Text))
	idx := 0
	for _, r := range base.Text {
		src := base.Cols[idx]
		idx++
		repl, ok := confusableRune(r)
		if !ok {
			b.WriteRune(r)
			cols = append(cols, src)
			continue
		}
		cols = appendExpanded(&b, cols, src, string(repl))
	}
	return Line{Text: b.String(), Cols: cols}
}

// delineatedLine 移除全部不可见格式字符（Cf、零宽、BOM、双向控制、Tag 区）。
// 保留下来的 rune 仍可精确映射到原列。
func delineatedLine(lineNo int, text string) Line {
	var b strings.Builder
	b.Grow(len(text))
	cols := make([]Column, 0, len(text))
	col := 0
	for _, r := range text {
		col++
		if _, hidden := classifyInvisible(r); hidden {
			continue
		}
		b.WriteRune(r)
		cols = append(cols, Column{Line: lineNo, Col: col})
	}
	return Line{Text: b.String(), Cols: cols}
}

// appendExpanded 写入替换文本；替换文本不是单 rune 时标记近似映射。
func appendExpanded(b *strings.Builder, cols []Column, src Column, repl string) []Column {
	out := []rune(repl)
	approx := len(out) != 1
	for _, r := range out {
		b.WriteRune(r)
		c := src
		if approx {
			c.Approx = true
		}
		cols = append(cols, c)
	}
	return cols
}
