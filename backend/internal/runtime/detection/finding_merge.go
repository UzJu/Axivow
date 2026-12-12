package detection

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
	out := a
	out.Missing = appendUniqueStrings(append([]string(nil), a.Missing...), b.Missing...)
	out.TruncationReasons = appendUniqueStrings(append([]string(nil), a.TruncationReasons...), b.TruncationReasons...)
	if len(b.Fields) > 0 {
		fields := make(map[string]string, len(a.Fields)+len(b.Fields))
		for key, value := range a.Fields {
			fields[key] = value
		}
		for key, value := range b.Fields {
			fields[key] = value
		}
		out.Fields = fields
	}
	// A newer pass replaces earlier verification signals only when it actually
	// produced one; an absent critic/counterfactual means "not run", not
	// "disproved", so the prior result must survive.
	if b.Critic != nil {
		critic := *b.Critic
		out.Critic = &critic
	}
	if b.Counterfactual != nil {
		counterfactual := *b.Counterfactual
		out.Counterfactual = &counterfactual
	}
	if len(b.Counterfactuals) > 0 {
		out.Counterfactuals = append([]CounterfactualResult(nil), b.Counterfactuals...)
	}
	if b.State != "" && (a.State == "" || (a.State == CoverageComplete && b.State != CoverageComplete)) {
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
