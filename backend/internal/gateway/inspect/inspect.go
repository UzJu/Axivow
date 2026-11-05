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
	rule      Rule
	re        *regexp.Regexp
	validator string
	prefix    string
}

type Compiled struct {
	rules []compiledRule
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
		prefix, _ := re.LiteralPrefix()
		c.rules = append(c.rules, compiledRule{rule: r, re: re, validator: d.Validator, prefix: prefix})
	}
	return c, nil
}

func (c *Compiled) Scan(field protocol.TextField, direction string) []Hit {
	var hits []Hit
	for _, cr := range c.rules {
		dir := cr.rule.Direction
		if dir == "" {
			dir = "request"
		}
		if direction != "" && dir != direction {
			continue
		}
		if cr.prefix != "" && !strings.Contains(field.Value, cr.prefix) {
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

// MaxLen returns an upper bound for streaming holdback. It overestimates for
// quantified patterns, which is safe (larger holdback).
func (c *Compiled) MaxLen() int {
	max := 0
	for _, cr := range c.rules {
		if n := len(cr.re.String()); n > max {
			max = n
		}
	}
	return max
}

// ScanText scans a plain string, used by the streaming detector.
func (c *Compiled) ScanText(text, direction string) []Hit {
	return c.Scan(protocol.TextField{Value: text}, direction)
}

// Redact replaces the given hits in value with each rule's replacement.
func (c *Compiled) Redact(value string, hits []Hit) string {
	byID := make(map[string]compiledRule, len(c.rules))
	for _, cr := range c.rules {
		byID[cr.rule.ID] = cr
	}
	// Observe/alert rules must never modify the payload; only redact/block do.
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
	return redactString(value, active, byID)
}

func (c *Compiled) Evaluate(fields []protocol.TextField, policyMode string) Decision {
	byID := make(map[string]compiledRule, len(c.rules))
	for _, cr := range c.rules {
		byID[cr.rule.ID] = cr
	}
	d := Decision{Action: "allow", Redactions: map[string]string{}}
	for _, f := range fields {
		hits := c.Scan(f, "request")
		if len(hits) == 0 {
			continue
		}
		for _, h := range hits {
			cr := byID[h.RuleID]
			eff := cr.rule.Action
			if policyMode == "observe" {
				switch eff {
				case "block":
					eff = "would_block"
				case "redact":
					eff = "would_redact"
				}
			}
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
			switch redactAction(c, hits) {
			case "block":
				d.Action = "block"
				return d
			case "redact":
				d.Action = "redact"
				d.Redactions[f.Path] = redactString(f.Value, hits, byID)
			case "alert":
				if d.Action == "allow" {
					d.Action = "alert"
				}
			}
		}
	}
	return d
}

func redactAction(c *Compiled, hits []Hit) string {
	action := ""
	rank := map[string]int{"": 0, "alert": 1, "redact": 2, "block": 3}
	for _, h := range hits {
		for _, cr := range c.rules {
			if cr.rule.ID != h.RuleID {
				continue
			}
			if rank[cr.rule.Action] > rank[action] {
				action = cr.rule.Action
			}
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
