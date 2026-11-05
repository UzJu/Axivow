package inspect

import (
	"regexp/syntax"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxHoldbackLen 是流式 holdback 的明确上限：无界量词（*、+、{m,}）以及
// 计算值超过该上限的有限模式都按此值计。流式场景无法为无界模式给出有限的
// 真实上界，这里选择一个保守的固定值：既避免用正则字符串长度近似造成的
// 严重低估（例如 \d{16} 被估成 6 字节），也避免 holdback 无限增长。单个
// 匹配超过该长度的流式文本仍可能无法完整确认，属于已知限制。
const maxHoldbackLen = 4096

// 预过滤候选字面量的规模上限，仅用于控制 Compile 期间的开销；放弃候选
// 只会让预过滤变弱（回退到全量扫描），不会漏检。
const (
	maxCandidateRunes    = 64
	maxCandidateLiterals = 4096
)

// requiredLiteral 是一条正则在任何匹配中都必然包含的字面量。
type requiredLiteral struct {
	lit  string
	fold bool // 需要按 (?i) 大小写不敏感比较
}

// extractRequiredLiteral 用 regexp/syntax 分析正则，提取一个必然出现在每次
// 匹配中的字面量。无法确定时返回 false，调用方回退为不做预过滤：宁可多扫描
// 也绝不能漏检。
func extractRequiredLiteral(pattern string) (requiredLiteral, bool) {
	lit, ok, _ := analyzePattern(pattern)
	return lit, ok
}

// analyzePattern 只解析一次正则语法树，同时提取必需字面量并计算最大匹配
// 长度上界。解析失败时返回无预过滤与保守的最大长度。
func analyzePattern(pattern string) (requiredLiteral, bool, int) {
	expr, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return requiredLiteral{}, false, maxHoldbackLen
	}
	maxLen := maxMatchLen(expr)
	var best requiredLiteral
	for _, l := range guaranteedLiterals(expr) {
		if l.lit == "" {
			continue
		}
		if len(l.lit) > len(best.lit) {
			best = l
		}
	}
	return best, best.lit != "", maxLen
}

// guaranteedLiterals 返回一组字面量，每次匹配都必然同时包含其中每一个。
// 只有能证明“必然出现”的结构才返回字面量；无法证明时返回空集。
func guaranteedLiterals(re *syntax.Regexp) []requiredLiteral {
	switch re.Op {
	case syntax.OpLiteral:
		if len(re.Rune) == 0 {
			return nil
		}
		fold := re.Flags&syntax.FoldCase != 0
		return []requiredLiteral{{lit: string(re.Rune), fold: fold}}
	case syntax.OpCapture:
		if len(re.Sub) == 1 {
			return guaranteedLiterals(re.Sub[0])
		}
		return nil
	case syntax.OpConcat:
		var out []requiredLiteral
		seen := make(map[requiredLiteral]bool)
		for _, sub := range re.Sub {
			for _, l := range guaranteedLiterals(sub) {
				if l.lit == "" || seen[l] {
					continue
				}
				seen[l] = true
				out = append(out, l)
			}
		}
		return out
	case syntax.OpAlternate:
		return alternationGuaranteed(re.Sub)
	case syntax.OpPlus:
		if len(re.Sub) == 1 {
			return guaranteedLiterals(re.Sub[0])
		}
		return nil
	case syntax.OpRepeat:
		// 至少重复一次时，子表达式必然出现；{0,n} 与 ? 可能整体不出现。
		if re.Min >= 1 && len(re.Sub) == 1 {
			return guaranteedLiterals(re.Sub[0])
		}
		return nil
	}
	return nil
}

// alternationGuaranteed 为 alternation 寻找所有分支共有的字面量：只有每个
// 分支的每次匹配都必然包含该字面量时才返回。实现上枚举第一个分支保证字面量
// 的所有子串，并验证其余分支的保证字面量都包含它。
func alternationGuaranteed(branches []*syntax.Regexp) []requiredLiteral {
	if len(branches) == 0 {
		return nil
	}
	first := guaranteedLiterals(branches[0])
	if len(first) == 0 {
		return nil
	}
	rest := make([][]requiredLiteral, 0, len(branches)-1)
	for _, b := range branches[1:] {
		lits := guaranteedLiterals(b)
		if len(lits) == 0 {
			return nil
		}
		rest = append(rest, lits)
	}
	var best requiredLiteral
	for _, cand := range candidateLiterals(first) {
		if len(cand.lit) <= len(best.lit) {
			continue
		}
		ok := true
		for _, lits := range rest {
			if !allContain(lits, cand) {
				ok = false
				break
			}
		}
		if ok {
			best = cand
		}
	}
	if best.lit == "" {
		return nil
	}
	return []requiredLiteral{best}
}

// candidateLiterals 枚举字面量本身及其所有子串，作为“所有分支共有”的候选。
// 大写写死规模上限，超出部分直接放弃（只会削弱预过滤）。
func candidateLiterals(lits []requiredLiteral) []requiredLiteral {
	out := make([]requiredLiteral, 0, 16)
	seen := make(map[requiredLiteral]bool)
	add := func(l requiredLiteral) bool {
		if l.lit == "" || seen[l] {
			return true
		}
		seen[l] = true
		out = append(out, l)
		return len(out) < maxCandidateLiterals
	}
	for _, l := range lits {
		if !add(l) {
			return out
		}
		runes := []rune(l.lit)
		limit := len(runes)
		if limit > maxCandidateRunes {
			limit = maxCandidateRunes
		}
		for length := limit; length >= 1; length-- {
			for i := 0; i+length <= len(runes); i++ {
				if !add(requiredLiteral{lit: string(runes[i : i+length]), fold: l.fold}) {
					return out
				}
			}
		}
	}
	return out
}

// allContain 报告每个已保证字面量是否都必然包含 cand。
func allContain(lits []requiredLiteral, cand requiredLiteral) bool {
	for _, l := range lits {
		if !literalContains(l, cand) {
			return false
		}
	}
	return true
}

// literalContains 判断“匹配文本必然包含字面量 have”能否推出“必然包含 want”。
// 大小写折叠采用保守规则：不敏感候选与不敏感字面量按折叠等价比较；敏感候选
// 遇到折叠字面量时不作保证；敏感字面量之间按字节包含判断。
func literalContains(have, want requiredLiteral) bool {
	if want.fold {
		return foldContainsString(have.lit, want.lit)
	}
	return !have.fold && strings.Contains(have.lit, want.lit)
}

// foldContainsString 按 Unicode 简单大小写折叠判断 sub 是否为 s 的子串。
func foldContainsString(s, sub string) bool {
	if sub == "" {
		return true
	}
	needle := []rune(sub)
	haystack := []rune(s)
	for i := 0; i+len(needle) <= len(haystack); i++ {
		ok := true
		for j := range needle {
			if foldRune(haystack[i+j]) != foldRune(needle[j]) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

// foldRune 返回 rune 所在大小写折叠轨道的最小成员。两个 rune 折叠等价当且
// 仅当它们的轨道最小成员相同，因此归一化后可用普通字节包含判断。
func foldRune(r rune) rune {
	min := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		if f < min {
			min = f
		}
	}
	return min
}

// foldNormalize 把字符串逐 rune 归一化为折叠轨道最小成员，用于大小写不敏感
// 预过滤。
func foldNormalize(s string) string {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		// ASCII 字母的折叠轨道最小成员就是大写形式。
		return strings.ToUpper(s)
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		b.WriteRune(foldRune(r))
	}
	return b.String()
}

// literalMayMatch 报告文本是否可能命中该规则。required 为空表示无法预过滤，
// 永远返回 true。folded 与 foldedReady 由调用方在一次 Scan 内缓存折叠文本，
// 避免对同一字段重复归一化。
func literalMayMatch(cr *compiledRule, text string, folded *string, foldedReady *bool) bool {
	if cr.required == "" {
		return true
	}
	if strings.Contains(text, cr.required) {
		return true
	}
	if !cr.requiredFold {
		return false
	}
	if !*foldedReady {
		*folded = foldNormalize(text)
		*foldedReady = true
	}
	return strings.Contains(*folded, cr.requiredNorm)
}

// maxMatchLen 计算正则单次匹配的最大字节长度上界，用于流式 holdback。
// 无界量词或超过 maxHoldbackLen 的有限模式返回 maxHoldbackLen。
func maxMatchLen(re *syntax.Regexp) int {
	n, unbounded := matchLenBounds(re)
	if unbounded || n >= maxHoldbackLen {
		return maxHoldbackLen
	}
	return n
}

// matchLenBounds 返回匹配长度上界；第二返回值表示长度无界。
func matchLenBounds(re *syntax.Regexp) (int, bool) {
	switch re.Op {
	case syntax.OpLiteral:
		total := 0
		fold := re.Flags&syntax.FoldCase != 0
		for _, r := range re.Rune {
			if fold {
				total += foldMaxRuneLen(r)
			} else {
				total += runeLen(r)
			}
			if total >= maxHoldbackLen {
				return maxHoldbackLen, false
			}
		}
		return total, false
	case syntax.OpCharClass:
		if re.Flags&syntax.FoldCase != 0 {
			// 折叠后的字符类可能匹配更长编码的折叠成员（如 k/K/Kelvin）。
			return utf8.UTFMax, false
		}
		max := 0
		for i := 0; i+1 < len(re.Rune); i += 2 {
			if n := runeLen(re.Rune[i+1]); n > max {
				max = n
			}
		}
		return max, false
	case syntax.OpAnyChar, syntax.OpAnyCharNotNL:
		return utf8.UTFMax, false
	case syntax.OpCapture:
		if len(re.Sub) == 1 {
			return matchLenBounds(re.Sub[0])
		}
		return 0, true
	case syntax.OpConcat:
		total := 0
		for _, sub := range re.Sub {
			n, unbounded := matchLenBounds(sub)
			if unbounded {
				return 0, true
			}
			total += n
			if total >= maxHoldbackLen {
				return maxHoldbackLen, false
			}
		}
		return total, false
	case syntax.OpAlternate:
		max := 0
		for _, sub := range re.Sub {
			n, unbounded := matchLenBounds(sub)
			if unbounded {
				return 0, true
			}
			if n > max {
				max = n
			}
		}
		return max, false
	case syntax.OpQuest:
		if len(re.Sub) == 1 {
			return matchLenBounds(re.Sub[0])
		}
		return 0, true
	case syntax.OpStar:
		return unboundedOrZero(re)
	case syntax.OpPlus:
		return unboundedOrZero(re)
	case syntax.OpRepeat:
		if re.Max < 0 {
			return unboundedOrZero(re)
		}
		if len(re.Sub) != 1 {
			return 0, true
		}
		if re.Max == 0 {
			return 0, false
		}
		sub, unbounded := matchLenBounds(re.Sub[0])
		if unbounded {
			return 0, true
		}
		total := re.Max * sub
		if total >= maxHoldbackLen {
			return maxHoldbackLen, false
		}
		return total, false
	}
	// 零宽断言（^、$、\b 等）与空匹配长度为 0；未知操作按无界保守处理。
	switch re.Op {
	case syntax.OpNoMatch, syntax.OpEmptyMatch, syntax.OpBeginLine, syntax.OpEndLine,
		syntax.OpBeginText, syntax.OpEndText, syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return 0, false
	}
	return 0, true
}

// unboundedOrZero 处理 * 与 +：子表达式最长只能匹配 0 字节时整体仍为 0，
// 否则长度无界。
func unboundedOrZero(re *syntax.Regexp) (int, bool) {
	if len(re.Sub) == 1 {
		n, unbounded := matchLenBounds(re.Sub[0])
		if !unbounded && n == 0 {
			return 0, false
		}
	}
	return 0, true
}

func runeLen(r rune) int {
	if n := utf8.RuneLen(r); n > 0 {
		return n
	}
	return utf8.UTFMax
}

// foldMaxRuneLen 返回 rune 折叠轨道成员的最大 UTF-8 编码长度。
func foldMaxRuneLen(r rune) int {
	max := runeLen(r)
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		if n := runeLen(f); n > max {
			max = n
		}
	}
	return max
}
