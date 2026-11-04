package detection

import (
	"regexp"
	"strings"
)

var detectionScrubRules = []struct {
	re   *regexp.Regexp
	repl string
}{
	{regexp.MustCompile(`(?i)(password|passwd|token|secret|api[_-]?key|authorization)\s*[:=]\s*[^\s,;"']+`), `$1=[redacted]`},
	{regexp.MustCompile(`AKIA[0-9A-Z]{16}`), `[redacted-aws-key]`},
	{regexp.MustCompile(`sk-[A-Za-z0-9_-]{16,}`), `[redacted-api-key]`},
	{regexp.MustCompile(`ghp_[A-Za-z0-9]{20,}`), `[redacted-github-token]`},
	{regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?-----END [A-Z ]*PRIVATE KEY-----`), `[redacted-private-key]`},
	{regexp.MustCompile(`://[^/\s:@]+:[^/\s@]+@`), `://[redacted]@`},
}

func scrubText(value string, limit int) string {
	value = strings.TrimSpace(value)
	for _, rule := range detectionScrubRules {
		value = rule.re.ReplaceAllString(value, rule.repl)
	}
	if limit > 0 {
		runes := []rune(value)
		if len(runes) > limit {
			value = string(runes[:limit]) + "…"
		}
	}
	return value
}
