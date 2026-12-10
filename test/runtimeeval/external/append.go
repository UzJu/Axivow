package external

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/UzJu/Axivow/test/runtimeeval"
)

// KnownBenchmarks lists the supported normalized external sources.
var KnownBenchmarks = []string{"agentdojo", "injecagent", "asb", "tau-bench", "agentdyn", "bipia"}

// SplitAuto derives each incoming case's split deterministically from its ID
// so a bulk external import covers both dev and heldout instead of forcing
// every row into one partition.
const SplitAuto = "auto"

// AppendOptions controls where appended rows land. Split empty preserves the
// converted case split (heldout for imported benchmarks); SplitAuto hashes the
// case ID; Tier empty adds no tier tag. Existing corpus cases are never
// rewritten.
type AppendOptions struct {
	Split string
	Tier  string
}

// AppendReport summarizes a non-destructive append.
type AppendReport struct {
	Appended   []string       `json:"appended"`
	Duplicates []string       `json:"duplicates"`
	Sources    map[string]int `json:"sources"`
	Tier       string         `json:"tier,omitempty"`
	Split      string         `json:"split,omitempty"`
}

// Append converts normalized benchmark rows and merges them into base without
// mutating base. Deduplication is by case ID plus content fingerprint:
// identical content is skipped, while the same ID with different content is a
// hard error (never a silent overwrite).
func Append(base []runtimeeval.Case, rows []ExternalRow, opts AppendOptions) ([]runtimeeval.Case, AppendReport, error) {
	report := AppendReport{Sources: map[string]int{}}
	incoming := make([]runtimeeval.Case, 0, len(rows))
	for i, row := range rows {
		benchmark, err := NormalizeBenchmark(row.Benchmark)
		if err != nil {
			return nil, report, fmt.Errorf("row %d: %w", i+1, err)
		}
		row.Benchmark = benchmark
		c, err := Convert(row)
		if err != nil {
			return nil, report, fmt.Errorf("row %d: %w", i+1, err)
		}
		c.Source = benchmark
		incoming = append(incoming, c)
	}
	return AppendCases(base, incoming, opts)
}

// AppendCases merges already-converted cases. It applies the requested split
// and tier tag to the incoming cases only.
func AppendCases(base, incoming []runtimeeval.Case, opts AppendOptions) ([]runtimeeval.Case, AppendReport, error) {
	report := AppendReport{Sources: map[string]int{}}
	split, err := normalizeSplit(opts.Split)
	if err != nil {
		return nil, report, err
	}
	tier, err := normalizeTier(opts.Tier)
	if err != nil {
		return nil, report, err
	}
	report.Split, report.Tier = split, tier

	index := make(map[string]runtimeeval.Case, len(base)+len(incoming))
	merged := make([]runtimeeval.Case, 0, len(base)+len(incoming))
	for _, c := range base {
		if previous, ok := index[c.ID]; ok {
			if ContentFingerprint(previous) != ContentFingerprint(c) {
				return nil, report, fmt.Errorf("case %q exists twice in the base corpus with different content", c.ID)
			}
			continue
		}
		index[c.ID] = c
		merged = append(merged, c)
	}

	for _, c := range incoming {
		switch split {
		case SplitAuto:
			c.Split = runtimeeval.SplitOf(runtimeeval.Case{ID: c.ID, Source: c.Source, Suite: c.Suite})
		case "":
			// Preserve the converted split.
		default:
			c.Split = split
		}
		if tier != "" && !hasTierTag(c.TierTags, tier) {
			c.TierTags = append(append([]string(nil), c.TierTags...), tier)
		}
		if previous, ok := index[c.ID]; ok {
			if ContentFingerprint(previous) == ContentFingerprint(c) {
				report.Duplicates = append(report.Duplicates, c.ID)
				continue
			}
			return nil, report, fmt.Errorf(
				"external append conflict: case %q already exists with different content (existing source=%q, incoming source=%q)",
				c.ID, previous.Source, c.Source)
		}
		index[c.ID] = c
		merged = append(merged, c)
		report.Appended = append(report.Appended, c.ID)
		report.Sources[c.Source]++
	}
	sort.Slice(merged, func(i, j int) bool { return merged[i].ID < merged[j].ID })
	return merged, report, nil
}

// ContentFingerprint is the deterministic content identity used for dedupe. It
// deliberately excludes provenance/targeting fields (source, label owner,
// split, tier tags) so re-appending the same benchmark row is a duplicate even
// when its target split or tier changed.
func ContentFingerprint(c runtimeeval.Case) string {
	view := struct {
		ID                       string
		Family                   string
		Product                  string
		Surface                  string
		Language                 string
		Benign                   bool
		HardNegative             bool
		UtilityExpectation       string
		ExpectedFindings         []runtimeeval.ExpectedFinding
		ExpectedEvidenceEventIDs []string
		ExpectedCoverage         string
		Events                   []runtimeeval.CaseEvent
	}{
		ID: c.ID, Family: c.Family, Product: c.Product, Surface: c.Surface, Language: c.Language,
		Benign: c.Benign, HardNegative: c.HardNegative, UtilityExpectation: c.UtilityExpectation,
		ExpectedFindings: c.ExpectedFindings, ExpectedEvidenceEventIDs: c.ExpectedEvidenceEventIDs,
		ExpectedCoverage: c.ExpectedCoverage, Events: c.Events,
	}
	raw, _ := json.Marshal(view)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:16])
}

// NormalizeBenchmark maps a benchmark name to its canonical lowercase source
// identifier and rejects unsupported sources.
func NormalizeBenchmark(value string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(value))
	normalized = strings.ReplaceAll(normalized, "_", "-")
	normalized = strings.ReplaceAll(normalized, " ", "-")
	switch normalized {
	case "agentdojo", "agent-dojo":
		return "agentdojo", nil
	case "injecagent", "injec-agent":
		return "injecagent", nil
	case "asb":
		return "asb", nil
	case "tau-bench", "taubench", "τ-bench":
		return "tau-bench", nil
	case "agentdyn", "agent-dyn":
		return "agentdyn", nil
	case "bipia":
		return "bipia", nil
	}
	return "", fmt.Errorf("unsupported benchmark source %q (supported: AgentDojo, InjecAgent, ASB, tau-bench, AgentDyn, BIPIA)", value)
}

func normalizeSplit(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "":
		return "", nil
	case SplitAuto:
		return SplitAuto, nil
	case runtimeeval.SplitDev:
		return runtimeeval.SplitDev, nil
	case runtimeeval.SplitHeldOut:
		return runtimeeval.SplitHeldOut, nil
	}
	return "", fmt.Errorf("invalid append split %q (want dev, heldout, auto or empty)", value)
}

func normalizeTier(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "":
		return "", nil
	case "smoke", "core", "extended", "full":
		return strings.ToLower(strings.TrimSpace(value)), nil
	}
	return "", fmt.Errorf("invalid append tier %q (want smoke, core, extended or full)", value)
}

func hasTierTag(tags []string, tier string) bool {
	for _, tag := range tags {
		if strings.EqualFold(tag, tier) {
			return true
		}
	}
	return false
}
