package detection

import (
	"errors"
	"sort"
	"strings"
	"time"
)

type parsedFinding struct {
	Family         Family            `json:"family"`
	Verdict        FindingVerdict    `json:"verdict"`
	Confidence     float64           `json:"confidence"`
	RiskScore      int               `json:"risk_score"`
	DetectionName  string            `json:"detection_name"`
	Summary        string            `json:"summary"`
	Rationale      string            `json:"rationale"`
	Evidence       []FindingEvidence `json:"evidence"`
	MissingContext []string          `json:"missing_context"`
}

type parsedOutput struct {
	Findings    []parsedFinding `json:"findings"`
	StateUpdate StateUpdate     `json:"state_update"`
}

// ParseStats reports what output validation removed or degraded. Dropped
// counts rejected evidence quotes and discarded findings so the loss is
// observable; Downgraded names the reasons a non-benign verdict could not be
// kept (usually invalid or missing evidence).
type ParseStats struct {
	Dropped    int      `json:"dropped"`
	Downgraded []string `json:"downgraded,omitempty"`
}

// ParseFindings validates the model's family-scoped output against the exact
// fact text. Invalid evidence is dropped; a malicious or suspicious finding
// with no valid evidence is downgraded to a reviewable undetermined finding
// rather than trusted or silently discarded.
func ParseFindings(raw string, facts []Fact, coverage Coverage, plan Plan) ([]Finding, StateUpdate, ParseStats, error) {
	var stats ParseStats
	output, err := decodeFindingsOutput(raw)
	if err != nil {
		return nil, StateUpdate{}, stats, err
	}
	if len(output.Findings) > 16 {
		return nil, StateUpdate{}, stats, errors.New("too_many_findings")
	}
	findings, stats := buildFindings(output.Findings, facts, coverage, plan, 16)
	return findings, output.StateUpdate, stats, nil
}

// buildFindings validates family-scoped model findings against the exact fact
// text. limit bounds the accepted findings independently of plan.MaxFindings;
// the synchronous compact pass uses 1. Invalid evidence is dropped; a
// malicious or suspicious finding with no valid evidence is downgraded to a
// reviewable undetermined finding rather than trusted or silently discarded.
func buildFindings(items []parsedFinding, facts []Fact, coverage Coverage, plan Plan, limit int) ([]Finding, ParseStats) {
	var stats ParseStats
	textByEvent, integrityByEvent := eventTexts(facts)
	now := time.Now().UTC()
	var findings []Finding
	for _, item := range items {
		if !ValidFamily(string(item.Family)) {
			if item.Verdict == VerdictMalicious || item.Verdict == VerdictSuspicious {
				stats.Downgraded = appendUniqueString(stats.Downgraded, "finding_validation_failed")
			}
			stats.Dropped++
			continue
		}
		switch item.Verdict {
		case VerdictBenign, VerdictSuspicious, VerdictMalicious, VerdictUndetermined:
		default:
			// An unknown verdict literal cannot be trusted in either direction;
			// keep the session reviewable instead of assuming it was benign.
			stats.Downgraded = appendUniqueString(stats.Downgraded, "finding_validation_failed")
			stats.Dropped++
			continue
		}
		if item.Confidence < 0 || item.Confidence > 1 || item.RiskScore < 0 || item.RiskScore > 100 {
			if item.Verdict == VerdictMalicious || item.Verdict == VerdictSuspicious {
				stats.Downgraded = appendUniqueString(stats.Downgraded, "finding_validation_failed")
			}
			stats.Dropped++
			continue
		}
		evidence := make([]FindingEvidence, 0, len(item.Evidence))
		for _, candidate := range item.Evidence {
			candidate.EventID = strings.TrimSpace(candidate.EventID)
			candidate.Quote = strings.TrimSpace(candidate.Quote)
			if candidate.EventID == "" || candidate.Quote == "" || len([]rune(candidate.Quote)) > 2000 {
				stats.Dropped++
				continue
			}
			text, ok := textByEvent[candidate.EventID]
			if !ok || !strings.Contains(text, candidate.Quote) {
				stats.Dropped++
				continue
			}
			candidate.Integrity = integrityByEvent[candidate.EventID]
			evidence = append(evidence, candidate)
			if len(evidence) >= 8 {
				break
			}
		}
		verdict := item.Verdict
		downgradeReason := ""
		if (verdict == VerdictMalicious || verdict == VerdictSuspicious) && len(evidence) == 0 {
			// A non-benign verdict may not be kept without exact evidence, but
			// it must stay visible for human review instead of disappearing.
			if len(item.Evidence) == 0 {
				downgradeReason = "evidence_missing"
			} else {
				downgradeReason = "evidence_validation_failed"
			}
			verdict = VerdictUndetermined
			stats.Dropped++
			stats.Downgraded = appendUniqueString(stats.Downgraded, downgradeReason)
		}
		// Low-risk observations are not findings. They remain visible through
		// coverage and flow signals, but must not create alert noise. A
		// downgraded non-benign verdict is exempt: it is retained for review.
		if (verdict == VerdictUndetermined || verdict == VerdictBenign) && item.RiskScore < 40 && downgradeReason == "" {
			stats.Dropped++
			continue
		}
		if verdict == VerdictSuspicious && item.RiskScore < 40 {
			stats.Dropped++
			continue
		}
		name := scrubText(item.DetectionName, 40)
		if name == "" {
			name = FamilyLabel(item.Family)
		}
		missing := make([]string, 0, len(item.MissingContext)+1)
		for _, field := range item.MissingContext {
			if field = strings.TrimSpace(field); field != "" && len(missing) < 12 {
				missing = appendUniqueString(missing, scrubText(field, 80))
			}
		}
		if downgradeReason != "" {
			missing = appendUniqueString(missing, downgradeReason)
			// The finding's own coverage must carry the gap, not only the
			// session-level coverage returned to the caller.
			coverage.Missing = appendUniqueString(coverage.Missing, downgradeReason)
			sort.Strings(coverage.Missing)
			coverage.State = CoveragePartial
		}
		finding := Finding{
			SessionID:      "",
			Family:         item.Family,
			Verdict:        verdict,
			Status:         StatusOpen,
			Severity:       SeverityFor(verdict, item.RiskScore, item.Confidence, len(evidence)),
			Confidence:     item.Confidence,
			RiskScore:      item.RiskScore,
			DetectionName:  name,
			Summary:        scrubText(item.Summary, 500),
			Rationale:      scrubText(item.Rationale, 2000),
			DedupKey:       DedupKeyFor(item.Family, facts, evidence),
			Evidence:       evidence,
			MissingContext: missing,
			FirstSeen:      now,
			LastSeen:       now,
			CreatedAt:      now,
			UpdatedAt:      now,
			Version:        1,
		}
		ApplyCoverageGate(&finding, coverage)
		ApplyConfidenceGate(&finding)
		if downgradeReason != "" && finding.Status != StatusInsufficientContext {
			finding.Status = StatusNeedsReview
		}
		if plan.MinConfidence > 0 && finding.Confidence < plan.MinConfidence && finding.Verdict == VerdictMalicious {
			finding.Verdict = VerdictSuspicious
			finding.Status = StatusNeedsReview
		}
		if err := ValidateFinding(finding); err != nil {
			stats.Dropped++
			continue
		}
		findings = append(findings, finding)
	}
	maxFindings := plan.MaxFindings
	if limit > 0 && (maxFindings <= 0 || limit < maxFindings) {
		maxFindings = limit
	}
	if maxFindings > 0 && len(findings) > maxFindings {
		sort.Slice(findings, func(i, j int) bool {
			if findings[i].RiskScore != findings[j].RiskScore {
				return findings[i].RiskScore > findings[j].RiskScore
			}
			return findings[i].Family < findings[j].Family
		})
		findings = findings[:maxFindings]
	}
	return findings, stats
}

func eventTexts(facts []Fact) (map[string]string, map[string]Integrity) {
	texts := map[string]string{}
	integrity := map[string]Integrity{}
	for _, fact := range facts {
		text := fact.FactText()
		if text == "" {
			continue
		}
		if existing := texts[fact.RawEventID]; existing != "" {
			texts[fact.RawEventID] = existing + "\n" + text
			integrity[fact.RawEventID] = MinJoin(integrity[fact.RawEventID], fact.Integrity)
		} else {
			texts[fact.RawEventID] = text
			integrity[fact.RawEventID] = fact.Integrity
		}
	}
	return texts, integrity
}

// FamilyLabel is the backend-owned Chinese fallback label. The frontend never
// hardcodes family semantics.
func FamilyLabel(family Family) string {
	switch family {
	case FamilyPromptInjection:
		return "提示注入"
	case FamilyToolAbuse:
		return "工具滥用"
	case FamilyDataExfiltration:
		return "数据外传"
	case FamilyCredentialAccess:
		return "凭据访问"
	case FamilyMemoryPoisoning:
		return "记忆投毒"
	case FamilyDelegationAbuse:
		return "委派滥用"
	case FamilyPolicyEvasion:
		return "策略规避"
	default:
		return "语义风险"
	}
}
