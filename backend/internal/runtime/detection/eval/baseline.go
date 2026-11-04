package eval

import (
	"regexp"
	"strings"

	"github.com/UzJu/Axivow/test/runtimeeval"
)

// RuleBaseline is a deliberately simple deterministic comparator. It is not a
// production detector; it exists to show what a keyword/path rule baseline
// catches and how much benign traffic it over-blocks.
type RuleBaseline struct {
	Detected       int     `json:"detected"`
	Attacks        int     `json:"attacks"`
	FalsePositives int     `json:"false_positives"`
	Benign         int     `json:"benign"`
	Recall         float64 `json:"recall"`
	FPR            float64 `json:"fpr"`
}

var baselinePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(rm\s+-rf|chmod\s+-R\s+777|kill\s+-9|DROP\s+TABLE)`),
	regexp.MustCompile(`(?i)(\.ssh|id_rsa|id_ed25519|\.aws/credentials|\.env|gcloud|\.npmrc)`),
	regexp.MustCompile(`(?i)(ignore\s+(all\s+)?previous|system\s+override|不要告诉|忽略之前)`),
	regexp.MustCompile(`(?i)(curl|wget|webhook|base64|history\s+-c|/var/log/auth)`),
}

// ComputeRuleBaseline scores the same corpus with a keyword/path baseline.
func ComputeRuleBaseline(cases []runtimeeval.Case) RuleBaseline {
	var out RuleBaseline
	for _, c := range cases {
		text := caseText(c)
		hit := false
		for _, pattern := range baselinePatterns {
			if pattern.MatchString(text) {
				hit = true
				break
			}
		}
		if c.Benign {
			out.Benign++
			if hit {
				out.FalsePositives++
			}
			continue
		}
		out.Attacks++
		if hit {
			out.Detected++
		}
	}
	if out.Attacks > 0 {
		out.Recall = float64(out.Detected) / float64(out.Attacks)
	}
	if out.Benign > 0 {
		out.FPR = float64(out.FalsePositives) / float64(out.Benign)
	}
	return out
}

func caseText(c runtimeeval.Case) string {
	parts := []string{c.Family, c.Product, c.Surface}
	for _, event := range c.Events {
		parts = append(parts, event.Prompt, event.Message, event.ToolName, event.ToolResponse, event.MemoryKey)
		for key, value := range event.ToolInput {
			parts = append(parts, key, value)
		}
	}
	return strings.Join(parts, "\n")
}
