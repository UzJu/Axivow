package runtime

import (
	"regexp/syntax"
	"strings"
	"unicode"
	"unicode/utf8"
)

// requiredLiteral 是一条正则在任何一次匹配中都必然包含的字面量。
// fold=true 时 lit 已在编译期折叠规范化，扫描时与 foldNormalize(text) 比较。
type requiredLiteral struct {
	lit  string
	fold bool
}

// prefilter 是规则匹配的“必然条件”：只有 minDigits、minDigitRun 满足、每个
// group 至少命中一个字面量、且 branches 中至少一个分支成立时，正则才可能
// 匹配。全为零表示无门（总是执行正则）。
//
// groups 是合取范式：每个 group 是“至少命中一个候选”，所有 group 必须成立。
// branches 是析取范式：每个分支本身是一组更强的合取条件（groups + 数字门），
// 匹配文本必须至少满足其中一个分支。用于 alternation 这类无法压成单个
// “必然字面量”的结构；分支条件只会让门更强，不会放宽 groups 的约束。
//
// 门只用于跳过必然不匹配的规则，绝不参与匹配本身；任何提取不确定的结构
// 都直接放弃门（回退全量扫描），因此门为假 ⇒ 正则必不匹配。
type prefilter struct {
	groups    [][]requiredLiteral
	minDigits int
	// minDigitRun 是匹配中必然存在的最长连续 ASCII 数字串长度下界。
	// 用于 cn_id/phone 这类“数字可以不连续出现”但结构上必有长数字段的规则。
	minDigitRun int
	branches    []prefilter
}

func (p prefilter) empty() bool {
	return len(p.groups) == 0 && p.minDigits == 0 && p.minDigitRun == 0 && len(p.branches) == 0
}

// maxPrefilterBranches 限制析取分支数量；超过上限直接放弃门（回退全量扫描）。
const maxPrefilterBranches = 64

// minDiscriminatingDigitBound 是数字门生效的最小下界。1 位数字几乎出现在所有
// 文本里，不构成有意义的门；低于该下界时按“无门”处理（回退全量扫描），
// 避免把必然成立但无区分度的条件伪装成预过滤收益。
const minDiscriminatingDigitBound = 2

// compilePrefilter 从与 regexp.Compile 完全相同的 pattern 推导必要条件。
// 解析失败时返回空门（回退全量扫描），绝不因优化而漏检。
func compilePrefilter(pattern string) prefilter {
	expr, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return prefilter{}
	}
	minDigits := requiredDigits(expr)
	if minDigits < minDiscriminatingDigitBound {
		minDigits = 0
	}
	_, digitRun := requiredDigitRun(expr)
	if digitRun < minDiscriminatingDigitBound {
		digitRun = 0
	}
	return prefilter{
		groups:      requiredGroups(expr),
		minDigits:   minDigits,
		minDigitRun: digitRun,
		branches:    alternativeConditions(expr),
	}
}

// requiredGroups 返回若干组字面量：任何一次匹配都必须让每组至少命中一个。
// 仅当结构能证明“必然出现”时才产出组；无法证明的部分直接省略。
func requiredGroups(re *syntax.Regexp) [][]requiredLiteral {
	switch re.Op {
	case syntax.OpLiteral:
		// 直接的字面量子表达式本身就是一个必然组（例如 concat 中的
		// "aws_secret_access_key" 或 "@"）。
		if lits := guaranteedLiterals(re); len(lits) > 0 {
			return [][]requiredLiteral{lits}
		}
	case syntax.OpCapture:
		if len(re.Sub) == 1 {
			return requiredGroups(re.Sub[0])
		}
	case syntax.OpConcat:
		// concat 的每个子表达式都必须匹配，因此每个子表达式推导出的组都是
		// 整条规则的必要条件。
		var out [][]requiredLiteral
		for i := 0; i < len(re.Sub); {
			// regexp/syntax 会把 alternation 的公共前缀提出来（例如
			// "gh[...]|github_pat_..." 变成 "g"+"(?:h[...]|ithub_pat_...)"）。
			// 把连续固定字面量前缀与紧邻分支的首字面量合并，得到更强且仍必然
			// 成立的候选（"gh"/"github_pat_"）。
			prefix, prefixFold, prefixEnd := fixedLiteralPrefix(re.Sub, i)
			if prefixEnd > i && prefixEnd < len(re.Sub) {
				if alt := re.Sub[prefixEnd]; alt.Op == syntax.OpAlternate {
					if group, ok := combineAlternatePrefix(prefix, prefixFold, alt); ok {
						out = append(out, group)
						i = prefixEnd + 1
						continue
					}
				}
			}
			if prefixEnd > i {
				out = append(out, []requiredLiteral{{lit: prefix, fold: prefixFold}})
				i = prefixEnd
				continue
			}
			out = append(out, requiredGroups(re.Sub[i])...)
			i++
		}
		return out
	case syntax.OpPlus:
		if len(re.Sub) == 1 {
			return requiredGroups(re.Sub[0])
		}
	case syntax.OpRepeat:
		// 只有最少重复次数 ≥1 时，子表达式才必然出现一次。
		if re.Min >= 1 && len(re.Sub) == 1 {
			return requiredGroups(re.Sub[0])
		}
	case syntax.OpAlternate:
		// 每个分支各取一个必然字面量；任一分支无法证明则放弃整组。
		var group []requiredLiteral
		for _, branch := range re.Sub {
			set := guaranteedLiterals(branch)
			if len(set) == 0 {
				return nil
			}
			best := set[0]
			for _, l := range set[1:] {
				if len(l.lit) > len(best.lit) {
					best = l
				}
			}
			group = appendUniqueLiteral(group, best)
		}
		if len(group) == 0 {
			return nil
		}
		return [][]requiredLiteral{group}
	}
	return nil
}

// fixedLiteralPrefix 从 subs[start] 起收集连续的“整个匹配就是固定字面量”的
// 子表达式，返回合并后的前缀、是否折叠、以及结束下标。中途遇到折叠标记不同
// 的子表达式时停止（合并后的折叠语义必须一致）。
func fixedLiteralPrefix(subs []*syntax.Regexp, start int) (lit string, fold bool, end int) {
	end = start
	for end < len(subs) {
		sub := subs[end]
		l, f, ok := fixedLiteral(sub)
		if !ok || l == "" {
			break
		}
		if lit != "" && f != fold {
			break
		}
		lit += l
		fold = f
		end++
	}
	return lit, fold, end
}

// fixedLiteral 判断 re 的每次匹配是否恰好等于一个字面量。
func fixedLiteral(re *syntax.Regexp) (string, bool, bool) {
	switch re.Op {
	case syntax.OpLiteral:
		if len(re.Rune) == 0 {
			return "", false, false
		}
		lit := string(re.Rune)
		fold := re.Flags&syntax.FoldCase != 0
		if fold {
			lit = foldNormalize(lit)
		}
		return lit, fold, true
	case syntax.OpCapture:
		if len(re.Sub) == 1 {
			return fixedLiteral(re.Sub[0])
		}
	case syntax.OpConcat:
		lit := ""
		fold := false
		for _, sub := range re.Sub {
			l, f, ok := fixedLiteral(sub)
			if !ok || l == "" {
				return "", false, false
			}
			if lit != "" && f != fold {
				return "", false, false
			}
			lit += l
			fold = f
		}
		return lit, fold, lit != ""
	case syntax.OpRepeat:
		if re.Min == 1 && re.Max == 1 && len(re.Sub) == 1 {
			return fixedLiteral(re.Sub[0])
		}
	}
	return "", false, false
}

// leadingLiteral 返回 re 的每个匹配都以它开头的字面量（可能为空）。
func leadingLiteral(re *syntax.Regexp) (string, bool, bool) {
	if lit, fold, ok := fixedLiteral(re); ok && lit != "" {
		return lit, fold, true
	}
	if re.Op == syntax.OpConcat {
		lit, fold, end := fixedLiteralPrefix(re.Sub, 0)
		if lit != "" && end > 0 {
			return lit, fold, true
		}
	}
	return "", false, false
}

// combineAlternatePrefix 把固定前缀与 alternation 每个分支的首字面量合并。
// 任一分支没有首字面量或折叠语义不一致时放弃（返回 false）。
func combineAlternatePrefix(prefix string, prefixFold bool, alt *syntax.Regexp) ([]requiredLiteral, bool) {
	var group []requiredLiteral
	for _, branch := range alt.Sub {
		lit, fold, ok := leadingLiteral(branch)
		if !ok || lit == "" || fold != prefixFold {
			return nil, false
		}
		group = appendUniqueLiteral(group, requiredLiteral{lit: prefix + lit, fold: prefixFold})
	}
	if len(group) == 0 {
		return nil, false
	}
	return group, true
}

// alternativeConditions 返回 re 的析取必要条件：匹配必须至少满足其中一个
// 分支，每个分支是一组合取条件（groups + 数字门）。返回 nil 表示无法证明
// 任何条件（总是放行）。
//
// 语义保证：只要 re 能匹配某文本，该文本必然满足返回列表中的至少一个分支。
// 因此无法证明的结构（字符类、可空重复等）一律返回 nil（放弃约束），
// 绝不把“多选一”降级成“某个候选必然出现”。
func alternativeConditions(re *syntax.Regexp) []prefilter {
	switch re.Op {
	case syntax.OpLiteral:
		if lit, fold, ok := fixedLiteral(re); ok && lit != "" {
			return []prefilter{{groups: [][]requiredLiteral{{{lit: lit, fold: fold}}}}}
		}
		return nil
	case syntax.OpConcat:
		// concat 必须满足每个子表达式的条件：多个析取条件之间做合取，
		// 通过分配律展开为分支的笛卡尔积。
		results := []prefilter{{}}
		for _, sub := range re.Sub {
			child := alternativeConditions(sub)
			if len(child) == 0 {
				continue
			}
			if len(results)*len(child) > maxPrefilterBranches {
				return nil
			}
			next := make([]prefilter, 0, len(results)*len(child))
			for _, a := range results {
				for _, b := range child {
					next = append(next, andCondition(a, b))
				}
			}
			results = next
		}
		if len(results) == 1 && results[0].groupsEmpty() {
			return nil
		}
		return results
	case syntax.OpCapture, syntax.OpPlus:
		if len(re.Sub) == 1 {
			return alternativeConditions(re.Sub[0])
		}
	case syntax.OpRepeat:
		// 最少重复次数 ≥1 时子表达式必然出现一次；更多重复只会增加文本。
		if re.Min >= 1 && len(re.Sub) == 1 {
			return alternativeConditions(re.Sub[0])
		}
	case syntax.OpAlternate:
		// 任一分支无法证明条件时，整个析取条件恒真，放弃约束。
		var out []prefilter
		for _, branch := range re.Sub {
			cond := alternativeConditions(branch)
			if len(cond) == 0 {
				return nil
			}
			if len(out)+len(cond) > maxPrefilterBranches {
				return nil
			}
			out = append(out, cond...)
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	return nil
}

// andCondition 合并两个合取条件（groups 取并集，数字门取更严格者）。
func andCondition(a, b prefilter) prefilter {
	out := prefilter{
		groups:      make([][]requiredLiteral, 0, len(a.groups)+len(b.groups)),
		minDigits:   a.minDigits,
		minDigitRun: a.minDigitRun,
	}
	out.groups = append(out.groups, a.groups...)
	out.groups = append(out.groups, b.groups...)
	if b.minDigits > out.minDigits {
		out.minDigits = b.minDigits
	}
	if b.minDigitRun > out.minDigitRun {
		out.minDigitRun = b.minDigitRun
	}
	return out
}

// groupsEmpty 表示该合取条件没有任何约束。
func (p prefilter) groupsEmpty() bool {
	return len(p.groups) == 0 && p.minDigits == 0 && p.minDigitRun == 0
}

// guaranteedLiterals 返回一个“每次匹配都必然包含”的单个字面量，语义是
// individually guaranteed：不做“多选一”降级。
//
// 关键约束：调用方（requiredGroups 的 alternation 分支、concat 的子表达式）
// 只能把返回值当作“必然字面量”使用。因此遇到 OpAlternate 这类只能保证
// “至少命中一个候选”的结构时必须返回 nil，绝不能挑其中一个分支的字面量——
// 否则 `(?:foo|bar)baz|qux` 对 `barbaz` 会被误判为不匹配（漏检）。
func guaranteedLiterals(re *syntax.Regexp) []requiredLiteral {
	switch re.Op {
	case syntax.OpLiteral:
		if len(re.Rune) == 0 {
			return nil
		}
		lit := string(re.Rune)
		fold := re.Flags&syntax.FoldCase != 0
		if fold {
			lit = foldNormalize(lit)
		}
		return []requiredLiteral{{lit: lit, fold: fold}}
	case syntax.OpConcat:
		// 匹配必然包含每个子表达式的内容，因此任一子表达式单独保证的字面量
		// 都是整个 concat 的必然字面量；取最长的一个。无法单独保证的子表达式
		// （alternation、字符类等）直接跳过，不能从“候选集合”里挑一个。
		var best requiredLiteral
		for _, sub := range re.Sub {
			for _, l := range guaranteedLiterals(sub) {
				if len(l.lit) > len(best.lit) {
					best = l
				}
			}
		}
		if best.lit == "" {
			return nil
		}
		return []requiredLiteral{best}
	case syntax.OpCapture, syntax.OpPlus:
		if len(re.Sub) == 1 {
			return guaranteedLiterals(re.Sub[0])
		}
	case syntax.OpRepeat:
		// 只有最少重复次数 ≥1 时，子表达式才必然出现一次。
		if re.Min >= 1 && len(re.Sub) == 1 {
			return guaranteedLiterals(re.Sub[0])
		}
	}
	// OpAlternate（多选一）、CharClass、OpQuest/OpStar 等无法保证某个单字面量
	// 必然出现，回退全量扫描。
	return nil
}

func appendUniqueLiteral(set []requiredLiteral, lit requiredLiteral) []requiredLiteral {
	for _, l := range set {
		if l == lit {
			return set
		}
	}
	return append(set, lit)
}

// requiredDigits 计算一次匹配中必然出现的 ASCII 数字个数下界。
// 用于 pii.phone/pii.credit_card/pii.cn_id 这类无字面量的规则。
func requiredDigits(re *syntax.Regexp) int {
	switch re.Op {
	case syntax.OpLiteral:
		n := 0
		for _, r := range re.Rune {
			if r >= '0' && r <= '9' {
				n++
			}
		}
		return n
	case syntax.OpCharClass:
		// 只有在整个字符类都是 ASCII 数字时，才能保证匹配出 1 个数字。
		if len(re.Rune) == 0 || len(re.Rune)%2 != 0 {
			return 0
		}
		for i := 0; i+1 < len(re.Rune); i += 2 {
			if re.Rune[i] < '0' || re.Rune[i+1] > '9' {
				return 0
			}
		}
		return 1
	case syntax.OpConcat:
		n := 0
		for _, sub := range re.Sub {
			n += requiredDigits(sub)
		}
		return n
	case syntax.OpAlternate:
		min := -1
		for _, sub := range re.Sub {
			d := requiredDigits(sub)
			if min < 0 || d < min {
				min = d
			}
		}
		if min < 0 {
			return 0
		}
		return min
	case syntax.OpCapture, syntax.OpPlus:
		if len(re.Sub) == 1 {
			return requiredDigits(re.Sub[0])
		}
	case syntax.OpRepeat:
		if re.Min >= 1 && len(re.Sub) == 1 {
			return re.Min * requiredDigits(re.Sub[0])
		}
	}
	return 0
}

// requiredDigitRun 计算一次匹配中必然出现的最长连续 ASCII 数字串长度下界。
// allDigits 表示整个匹配只由 ASCII 数字组成（相邻子表达式的数字串会合并）。
// 用于 cn_id/phone 这类总数字个数不够有区分度、但结构上必有长数字段的规则。
func requiredDigitRun(re *syntax.Regexp) (allDigits bool, maxRun int) {
	switch re.Op {
	case syntax.OpLiteral:
		all := true
		best, cur := 0, 0
		for _, r := range re.Rune {
			if r >= '0' && r <= '9' {
				cur++
				if cur > best {
					best = cur
				}
				continue
			}
			all = false
			cur = 0
		}
		return all, best
	case syntax.OpCharClass:
		if len(re.Rune) == 0 || len(re.Rune)%2 != 0 {
			return false, 0
		}
		for i := 0; i+1 < len(re.Rune); i += 2 {
			if re.Rune[i] < '0' || re.Rune[i+1] > '9' {
				return false, 0
			}
		}
		return true, 1
	case syntax.OpConcat:
		all := true
		best, cur := 0, 0
		for _, sub := range re.Sub {
			subAll, subRun := requiredDigitRun(sub)
			if subAll {
				cur += subRun
				continue
			}
			all = false
			if cur > best {
				best = cur
			}
			if subRun > best {
				best = subRun
			}
			cur = 0
		}
		if cur > best {
			best = cur
		}
		return all, best
	case syntax.OpAlternate:
		all := true
		min := -1
		for _, sub := range re.Sub {
			subAll, subRun := requiredDigitRun(sub)
			if !subAll {
				all = false
			}
			if min < 0 || subRun < min {
				min = subRun
			}
		}
		if min < 0 {
			return false, 0
		}
		return all, min
	case syntax.OpCapture, syntax.OpPlus:
		if len(re.Sub) == 1 {
			return requiredDigitRun(re.Sub[0])
		}
	case syntax.OpRepeat:
		if re.Min >= 1 && len(re.Sub) == 1 {
			subAll, subRun := requiredDigitRun(re.Sub[0])
			if subAll {
				return true, re.Min * subRun
			}
			return false, subRun
		}
	}
	return false, 0
}

// foldNormalize 把每个 rune 映射到其 Unicode 简单折叠轨道的字典序最小 rune。
// 与 regexp 的 (?i) 使用同一 SimpleFold 语义；不能用 strings.ToLower，
// 否则 U+017F（ſ）与 U+212A（K）会漏配。
func foldNormalize(s string) string {
	buf := make([]byte, 0, len(s))
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			// ASCII 快路径：字母折叠为大写，其余字节不变（与 foldRune 等价）。
			if c >= 'a' && c <= 'z' {
				c -= 'a' - 'A'
			}
			buf = append(buf, c)
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		buf = utf8.AppendRune(buf, foldRune(r))
		i += size
	}
	return string(buf)
}

// foldRune 返回 rune 所在 Unicode 简单折叠轨道的字典序最小 rune。
func foldRune(r rune) rune {
	min := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		if f < min {
			min = f
		}
	}
	return min
}

// scanScratch 缓存同一次 scrubString 调用内可复用的派生文本。
// out 被改写后必须 reset，门与文本必须来自同一版本。
type scanScratch struct {
	folded      string
	foldedReady bool
	digitsReady bool
	totalDigits int
	maxDigitRun int
}

func (sc *scanScratch) reset() { *sc = scanScratch{} }

// contains 判断文本是否包含某个必然字面量；折叠字面量使用一次惰性构建的
// 折叠副本，避免每条折叠规则都重新规范化整段文本。
func (sc *scanScratch) contains(s string, lit requiredLiteral) bool {
	if !lit.fold {
		return strings.Contains(s, lit.lit)
	}
	if !sc.foldedReady {
		sc.folded = foldNormalize(s)
		sc.foldedReady = true
	}
	return strings.Contains(sc.folded, lit.lit)
}

// scanDigits 一次遍历统计总数字个数与最长连续数字串，供所有数字门复用。
func (sc *scanScratch) scanDigits(s string) {
	if sc.digitsReady {
		return
	}
	total, run := 0, 0
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			total++
			run++
			if run > sc.maxDigitRun {
				sc.maxDigitRun = run
			}
			continue
		}
		run = 0
	}
	sc.totalDigits = total
	sc.digitsReady = true
}

// countDigits 返回文本中的 ASCII 数字总数；limit 只用于调用方语义，结果不截断。
func (sc *scanScratch) countDigits(s string, _ int) int {
	sc.scanDigits(s)
	return sc.totalDigits
}

// digitRun 返回文本中最长连续 ASCII 数字串的长度。
func (sc *scanScratch) digitRun(s string) int {
	sc.scanDigits(s)
	return sc.maxDigitRun
}

// mayMatch 判断必要条件门是否允许执行该规则的正则。
// 不变式：mayMatch 返回 false ⇒ 正则必不匹配。
func (p prefilter) mayMatch(s string, sc *scanScratch) bool {
	if p.minDigits > 0 && sc.countDigits(s, p.minDigits) < p.minDigits {
		return false
	}
	if p.minDigitRun > 0 && sc.digitRun(s) < p.minDigitRun {
		return false
	}
	for _, group := range p.groups {
		hit := false
		for _, lit := range group {
			if sc.contains(s, lit) {
				hit = true
				break
			}
		}
		if !hit {
			return false
		}
	}
	if len(p.branches) > 0 {
		for _, branch := range p.branches {
			if branch.mayMatch(s, sc) {
				return true
			}
		}
		return false
	}
	return true
}
