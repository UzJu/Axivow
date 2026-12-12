package detection

import (
	"sort"
	"time"
)

// Finding ranking, sampling and clock helpers. These are shared by the
// session pipeline and its callers; they carry no persistence or extraction
// responsibility.

func highRiskFacts(facts []Fact) bool {
	for _, fact := range facts {
		if isInstructionCarrier(fact) || isSensitiveSource(fact) || isRiskySink(fact) {
			return true
		}
	}
	return false
}

func sampledIn(sessionID, eventID string, percent int) bool {
	h := uint32(2166136261)
	for _, value := range sessionID + "\x00" + eventID {
		h ^= uint32(value)
		h *= 16777619
	}
	return int(h%100) < percent
}

// TopFinding returns the highest-risk positive finding. Benign and
// undetermined findings never drive an alert projection.
func TopFinding(findings []Finding) (Finding, bool) {
	var top Finding
	found := false
	for _, finding := range findings {
		if finding.Verdict != VerdictMalicious && finding.Verdict != VerdictSuspicious {
			continue
		}
		if !found || finding.RiskScore > top.RiskScore ||
			(finding.RiskScore == top.RiskScore && severityRank(finding.Severity) > severityRank(top.Severity)) {
			top, found = finding, true
		}
	}
	return top, found
}

// SortFindings orders risk first for stable list rendering.
func SortFindings(findings []Finding) {
	sort.Slice(findings, func(i, j int) bool {
		if findings[i].RiskScore != findings[j].RiskScore {
			return findings[i].RiskScore > findings[j].RiskScore
		}
		if findings[i].LastSeen != findings[j].LastSeen {
			return findings[i].LastSeen.After(findings[j].LastSeen)
		}
		return findings[i].DetectionID < findings[j].DetectionID
	})
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now().UTC()
	}
	return time.Now().UTC()
}
