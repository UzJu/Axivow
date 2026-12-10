// Package inspect compiles and evaluates gateway detection rules.
package inspect

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/protocol"
)

type Rule struct {
	ID          string `yaml:"id"`
	Detector    string `yaml:"detector"`
	Direction   string `yaml:"direction"` // request | response
	Action      string `yaml:"action"`    // allow | alert | redact | block
	Mode        string `yaml:"mode"`      // "" | observe | block
	Replacement string `yaml:"replacement"`
	Streaming   string `yaml:"streaming"`
}

type Hit struct {
	RuleID   string
	Detector string
	Start    int
	End      int
}

type Finding struct {
	RuleID          string
	Detector        string
	FieldPath       string
	Start           int
	End             int
	EffectiveAction string
	MaskedEvidence  string
}

type Decision struct {
	Action     string
	Findings   []Finding
	Redactions map[string]string
}

type compiledRule struct {
	rule         Rule
	re           *regexp.Regexp
	validator    string
	required     string // 每次匹配都必然包含的字面量；空表示不做预过滤
	requiredFold bool   // required 是否按 (?i) 大小写不敏感比较
	requiredNorm string // requiredFold 时 required 的折叠归一化形式
	maxLen       int    // 单次匹配最大字节长度上界，供流式 holdback 使用
}

type Compiled struct {
	rules       []compiledRule
	byID        map[string]compiledRule
	byDirection map[string][]compiledRule
}

func Compile(detectors []dlp.Detector, rules []Rule) (*Compiled, error) {
	if err := dlp.ValidateDetectors(detectors); err != nil {
		return nil, err
	}
	byCategory := make(map[string]dlp.Detector, len(detectors))
	for _, d := range detectors {
		byCategory[d.Category] = d
	}
	seen := map[string]bool{}
	c := &Compiled{}
	for _, r := range rules {
		if r.ID == "" {
			return nil, fmt.Errorf("rule.id 不能为空")
		}
		if seen[r.ID] {
			return nil, fmt.Errorf("rule.id 重复: %s", r.ID)
		}
		seen[r.ID] = true
		d, ok := byCategory[r.Detector]
		if !ok {
			return nil, fmt.Errorf("规则 %s 引用未知 detector %s", r.ID, r.Detector)
		}
		if !d.Enabled {
			return nil, fmt.Errorf("规则 %s 引用的 detector %s 未启用", r.ID, r.Detector)
		}
		re, err := regexp.Compile(d.Pattern)
		if err != nil {
			return nil, fmt.Errorf("规则 %s 正则非法: %w", r.ID, err)
		}
		switch r.Action {
		case "allow", "alert", "redact", "block":
		default:
			return nil, fmt.Errorf("规则 %s 的 action %q 无效", r.ID, r.Action)
		}
		if r.Mode != "" && r.Mode != "observe" && r.Mode != "block" {
			return nil, fmt.Errorf("规则 %s 的 mode %q 无效", r.ID, r.Mode)
		}
		lit, hasRequired, maxLen := analyzePattern(d.Pattern)
		cr := compiledRule{rule: r, re: re, validator: d.Validator, maxLen: maxLen}
		if hasRequired {
			cr.required = lit.lit
			cr.requiredFold = lit.fold
			if lit.fold {
				cr.requiredNorm = foldNormalize(lit.lit)
			}
		}
		c.rules = append(c.rules, cr)
	}
	c.byID = make(map[string]compiledRule, len(c.rules))
	c.byDirection = make(map[string][]compiledRule, 2)
	for _, cr := range c.rules {
		c.byID[cr.rule.ID] = cr
		dir := cr.rule.Direction
		if dir == "" {
			dir = "request"
		}
		c.byDirection[dir] = append(c.byDirection[dir], cr)
	}
	return c, nil
}

func (c *Compiled) Scan(field protocol.TextField, direction string) []Hit {
	return c.scan(field, direction, true)
}

// scan 是 Scan 的实现；prefilter 参数供测试对比开启/关闭预过滤时的命中集合，
// 生产路径始终开启。
func (c *Compiled) scan(field protocol.TextField, direction string, prefilter bool) []Hit {
	if c == nil {
		return nil
	}
	var hits []Hit
	var folded string
	foldedReady := false
	rules := c.rulesFor(direction)
	for i := range rules {
		cr := &rules[i]
		if prefilter && !literalMayMatch(cr, field.Value, &folded, &foldedReady) {
			continue
		}
		for _, loc := range cr.re.FindAllStringIndex(field.Value, -1) {
			if !validValue(cr.validator, field.Value[loc[0]:loc[1]]) {
				continue
			}
			hits = append(hits, Hit{RuleID: cr.rule.ID, Detector: cr.rule.Detector, Start: loc[0], End: loc[1]})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Start == hits[j].Start {
			return hits[i].End < hits[j].End
		}
		return hits[i].Start < hits[j].Start
	})
	return hits
}

// rulesFor 返回指定方向的规则；空方向沿用 Scan 的语义，表示全部规则。
func (c *Compiled) rulesFor(direction string) []compiledRule {
	if direction == "" {
		return c.rules
	}
	return c.byDirection[direction]
}

// MaxLen returns an upper bound for streaming holdback, computed from the
// regex structure. 无界量词与超过 maxHoldbackLen 的有限模式按 maxHoldbackLen
// 计（见 prefilter.go）。
func (c *Compiled) MaxLen() int {
	if c == nil {
		return 0
	}
	max := 0
	for i := range c.rules {
		if c.rules[i].maxLen > max {
			max = c.rules[i].maxLen
		}
	}
	return max
}

// HasRedaction reports whether the given direction has any rule that may
// modify the payload: action is redact or block and mode is not observe.
// 空方向表示全部规则（与 Scan 一致）；nil Compiled 返回 false。
func (c *Compiled) HasRedaction(direction string) bool {
	if c == nil {
		return false
	}
	for _, cr := range c.rulesFor(direction) {
		if cr.rule.Mode == "observe" {
			continue
		}
		if cr.rule.Action == "redact" || cr.rule.Action == "block" {
			return true
		}
	}
	return false
}

// HasBlock reports whether the given direction has any rule that can actually
// block the payload: action is block and mode is not observe. Observe-mode
// block rules only report would_block and never reject traffic. 空方向表示全部
// 规则（与 Scan 一致）；nil Compiled 返回 false。
func (c *Compiled) HasBlock(direction string) bool {
	if c == nil {
		return false
	}
	for _, cr := range c.rulesFor(direction) {
		if cr.rule.Action == "block" && cr.rule.Mode != "observe" {
			return true
		}
	}
	return false
}

// HasResponseRules reports whether the given direction has any rule at all,
// regardless of action or mode (alert/observe/redact/block 均计入)。
// 空方向表示任意方向；nil Compiled 返回 false。
func (c *Compiled) HasResponseRules(direction string) bool {
	if c == nil {
		return false
	}
	return len(c.rulesFor(direction)) > 0
}

// ScanText scans a plain string, used by the streaming detector.
func (c *Compiled) ScanText(text, direction string) []Hit {
	return c.Scan(protocol.TextField{Value: text}, direction)
}

// effectiveAction maps a rule's configured action to what the data plane may
// actually do with a hit. A rule in observe mode (or any rule while the global
// policy mode is observe) never blocks or modifies the payload: it only reports
// would_block/would_redact. HasBlock, HasRedaction, Redact and the response
// side apply the same rule-level condition.
func effectiveAction(rule Rule, policyMode string) string {
	eff := rule.Action
	if rule.Mode == "observe" || policyMode == "observe" {
		switch eff {
		case "block":
			eff = "would_block"
		case "redact":
			eff = "would_redact"
		}
	}
	return eff
}

// activeHits keeps only hits from rules that may modify the payload:
// non-observe mode with action redact or block.
func activeHits(hits []Hit, byID map[string]compiledRule) []Hit {
	active := make([]Hit, 0, len(hits))
	for _, h := range hits {
		cr, ok := byID[h.RuleID]
		if !ok || cr.rule.Mode == "observe" {
			continue
		}
		if cr.rule.Action != "redact" && cr.rule.Action != "block" {
			continue
		}
		active = append(active, h)
	}
	return active
}

// Redact replaces the given hits in value with each rule's replacement.
func (c *Compiled) Redact(value string, hits []Hit) string {
	if c == nil || len(hits) == 0 {
		return value
	}
	// Observe/alert rules must never modify the payload; only redact/block do.
	return redactString(value, activeHits(hits, c.byID), c.byID)
}

func (c *Compiled) Evaluate(fields []protocol.TextField, policyMode string) Decision {
	byID := c.byID
	d := Decision{Action: "allow", Redactions: map[string]string{}}
	for _, f := range fields {
		hits := c.Scan(f, "request")
		if len(hits) == 0 {
			continue
		}
		for _, h := range hits {
			cr := byID[h.RuleID]
			eff := effectiveAction(cr.rule, policyMode)
			d.Findings = append(d.Findings, Finding{
				RuleID:          h.RuleID,
				Detector:        h.Detector,
				FieldPath:       f.Path,
				Start:           h.Start,
				End:             h.End,
				EffectiveAction: eff,
				MaskedEvidence:  mask(f.Value[h.Start:h.End]),
			})
		}
		if policyMode != "observe" {
			switch c.redactAction(hits) {
			case "block":
				d.Action = "block"
				return d
			case "redact":
				d.Action = "redact"
				d.Redactions[f.Path] = redactString(f.Value, activeHits(hits, byID), byID)
			case "alert":
				if d.Action == "allow" {
					d.Action = "alert"
				}
			}
		}
	}
	return d
}

// redactAction returns the strongest action any hit may actually execute.
// Observe-mode rules are skipped: they never block or redact traffic.
func (c *Compiled) redactAction(hits []Hit) string {
	action := ""
	rank := map[string]int{"": 0, "alert": 1, "redact": 2, "block": 3}
	for _, h := range hits {
		cr, ok := c.byID[h.RuleID]
		if !ok || cr.rule.Mode == "observe" {
			continue
		}
		if rank[cr.rule.Action] > rank[action] {
			action = cr.rule.Action
		}
	}
	return action
}

func redactString(value string, hits []Hit, byID map[string]compiledRule) string {
	if len(hits) == 0 {
		return value
	}
	var b strings.Builder
	last := 0
	for _, h := range hits {
		if h.Start < last {
			continue
		}
		b.WriteString(value[last:h.Start])
		rep := byID[h.RuleID].rule.Replacement
		if rep == "" {
			rep = "[[" + strings.ToUpper(strings.ReplaceAll(byID[h.RuleID].rule.Detector, ".", "_")) + "]]"
		}
		b.WriteString(rep)
		last = h.End
	}
	b.WriteString(value[last:])
	return b.String()
}

func validValue(validator, value string) bool {
	switch validator {
	case "luhn":
		return luhn(value)
	case "phone_digits":
		if len(value) < 7 || len(value) > 15 {
			return false
		}
		for _, r := range value {
			if r < '0' || r > '9' {
				return false
			}
		}
		return true
	default:
		return true
	}
}

func luhn(s string) bool {
	var digits []int
	for _, r := range s {
		if r < '0' || r > '9' {
			continue
		}
		digits = append(digits, int(r-'0'))
	}
	if len(digits) < 12 {
		return false
	}
	sum := 0
	double := false
	for i := len(digits) - 1; i >= 0; i-- {
		d := digits[i]
		if double {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return sum%10 == 0
}

func mask(v string) string {
	if len(v) >= 8 {
		return v[:3] + "****" + v[len(v)-4:]
	}
	return "***"
}
