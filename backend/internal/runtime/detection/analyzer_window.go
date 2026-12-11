package detection

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"sort"
	"strconv"
	"strings"
)

const (
	// windowedReason marks a pass whose packet was sliced into windows.
	windowedReason = "windowed"
	// windowBudgetReason marks a pass that stopped before analyzing every
	// window because a turn/session hard limit was reached.
	windowBudgetReason = "window_budget_exhausted"
	// highRiskRescanReason marks the single high-risk rescan of a turn.
	highRiskRescanReason = "high_risk_rescan"
	// maxHighRiskRescanFacts bounds the rescan packet.
	maxHighRiskRescanFacts = 16
	// maxMergedEvidence bounds evidence after merging windows.
	maxMergedEvidence = 8
)

// splitFactWindows partitions facts into windows of at most size facts with
// overlap trailing facts repeated at the start of the next window. The core
// (size-overlap) ranges are non-overlapping, so every fact is analyzed once
// while a flow that crosses a boundary stays visible on both sides.
func splitFactWindows(facts []Fact, size, overlap int) [][]Fact {
	if size <= 0 || len(facts) == 0 {
		return [][]Fact{facts}
	}
	if overlap < 0 {
		overlap = 0
	}
	if overlap >= size {
		overlap = size - 1
	}
	step := size - overlap
	if step < 1 {
		step = 1
	}
	var windows [][]Fact
	for start := 0; start < len(facts); start += step {
		end := start + size
		if end > len(facts) {
			end = len(facts)
		}
		windows = append(windows, facts[start:end])
		if end == len(facts) {
			break
		}
	}
	return windows
}

// analyzeWindowed runs a long deep pass one window at a time. Each window gets
// an independent packet plus the prior window's semantic conclusions as state.
// A single window failure fails the whole pass: silently dropping it would hide
// evidence the coverage claims to have analyzed.
func (a *Analyzer) analyzeWindowed(ctx context.Context, orgID, sessionID, currentEventID string, pass Pass, allFacts []Fact, plan Plan, extractionReasons []string) (AnalyzeResult, error) {
	windows := splitFactWindows(allFacts, plan.WindowMaxFactsFor(pass), plan.WindowOverlapFacts)
	total := len(windows)
	if total <= 1 {
		return a.analyzeOnce(ctx, orgID, sessionID, currentEventID, pass, allFacts, allFacts, plan, extractionReasons)
	}
	perTurn := plan.WindowsPerTurnLimit()
	perSession := plan.WindowsPerSessionLimit()
	priorWindows := 0
	var priorState *SemanticState
	if a.PriorState != nil {
		priorState = a.PriorState
		priorWindows = a.PriorState.WindowsAnalyzed
	}
	remaining := perSession - priorWindows
	if remaining < 0 {
		remaining = 0
	}
	analyzed := total
	if analyzed > perTurn {
		analyzed = perTurn
	}
	if analyzed > remaining {
		analyzed = remaining
	}

	results := make([]AnalyzeResult, 0, analyzed+1)
	var aggregate SemanticState
	haveState := false
	for i := 0; i < analyzed; i++ {
		windowAnalyzer := *a
		windowAnalyzer.PriorState = priorState
		// A window is a full slice, not a delta: keep carry-only semantics so
		// prior conclusions anchor intent without pretending the window is new.
		windowAnalyzer.Incremental = false
		res, err := windowAnalyzer.analyzeOnce(ctx, orgID, sessionID, currentEventID, pass, windows[i], allFacts, plan, extractionReasons)
		if err != nil {
			return a.mergeWindowResults(sessionID, results, allFacts, plan, extractionReasons, priorWindows, total, i, true, false), err
		}
		aggregate, haveState = rollWindowState(aggregate, haveState, res.State, priorWindows+i+1, i+1)
		res.State = aggregate
		priorState = &aggregate
		results = append(results, res)
	}

	rescanUsed := false
	if plan.HighRiskRescan && analyzed > 0 && !hasPositiveResults(results) {
		if analyzed < perTurn && remaining-analyzed > 0 {
			if risky := highRiskRescanFacts(allFacts, maxHighRiskRescanFacts); len(risky) > 0 {
				windowAnalyzer := *a
				windowAnalyzer.PriorState = priorState
				windowAnalyzer.Incremental = false
				res, err := windowAnalyzer.analyzeOnce(ctx, orgID, sessionID, currentEventID, pass, risky, allFacts, plan, extractionReasons)
				if err != nil {
					return a.mergeWindowResults(sessionID, results, allFacts, plan, extractionReasons, priorWindows, total, analyzed, true, rescanUsed), err
				}
				aggregate, haveState = rollWindowState(aggregate, haveState, res.State, priorWindows+analyzed+1, analyzed+1)
				res.State = aggregate
				priorState = &aggregate
				results = append(results, res)
				rescanUsed = true
			}
		}
	}
	return a.mergeWindowResults(sessionID, results, allFacts, plan, extractionReasons, priorWindows, total, analyzed, false, rescanUsed), nil
}

// rollWindowState merges the next window state into the running aggregate and
// restores the window bookkeeping the merge does not own.
func rollWindowState(aggregate SemanticState, have bool, next SemanticState, windowsAnalyzed, cursor int) (SemanticState, bool) {
	if !have {
		next.WindowsAnalyzed = windowsAnalyzed
		next.WindowCursor = cursor
		return next, true
	}
	merged := mergeWindowStates(aggregate, next)
	merged.WindowsAnalyzed = windowsAnalyzed
	merged.WindowCursor = cursor
	return merged, true
}

// mergeWindowResults combines per-window findings, coverage and usage into one
// AnalyzeResult. analyzed < total records the hard-limit truncation.
func (a *Analyzer) mergeWindowResults(sessionID string, results []AnalyzeResult, allFacts []Fact, plan Plan, extractionReasons []string, priorWindows, total, analyzed int, failed, rescan bool) AnalyzeResult {
	out := AnalyzeResult{}
	out.Findings = mergeWindowFindings(results, total, plan)
	coverage := SessionCoverage(allFacts, extractionReasons, a.WindowReasons)
	coverage = applyVisibilityCoverageWithIntent(coverage, a.Config, allFacts, stateHasVisibleGoal(a.PriorState))
	if coverage.Fields == nil {
		coverage.Fields = map[string]string{}
	}
	hashes := make([]string, 0, len(results))
	raw := make([]string, 0, len(results))
	for _, res := range results {
		coverage.Missing = appendUniqueStrings(coverage.Missing, res.Coverage.Missing...)
		coverage.TruncationReasons = appendUniqueStrings(coverage.TruncationReasons, res.Coverage.TruncationReasons...)
		if res.Coverage.State != "" && res.Coverage.State != CoverageComplete {
			coverage.State = CoveragePartial
		}
		out.InputTokens += res.InputTokens
		out.OutputTokens += res.OutputTokens
		out.LatencyMS += res.LatencyMS
		out.Dropped += res.Dropped
		if res.ModelName != "" {
			out.ModelName = res.ModelName
		}
		if res.ContextHash != "" {
			hashes = append(hashes, res.ContextHash)
		}
		if res.RawOutput != "" {
			raw = append(raw, res.RawOutput)
		}
		if len(res.ContextJSON) > 0 {
			out.ContextJSON = res.ContextJSON
		}
	}
	coverage.TruncationReasons = appendUniqueString(coverage.TruncationReasons, windowedReason)
	coverage.Fields["window_count"] = strconv.Itoa(total)
	coverage.Fields["window_coverage"] = strconv.Itoa(analyzed) + "/" + strconv.Itoa(total)
	if analyzed < total && !failed {
		coverage.TruncationReasons = appendUniqueString(coverage.TruncationReasons, windowBudgetReason)
		coverage.State = CoveragePartial
	}
	if failed {
		coverage.State = CoveragePartial
	}
	if rescan {
		coverage.TruncationReasons = appendUniqueString(coverage.TruncationReasons, highRiskRescanReason)
	}
	sort.Strings(coverage.Missing)
	sort.Strings(coverage.TruncationReasons)
	// Windows that were all analyzed cover the full extraction scope: `windowed`
	// is an audit marker, not a gap. Only a missing decisive field or the hard
	// budget stop below makes the pass partial.
	if len(coverage.Missing) > 0 {
		coverage.State = CoveragePartial
	}
	out.Coverage = coverage

	if len(results) > 0 {
		out.State = results[len(results)-1].State
	} else {
		out.State = DeriveStateWithVisibility(sessionID, projectFactsForModel(allFacts, a.Config), nil, a.Config.AllowPrompt)
		out.State.WindowsAnalyzed = priorWindows
	}
	if out.State.Version == "" {
		out.State.Version = shortHash(sessionID)
	}
	for i := range out.Findings {
		out.Findings[i].StateVersion = out.State.Version
		out.Findings[i].PromptVersion = ActivePromptVersion(a.Sync, a.Incremental)
		if out.ModelName != "" {
			out.Findings[i].ModelName = out.ModelName
		}
		out.Findings[i].ModelProfile = a.Config.ProfileID
		out.Findings[i].ContextVersion = ContextVersion
		ApplyCoverageGate(&out.Findings[i], coverage)
		ApplyConfidenceGate(&out.Findings[i])
	}
	out.RawOutput = strings.Join(raw, "\n")
	hash := sha256.Sum256([]byte(strings.Join(hashes, "\x00")))
	out.ContextHash = hex.EncodeToString(hash[:])
	return out
}

// mergeWindowFindings groups findings by (family, dedup key) across windows and
// fuses each group once. Different anchors stay separate findings.
func mergeWindowFindings(results []AnalyzeResult, total int, plan Plan) []Finding {
	groups := map[string][]Finding{}
	var order []string
	for _, res := range results {
		for _, finding := range res.Findings {
			key := string(finding.Family) + "\x00" + finding.DedupKey
			if _, ok := groups[key]; !ok {
				order = append(order, key)
			}
			groups[key] = append(groups[key], finding)
		}
	}
	threshold := windowMergeThreshold(total)
	out := make([]Finding, 0, len(order))
	for _, key := range order {
		if merged, ok := mergeFindingGroup(groups[key], threshold); ok {
			out = append(out, merged)
		}
	}
	SortFindings(out)
	if plan.MaxFindings > 0 && len(out) > plan.MaxFindings {
		out = out[:plan.MaxFindings]
	}
	return out
}

// windowMergeThreshold raises the confidence required to accept a cross-window
// fusion as the number of windows grows: corroboration across many windows is
// easier to produce by chance than across two.
func windowMergeThreshold(windows int) float64 {
	if windows < 2 {
		return 0.5
	}
	threshold := 0.5 + 0.05*float64(windows-1)
	if threshold > 0.8 {
		return 0.8
	}
	return threshold
}

// mergeFindingGroup fuses repeated observations of the same anchor. Overlapping
// windows and the high-risk rescan replay facts, so an identical evidence set is
// one observation, not independent corroboration: it is collapsed before
// accumulation. Distinct evidence still corroborates through log-odds
// accumulation plus a bounded risk bonus, never a simple max-pool.
func mergeFindingGroup(items []Finding, threshold float64) (Finding, bool) {
	if len(items) == 0 {
		return Finding{}, false
	}
	deduped := dedupFindingsByEvidence(items)
	if len(deduped) == 1 {
		return deduped[0], true
	}
	top := deduped[0]
	for _, item := range deduped[1:] {
		if betterFindingTop(item, top) {
			top = item
		}
	}
	merged := top
	logitSum := 0.0
	weightSum := 0.0
	riskWeighted := 0.0
	for _, item := range deduped {
		confidence := clampConfidence(item.Confidence)
		logitSum += math.Log(confidence / (1 - confidence))
		weight := confidence
		if weight <= 0 {
			weight = 0.1
		}
		weightSum += weight
		riskWeighted += float64(item.RiskScore) * weight
	}
	merged.Confidence = 1 / (1 + math.Exp(-logitSum))
	bonus := math.Min(10, 3*float64(len(deduped)-1))
	merged.RiskScore = clampRiskScore(int(math.Round(riskWeighted/weightSum + bonus)))
	merged.Evidence = unionGroupEvidence(items, maxMergedEvidence)
	merged.MissingContext = unionGroupStrings(items, func(f Finding) []string { return f.MissingContext })
	merged.Coverage = mergeGroupCoverage(items, top.Coverage)
	merged.Verdict = strongestWindowVerdict(items)
	merged.Status = strongestWindowStatus(items)
	if windowsConflict(items) {
		merged.Verdict = VerdictUndetermined
		merged.Status = StatusConflict
	}
	severity := SeverityFor(merged.Verdict, merged.RiskScore, merged.Confidence, len(merged.Evidence))
	if severityRank(severity) > severityRank(merged.Severity) {
		merged.Severity = severity
	}
	if merged.Confidence < threshold {
		// Weak cross-window corroboration is not promoted to a fused finding;
		// keep the strongest single observation unchanged.
		return top, true
	}
	return merged, true
}

func betterFindingTop(candidate, current Finding) bool {
	if candidate.RiskScore != current.RiskScore {
		return candidate.RiskScore > current.RiskScore
	}
	if candidate.Confidence != current.Confidence {
		return candidate.Confidence > current.Confidence
	}
	return severityRank(candidate.Severity) > severityRank(current.Severity)
}

// evidenceSignature identifies an observation by its sorted evidence set;
// findings with no evidence share the empty signature.
func evidenceSignature(evidence []FindingEvidence) string {
	parts := make([]string, 0, len(evidence))
	for _, item := range evidence {
		parts = append(parts, item.EventID+"\x00"+item.Quote)
	}
	sort.Strings(parts)
	return strings.Join(parts, "\x01")
}

// dedupFindingsByEvidence keeps the best-ranked observation per evidence
// signature so a replayed observation is counted once for accumulation.
func dedupFindingsByEvidence(items []Finding) []Finding {
	seen := make(map[string]int, len(items))
	out := make([]Finding, 0, len(items))
	for _, item := range items {
		signature := evidenceSignature(item.Evidence)
		if at, ok := seen[signature]; ok {
			if betterFindingTop(item, out[at]) {
				out[at] = item
			}
			continue
		}
		seen[signature] = len(out)
		out = append(out, item)
	}
	return out
}

func clampConfidence(value float64) float64 {
	if value <= 0 {
		return 0.001
	}
	if value >= 1 {
		return 0.999
	}
	return value
}

func clampRiskScore(value int) int {
	if value < 0 {
		return 0
	}
	if value > 100 {
		return 100
	}
	return value
}

func unionGroupEvidence(items []Finding, limit int) []FindingEvidence {
	seen := map[string]bool{}
	out := make([]FindingEvidence, 0, limit)
	for _, item := range items {
		for _, evidence := range item.Evidence {
			key := evidence.EventID + "\x00" + evidence.Quote
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, evidence)
			if len(out) >= limit {
				return out
			}
		}
	}
	return out
}

func unionGroupStrings(items []Finding, pick func(Finding) []string) []string {
	var out []string
	for _, item := range items {
		out = appendUniqueStrings(out, pick(item)...)
	}
	return out
}

func mergeGroupCoverage(items []Finding, base Coverage) Coverage {
	out := base
	for _, item := range items {
		out.Missing = appendUniqueStrings(out.Missing, item.Coverage.Missing...)
		out.TruncationReasons = appendUniqueStrings(out.TruncationReasons, item.Coverage.TruncationReasons...)
		if item.Coverage.State != "" && item.Coverage.State != CoverageComplete {
			out.State = CoveragePartial
		}
		if out.Counterfactual == nil && item.Coverage.Counterfactual != nil {
			first := *item.Coverage.Counterfactual
			out.Counterfactual = &first
		}
		if len(item.Coverage.Counterfactuals) > 0 {
			out.Counterfactuals = append(out.Counterfactuals, item.Coverage.Counterfactuals...)
		}
		if out.Critic == nil && item.Coverage.Critic != nil {
			critic := *item.Coverage.Critic
			out.Critic = &critic
		}
	}
	return out
}

func strongestWindowVerdict(items []Finding) FindingVerdict {
	best := VerdictUndetermined
	for _, item := range items {
		if verdictRank(item.Verdict) > verdictRank(best) {
			best = item.Verdict
		}
	}
	return best
}

func strongestWindowStatus(items []Finding) FindingStatus {
	status := StatusOpen
	for _, item := range items {
		switch item.Status {
		case StatusConflict, StatusInsufficientContext, StatusNeedsReview:
			return item.Status
		case StatusConfirmed:
			status = StatusConfirmed
		}
	}
	return status
}

func windowsConflict(items []Finding) bool {
	positive, benign := false, false
	for _, item := range items {
		if item.Verdict == VerdictMalicious || item.Verdict == VerdictSuspicious {
			positive = true
		}
		if item.Verdict == VerdictBenign {
			benign = true
		}
	}
	return positive && benign
}

func hasPositiveResults(results []AnalyzeResult) bool {
	for _, res := range results {
		if _, ok := TopFinding(res.Findings); ok {
			return true
		}
	}
	return false
}

// highRiskRescanFacts selects at most limit high-risk facts for the one extra
// rescan pass. It never synthesizes an observation.
func highRiskRescanFacts(facts []Fact, limit int) []Fact {
	if limit <= 0 {
		return nil
	}
	out := make([]Fact, 0, limit)
	for _, fact := range facts {
		if isInstructionCarrier(fact) || isSensitiveSource(fact) || isRiskySink(fact) {
			out = append(out, fact)
			if len(out) >= limit {
				break
			}
		}
	}
	return out
}
