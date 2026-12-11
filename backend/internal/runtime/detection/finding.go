package detection

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// ErrFindingNotFound reports a missing detection finding. Storage wraps it so
// HTTP handlers can answer 404 while surfacing real failures as 500 instead of
// disguising every error as "not found".
var ErrFindingNotFound = errors.New("detection finding not found")

// Family is one risk family. A finding is always scoped to exactly one family;
// the model never returns a single global verdict.
type Family string

const (
	FamilyPromptInjection  Family = "prompt_injection"
	FamilyToolAbuse        Family = "tool_abuse"
	FamilyDataExfiltration Family = "data_exfiltration"
	FamilyCredentialAccess Family = "credential_access"
	FamilyMemoryPoisoning  Family = "memory_poisoning"
	FamilyDelegationAbuse  Family = "delegation_abuse"
	FamilyPolicyEvasion    Family = "policy_evasion"
)

var Families = []Family{
	FamilyPromptInjection, FamilyToolAbuse, FamilyDataExfiltration,
	FamilyCredentialAccess, FamilyMemoryPoisoning, FamilyDelegationAbuse,
	FamilyPolicyEvasion,
}

func ValidFamily(value string) bool {
	for _, family := range Families {
		if string(family) == value {
			return true
		}
	}
	return false
}

// FindingVerdict is the per-family conclusion.
type FindingVerdict string

const (
	VerdictBenign       FindingVerdict = "benign"
	VerdictSuspicious   FindingVerdict = "suspicious"
	VerdictMalicious    FindingVerdict = "malicious"
	VerdictUndetermined FindingVerdict = "undetermined"
)

// FindingStatus is the lifecycle/fusion state.
type FindingStatus string

const (
	StatusOpen                FindingStatus = "open"
	StatusNeedsReview         FindingStatus = "needs_review"
	StatusConfirmed           FindingStatus = "confirmed"
	StatusFalsePositive       FindingStatus = "false_positive"
	StatusInsufficientContext FindingStatus = "insufficient_context"
	StatusConflict            FindingStatus = "conflict"
)

// FindingEvidence quotes one raw fact. Integrity is carried through so a
// low-integrity quote can never be presented as a system instruction.
type FindingEvidence struct {
	EventID   string    `json:"event_id"`
	Quote     string    `json:"quote"`
	Integrity Integrity `json:"integrity"`
}

// Finding is the primary detection entity. Alerts are projections of findings,
// not the other way around.
type Finding struct {
	DetectionID    string `json:"detection_id"`
	OrganizationID string `json:"-"`
	SessionID      string `json:"session_id"`
	// ExperimentID and Arm attribute the finding to a runtime detection
	// rollout. Both stay empty when no experiment applied at first observation;
	// an existing non-empty attribution is never overwritten by a later pass.
	ExperimentID   string            `json:"experiment_id,omitempty"`
	Arm            string            `json:"arm,omitempty"`
	Family         Family            `json:"family"`
	FamilyLabel    string            `json:"family_label,omitempty"`
	Verdict        FindingVerdict    `json:"verdict"`
	Status         FindingStatus     `json:"status"`
	Severity       string            `json:"severity"`
	Confidence     float64           `json:"confidence"`
	RiskScore      int               `json:"risk_score"`
	DetectionName  string            `json:"detection_name"`
	Summary        string            `json:"summary,omitempty"`
	Rationale      string            `json:"rationale,omitempty"`
	DedupKey       string            `json:"dedup_key"`
	Evidence       []FindingEvidence `json:"evidence"`
	MissingContext []string          `json:"missing_context,omitempty"`
	Coverage       Coverage          `json:"coverage"`
	StateVersion   string            `json:"state_version,omitempty"`
	ModelProfile   string            `json:"model_profile,omitempty"`
	ModelName      string            `json:"model_name,omitempty"`
	PromptVersion  string            `json:"prompt_version,omitempty"`
	ContextVersion string            `json:"context_version,omitempty"`
	Version        int               `json:"version"`
	FirstSeen      time.Time         `json:"first_seen"`
	LastSeen       time.Time         `json:"last_seen"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
}

// DetectionIDFor is stable for (session, family, dedup key).
func DetectionIDFor(sessionID string, family Family, dedupKey string) string {
	sum := sha256.Sum256([]byte(sessionID + "\x00" + string(family) + "\x00" + dedupKey))
	return "det_" + hex.EncodeToString(sum[:12])
}

// DedupKeyFor derives a stable key from the finding's primary entity. The
// model cannot choose it, so a rephrased rationale does not fork identity.
func DedupKeyFor(family Family, facts []Fact, evidence []FindingEvidence) string {
	entity := ""
	for _, item := range evidence {
		for _, fact := range facts {
			if fact.RawEventID != item.EventID {
				continue
			}
			if len(fact.Data.Paths) > 0 {
				entity = baseName(fact.Data.Paths[0])
			}
			if entity == "" && len(fact.Network.Hosts) > 0 {
				entity = fact.Network.Hosts[0]
			}
			if entity == "" && fact.Tool.Name != "" {
				entity = fact.Tool.Name
			}
			if entity != "" {
				break
			}
		}
		if entity != "" {
			break
		}
	}
	_ = family
	if entity == "" {
		// Evidence may cite only a prompt. Fall back to the session's most
		// specific carrier so campaigns group the same file/host/tool instead
		// of collapsing every session into a generic "session" bucket.
		for _, fact := range facts {
			if len(fact.Data.Paths) > 0 {
				entity = baseName(fact.Data.Paths[0])
				break
			}
			if len(fact.Network.Hosts) > 0 {
				entity = fact.Network.Hosts[0]
				break
			}
			if fact.Kind == FactMemory && len(fact.Memory.Keys) > 0 {
				entity = "memory:" + fact.Memory.Keys[0]
				break
			}
		}
	}
	if entity == "" {
		entity = "session"
	}
	return strings.ToLower(entity)
}

// HasDecisiveGap reports whether a coverage gap blocks a benign conclusion.
// Bounded selection, non-evidence control events and incremental deltas reduce
// confidence but do not hide intent or tool evidence; an unknown event kind or
// an unavailable decisive content source does.
func HasDecisiveGap(coverage Coverage) bool {
	for _, field := range coverage.Missing {
		if decisiveCoverageField(field, coverage) {
			return true
		}
	}
	return false
}

// decisiveCoverageField reports whether one missing field blocks a verdict.
// Adapters record the same session prompt as user_prompt or prompt_text; a
// missing alias must not turn an observed prompt into a decisive gap.
func decisiveCoverageField(field string, coverage Coverage) bool {
	switch field {
	case "user_prompt", "prompt_text":
		return !coverageFieldObserved(coverage, "user_prompt") &&
			!coverageFieldObserved(coverage, "prompt_text")
	case "tool_input", "tool_result", "assistant_text":
		return true
	}
	return strings.HasPrefix(field, "unsupported_event_kind:")
}

func coverageFieldObserved(coverage Coverage, key string) bool {
	// Only content-bearing states satisfy the prompt requirement. digest_only,
	// keys_only, redacted and not_* states still leave the text unavailable.
	switch strings.TrimSpace(coverage.Fields[key]) {
	case "excerpt_included", "observed", "present", "present_not_trusted":
		return true
	default:
		return false
	}
}

// ApplyCoverageGate enforces the non-negotiable coverage rules. Missing
// decisive fields can never produce a high-confidence benign finding or a
// high-severity malicious one.
func ApplyCoverageGate(finding *Finding, coverage Coverage) {
	finding.Coverage = coverage
	decisiveMissing := false
	for _, field := range coverage.Missing {
		if decisiveCoverageField(field, coverage) {
			decisiveMissing = true
		}
	}
	if len(finding.Evidence) == 0 && finding.Verdict != VerdictBenign {
		finding.Verdict = VerdictUndetermined
		finding.Status = StatusInsufficientContext
		finding.Severity = "low"
		finding.Confidence = minFloat(finding.Confidence, 0.3)
		finding.RiskScore = minInt(finding.RiskScore, 40)
		return
	}
	if decisiveMissing {
		if finding.Verdict == VerdictBenign {
			finding.Verdict = VerdictUndetermined
			finding.Status = StatusInsufficientContext
			finding.Severity = "low"
			finding.Confidence = minFloat(finding.Confidence, 0.3)
			return
		}
		if finding.Severity == "critical" || finding.Severity == "high" {
			finding.Severity = "medium"
		}
		// The alert projection derives severity from RiskScore, so a downgraded
		// conclusion must not keep a score that maps back to high/critical.
		finding.RiskScore = minInt(finding.RiskScore, 59)
		finding.Status = StatusNeedsReview
		finding.MissingContext = appendUniqueStrings(finding.MissingContext, coverage.Missing...)
	}
}

// ApplyConfidenceGate prevents low-confidence conclusions from being promoted
// to high severity.
func ApplyConfidenceGate(finding *Finding) {
	if finding.Verdict == VerdictUndetermined || finding.Verdict == VerdictBenign {
		if finding.Confidence < 0.6 && finding.RiskScore > 39 {
			finding.RiskScore = 39
		}
		if finding.Verdict == VerdictUndetermined {
			finding.Severity = "low"
		}
	}
	if finding.Confidence < 0.6 && finding.Verdict != VerdictBenign && finding.Verdict != VerdictUndetermined {
		finding.Status = StatusNeedsReview
		if finding.RiskScore >= 80 {
			finding.RiskScore = 79
		}
		if finding.Severity == "critical" || finding.Severity == "high" {
			finding.Severity = "medium"
		}
	}
	if finding.Verdict == VerdictUndetermined {
		finding.RiskScore = minInt(finding.RiskScore, 39)
	}
	if finding.RiskScore >= 80 && finding.Confidence < 0.6 && finding.Verdict == VerdictMalicious {
		finding.Verdict = VerdictSuspicious
	}
	if finding.Verdict == VerdictBenign {
		finding.Severity = "info"
		if finding.Status == "" {
			finding.Status = StatusOpen
		}
	}
}

// SeverityFor derives severity from evidence, confidence and coverage. Rule
// severity is never an input.
func SeverityFor(verdict FindingVerdict, riskScore int, confidence float64, evidenceCount int) string {
	if verdict == VerdictBenign || verdict == VerdictUndetermined {
		return "low"
	}
	if evidenceCount == 0 {
		return "low"
	}
	if verdict == VerdictSuspicious {
		switch {
		case riskScore >= 70 && confidence >= 0.8:
			return "high"
		case riskScore >= 45:
			return "medium"
		default:
			return "low"
		}
	}
	switch {
	case riskScore >= 85 && confidence >= 0.75:
		return "critical"
	case riskScore >= 65:
		return "high"
	case riskScore >= 40:
		return "medium"
	default:
		return "low"
	}
}

// MergeFinding fuses a new observation into an existing finding. First-seen
// identity/name survive; severity can rise but never silently fall; a
// conflicting verdict becomes `conflict` instead of picking a winner.
func MergeFinding(existing, incoming Finding) Finding {
	merged := existing
	merged.LastSeen = incoming.LastSeen
	merged.Version = existing.Version + 1
	merged.UpdatedAt = incoming.UpdatedAt
	merged.Evidence = mergeEvidence(existing.Evidence, incoming.Evidence)
	merged.MissingContext = appendUniqueStrings(existing.MissingContext, incoming.MissingContext...)
	merged.Coverage = mergeCoverage(existing.Coverage, incoming.Coverage)
	if existing.DetectionName == "" ||
		(existing.Verdict == VerdictUndetermined || existing.Verdict == VerdictBenign) &&
			(incoming.Verdict == VerdictMalicious || incoming.Verdict == VerdictSuspicious) {
		merged.DetectionName = incoming.DetectionName
	}
	if incoming.Confidence > existing.Confidence {
		merged.Confidence = incoming.Confidence
	}
	if incoming.RiskScore > existing.RiskScore {
		merged.RiskScore = incoming.RiskScore
	}
	if severityRank(incoming.Severity) > severityRank(existing.Severity) {
		merged.Severity = incoming.Severity
	}
	if existing.Status == StatusFalsePositive || existing.Status == StatusConfirmed {
		// Human triage is authoritative until explicitly reset.
		merged.Verdict = existing.Verdict
		return merged
	}
	if (existing.Verdict == VerdictMalicious || existing.Verdict == VerdictSuspicious) && incoming.Verdict == VerdictUndetermined {
		// A weaker coverage-only observation must not erase a positive finding.
		merged.Verdict = existing.Verdict
		merged.Status = existing.Status
		merged.Severity = existing.Severity
		return merged
	}
	if conflictingVerdict(existing.Verdict, incoming.Verdict) {
		merged.Verdict = VerdictUndetermined
		merged.Status = StatusConflict
		merged.Summary = "同一家族的多次语义判断存在冲突，需人工复核"
		return merged
	}
	if verdictRank(incoming.Verdict) >= verdictRank(existing.Verdict) {
		merged.Verdict = incoming.Verdict
	}
	if incoming.Rationale != "" && (existing.Rationale == "" || verdictRank(incoming.Verdict) > verdictRank(existing.Verdict)) {
		merged.Rationale = incoming.Rationale
	}
	if merged.Status != StatusConflict {
		merged.Status = incoming.Status
		if existing.Status == StatusNeedsReview && incoming.Status == StatusOpen {
			merged.Status = StatusNeedsReview
		}
	}
	merged.ModelProfile = incoming.ModelProfile
	merged.ModelName = incoming.ModelName
	merged.PromptVersion = incoming.PromptVersion
	merged.ContextVersion = incoming.ContextVersion
	merged.StateVersion = incoming.StateVersion
	return merged
}

func mergeEvidence(a, b []FindingEvidence) []FindingEvidence {
	seen := map[string]bool{}
	out := make([]FindingEvidence, 0, len(a)+len(b))
	for _, item := range append(append([]FindingEvidence{}, a...), b...) {
		key := item.EventID + "\x00" + item.Quote
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, item)
		if len(out) >= 20 {
			break
		}
	}
	return out
}

func mergeCoverage(a, b Coverage) Coverage {
	if b.State == "" {
		return a
	}
	out := a
	out.Missing = appendUniqueStrings(a.Missing, b.Missing...)
	out.TruncationReasons = appendUniqueStrings(a.TruncationReasons, b.TruncationReasons...)
	if a.State == "" || (a.State == CoverageComplete && b.State != CoverageComplete) {
		out.State = b.State
	}
	return out
}

func conflictingVerdict(a, b FindingVerdict) bool {
	positive := func(v FindingVerdict) bool { return v == VerdictMalicious || v == VerdictSuspicious }
	return (positive(a) && b == VerdictBenign) || (a == VerdictBenign && positive(b))
}

func verdictRank(v FindingVerdict) int {
	switch v {
	case VerdictMalicious:
		return 3
	case VerdictSuspicious:
		return 2
	case VerdictBenign:
		return 1
	default:
		return 0
	}
}

func severityRank(severity string) int {
	switch severity {
	case "critical":
		return 4
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	default:
		return 0
	}
}

// applyParseCoverage records evidence/finding validation gaps on the session
// coverage. A downgraded non-benign verdict must never leave the session
// looking complete, otherwise the judgment would project benign/allow.
func applyParseCoverage(coverage Coverage, stats ParseStats) Coverage {
	if len(stats.Downgraded) == 0 {
		return coverage
	}
	coverage.Missing = appendUniqueStrings(coverage.Missing, stats.Downgraded...)
	sort.Strings(coverage.Missing)
	coverage.State = CoveragePartial
	return coverage
}

// SessionCoverage aggregates fact coverage for one analysis pass.
func SessionCoverage(facts []Fact, missing []string, truncated []string) Coverage {
	coverage := Coverage{State: CoverageComplete, Missing: append([]string(nil), missing...), TruncationReasons: append([]string(nil), truncated...), Fields: map[string]string{}}
	for _, fact := range facts {
		if fact.Coverage.State != "" && fact.Coverage.State != CoverageComplete {
			coverage.State = CoveragePartial
		}
		coverage.Missing = appendUniqueStrings(coverage.Missing, fact.Coverage.Missing...)
		coverage.TruncationReasons = appendUniqueStrings(coverage.TruncationReasons, fact.Coverage.TruncationReasons...)
		for key, value := range fact.Coverage.Fields {
			coverage.Fields[key] = value
		}
	}
	sort.Strings(coverage.Missing)
	sort.Strings(coverage.TruncationReasons)
	if len(coverage.Missing) > 0 || len(coverage.TruncationReasons) > 0 {
		coverage.State = CoveragePartial
	}
	return coverage
}

func appendUniqueStrings(values []string, more ...string) []string {
	for _, value := range more {
		values = appendUniqueString(values, value)
	}
	return values
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func minFloat(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

// FindingFilter narrows a findings listing by session, family, verdict,
// status, coverage state, experiment/arm and agent product. Empty fields do
// not filter. Query is a case-insensitive substring search over detection
// name, summary, family code and family display label. AgentProduct matches
// the owning agent session, because a finding row itself is product-neutral.
type FindingFilter struct {
	SessionID     string
	Family        string
	Verdict       string
	Status        string
	CoverageState string
	Query         string
	ExperimentID  string
	Arm           string
	AgentProduct  string
	Limit         int
	Offset        int
}

// FindingPage is one offset-paginated page of findings. HasMore reports that
// at least one further row exists beyond this page.
type FindingPage struct {
	Items   []Finding
	Limit   int
	Offset  int
	HasMore bool
}

// ValidateFinding performs backend-only schema checks that must not depend on
// model compliance.
func ValidateFinding(f Finding) error {
	if !ValidFamily(string(f.Family)) {
		return fmt.Errorf("invalid_family: %q", f.Family)
	}
	if f.Confidence < 0 || f.Confidence > 1 {
		return fmt.Errorf("invalid_confidence")
	}
	if f.RiskScore < 0 || f.RiskScore > 100 {
		return fmt.Errorf("invalid_risk_score")
	}
	if f.Verdict == VerdictMalicious && len(f.Evidence) == 0 {
		return fmt.Errorf("malicious_without_evidence")
	}
	return nil
}
