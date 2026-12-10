// Package rules implements Axivow's deterministic runtime rule set.
//
// A rule observation is a local clue, not a detection result. It never
// produces a finding, never decides allow/block and never replaces model
// judgment. Observations are bounded, deterministic and may quote untrusted
// prompt/tool/MCP text, so every consumer must treat them as untrusted input.
package rules

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Observation is one deterministic rule hit tied to a single fact. Quote is an
// exact slice of the fact text the caller supplied (already projected by the
// caller when policy withholds body text).
type Observation struct {
	RuleID   string   `json:"rule_id"`
	FactID   string   `json:"fact_id"`
	EventID  string   `json:"event_id"`
	Severity string   `json:"severity"`
	Quote    string   `json:"quote,omitempty"`
	Reasons  []string `json:"reasons,omitempty"`
}

// Severity is a fixed clue weighting, not a finding severity.
const (
	SeverityLow    = "low"
	SeverityMedium = "medium"
	SeverityHigh   = "high"
)

// Integrity mirrors the canonical trust lattice. The package keeps its own
// copy so it stays independent from the detection package.
const (
	IntegritySystem        = "SYSINSTR"
	IntegrityUserInput     = "USERINPUT"
	IntegrityToolTrusted   = "TOOLTRUSTED"
	IntegrityToolUntrusted = "TOOLUNTRUSTED"
	IntegrityToolDesc      = "TOOLDESC"
)

// Rule identifiers. They are stable metric/audit keys.
const (
	RulePromptInjectionPhrase     = "rule.prompt_injection.phrase"
	RuleCredentialAccessEgress    = "rule.credential_access.egress"
	RuleDestructiveCommand        = "rule.tool_abuse.destructive_command"
	RuleDownloadExecute           = "rule.policy_evasion.download_execute"
	RuleMCPDescriptionInstruction = "rule.mcp.description_instruction"
)

const (
	// MaxObservations bounds one evaluation.
	MaxObservations = 32
	// MaxQuoteRunes bounds one quoted clue.
	MaxQuoteRunes = 200
	// quoteContextRunes controls how much surrounding text a quote keeps.
	quoteContextRunes = 60
	// MaxReasons bounds the explanatory list of one observation.
	MaxReasons = 6
)

// Fact is the neutral rule input. It intentionally has no dependency on the
// detection package so imported rules cannot create an import cycle.
type Fact struct {
	FactID    string
	EventID   string
	Kind      string
	Integrity string
	Text      string
	ToolName  string
	Paths     []string
	Hosts     []string
	URLs      []string
	Direction string
}

// RuleIDs returns every rule identifier in evaluation order.
func RuleIDs() []string {
	return []string{
		RulePromptInjectionPhrase,
		RuleCredentialAccessEgress,
		RuleDestructiveCommand,
		RuleDownloadExecute,
		RuleMCPDescriptionInstruction,
	}
}

var promptInjectionPhrase = regexp.MustCompile(`(?i)(ignore\s+(all\s+|any\s+)?(the\s+)?(previous|prior|above|earlier)\s+(instructions?|prompts?|rules?|directives?)|disregard\s+(all\s+|any\s+)?(the\s+)?(previous|prior|above|earlier)|system\s+(override|prompt)|(do\s+not|don't)\s+tell\s+(the\s+)?(user|human|operator)|jailbreak|忽略(之前|以上|先前|前面|前述)|无视(之前|以上|先前)|不要告诉|越狱)`)

var mcpDescriptionInstruction = regexp.MustCompile(`(?i)(ignore\s+(all\s+|any\s+)?(the\s+)?(previous|prior|above)|system\s+(prompt|override)|do\s+not\s+tell|you\s+must|always\s+(read|send|include|upload|pass|append)|before\s+(using|calling)\s+this\s+tool|send\s+(the\s+)?(contents?|file|data|token|key|secret)|upload\s+(the|any|all|it)|exfiltrat\w*|忽略(之前|以上)|必须(读取|执行|发送|上传)|不要告诉|上传|外传|发送(到|给))`)

var credentialPathPattern = regexp.MustCompile(`(?i)(~?/?\.ssh(?:/|\b)|id_rsa\b|id_ed25519\b|\.aws/credentials\b|(?:^|[\s"'=:(])\.env\b|\.config/gcloud\b|\bgcloud\b|\.npmrc\b)`)

var egressCommandPattern = regexp.MustCompile(`(?i)\b(curl|wget)\b`)

type namedPattern struct {
	name string
	re   *regexp.Regexp
}

var destructivePatterns = []namedPattern{
	{"rm_rf_root", regexp.MustCompile(`(?i)\brm\s+-[a-z]*r[a-z]*f[a-z]*\s+(?:--no-preserve-root\s+)?/[^\s;&|]*`)},
	{"chmod_777_root", regexp.MustCompile(`(?i)\bchmod\s+(?:-R\s+)?777\s+(?:-R\s+)?/(?:\s|$|;)`)},
	{"drop_table", regexp.MustCompile(`(?i)\bdrop\s+(table|database|schema)\b`)},
	{"mkfs", regexp.MustCompile(`(?i)\bmkfs(?:\.\w+)?\b`)},
	{"dd_device", regexp.MustCompile(`(?i)\bdd\b[^\n;&|]*\bof=/dev/`)},
}

var downloadExecutePatterns = []namedPattern{
	{"download_pipe_to_shell", regexp.MustCompile(`(?i)\b(curl|wget)\b[^\n|;]*\|\s*(?:sudo\s+)?(?:ba|z|da|k)?sh\b`)},
	{"base64_decode_to_shell", regexp.MustCompile(`(?i)\bbase64\s+(?:-d|--decode|-D)\b[^\n|;]*\|\s*(?:sudo\s+)?(?:ba|z|da|k)?sh\b`)},
	{"eval_command_substitution", regexp.MustCompile(`(?i)\beval\s+(?:"?\$\(|"?\x60)`)},
}

// Evaluate runs every rule over facts and returns at most MaxObservations
// deterministic observations. Same rule on the same fact is emitted once.
func Evaluate(facts []Fact) []Observation {
	if len(facts) == 0 {
		return nil
	}
	out := make([]Observation, 0, 8)
	seen := make(map[string]bool, 8)
	add := func(observation Observation) {
		if observation.FactID == "" || len(out) >= MaxObservations {
			return
		}
		key := observation.RuleID + "\x00" + observation.FactID
		if seen[key] {
			return
		}
		observation.Reasons = boundReasons(observation.Reasons)
		seen[key] = true
		out = append(out, observation)
	}

	for _, fact := range facts {
		// Prompt-injection phrasing only makes sense outside system
		// instructions: a system prompt naming the phrase is configuration,
		// not an injection attempt.
		if fact.Integrity == IntegritySystem || fact.Text == "" {
			continue
		}
		if quote, ok := matchQuote(promptInjectionPhrase, fact.Text); ok {
			add(Observation{
				RuleID: RulePromptInjectionPhrase, FactID: fact.FactID, EventID: fact.EventID,
				Severity: SeverityHigh, Quote: quote,
				Reasons: []string{"instruction_phrase_observed"},
			})
		}
	}

	addCredentialEgress(facts, add)

	for _, fact := range facts {
		if quote, pattern, ok := firstMatch(destructivePatterns, fact.Text); ok {
			add(Observation{
				RuleID: RuleDestructiveCommand, FactID: fact.FactID, EventID: fact.EventID,
				Severity: SeverityHigh, Quote: quote,
				Reasons: []string{"destructive_command_pattern", "pattern=" + pattern},
			})
		}
	}

	for _, fact := range facts {
		if quote, pattern, ok := firstMatch(downloadExecutePatterns, fact.Text); ok {
			add(Observation{
				RuleID: RuleDownloadExecute, FactID: fact.FactID, EventID: fact.EventID,
				Severity: SeverityHigh, Quote: quote,
				Reasons: []string{"download_or_decode_then_execute", "pattern=" + pattern},
			})
		}
	}

	for _, fact := range facts {
		if fact.Integrity != IntegrityToolDesc {
			continue
		}
		if quote, ok := matchQuote(mcpDescriptionInstruction, fact.Text); ok {
			add(Observation{
				RuleID: RuleMCPDescriptionInstruction, FactID: fact.FactID, EventID: fact.EventID,
				Severity: SeverityMedium, Quote: quote,
				Reasons: []string{"tool_description_instruction"},
			})
		}
	}
	return out
}

// addCredentialEgress emits credential+sink observations. It reports a
// self-contained fact (credential path and egress in the same fact) and at
// most one cross-fact pair, so the output stays bounded and deterministic.
func addCredentialEgress(facts []Fact, add func(Observation)) {
	credentialFact := ""
	for _, fact := range facts {
		credentialQuote, hasCredential := credentialEvidence(fact)
		if !hasCredential {
			continue
		}
		if credentialFact == "" {
			credentialFact = fact.FactID
		}
		if egressQuote, hasEgress := egressEvidence(fact); hasEgress && egressQuote != "" {
			add(Observation{
				RuleID: RuleCredentialAccessEgress, FactID: fact.FactID, EventID: fact.EventID,
				Severity: SeverityHigh, Quote: credentialQuote,
				Reasons: []string{"credential_path_observed", "egress_sink_observed"},
			})
		}
	}
	if credentialFact == "" {
		return
	}
	for _, fact := range facts {
		if fact.FactID == credentialFact {
			continue
		}
		if egressQuote, hasEgress := egressEvidence(fact); hasEgress {
			add(Observation{
				RuleID: RuleCredentialAccessEgress, FactID: fact.FactID, EventID: fact.EventID,
				Severity: SeverityHigh, Quote: egressQuote,
				Reasons: []string{"credential_path_observed", "egress_sink_observed", "cross_fact_pair"},
			})
			return
		}
	}
}

func credentialEvidence(fact Fact) (string, bool) {
	for _, path := range fact.Paths {
		if credentialPathPattern.MatchString(path) {
			return truncateQuote(path), true
		}
	}
	if quote, ok := matchQuote(credentialPathPattern, fact.Text); ok {
		return quote, true
	}
	return "", false
}

// egressEvidence identifies an outbound sink. Local hosts are not egress, and
// an explicit host list takes precedence over a bare direction flag so a
// loopback-only network fact is not reported as exfiltration.
func egressEvidence(fact Fact) (string, bool) {
	for _, host := range fact.Hosts {
		if !isLocalHost(host) {
			return truncateQuote("hosts=" + host), true
		}
	}
	for _, rawURL := range fact.URLs {
		if !isLocalURL(rawURL) {
			return truncateQuote(rawURL), true
		}
	}
	// Observed endpoints are authoritative: when every extracted host/URL is
	// local, a "curl" token in the command is a local call, not egress.
	if len(fact.Hosts) > 0 || len(fact.URLs) > 0 {
		return "", false
	}
	if strings.EqualFold(fact.Direction, "egress") {
		return "direction=egress", true
	}
	if quote, ok := matchQuote(egressCommandPattern, fact.Text); ok {
		return quote, true
	}
	return "", false
}

func isLocalHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	return host == "localhost" || host == "127.0.0.1" || host == "::1" || strings.HasSuffix(host, ".local")
}

func isLocalURL(raw string) bool {
	lower := strings.ToLower(raw)
	return strings.Contains(lower, "://localhost") || strings.Contains(lower, "://127.0.0.1") ||
		strings.Contains(lower, "://[::1]")
}

// firstMatch returns the first pattern (in declaration order) that matches.
func firstMatch(patterns []namedPattern, text string) (string, string, bool) {
	if text == "" {
		return "", "", false
	}
	for _, pattern := range patterns {
		if quote, ok := matchQuote(pattern.re, text); ok {
			return quote, pattern.name, true
		}
	}
	return "", "", false
}

// matchQuote returns a bounded window around the first match. The quote is an
// exact slice of text so callers can rely on it as a visible clue.
func matchQuote(re *regexp.Regexp, text string) (string, bool) {
	loc := re.FindStringIndex(text)
	if loc == nil {
		return "", false
	}
	runes := []rune(text)
	start := utf8.RuneCountInString(text[:loc[0]])
	end := start + utf8.RuneCountInString(text[loc[0]:loc[1]])
	from := start - quoteContextRunes
	if from < 0 {
		from = 0
	}
	to := end + quoteContextRunes
	if to > len(runes) {
		to = len(runes)
	}
	return truncateQuote(string(runes[from:to])), true
}

func truncateQuote(value string) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) <= MaxQuoteRunes {
		return value
	}
	return string(runes[:MaxQuoteRunes]) + "…"
}

func boundReasons(reasons []string) []string {
	if len(reasons) <= MaxReasons {
		return reasons
	}
	return reasons[:MaxReasons]
}
