package detection

import "sort"

// mergeWindowStates unions two window states, deduplicating bounded claims,
// entities, hypotheses, open flows and carrier entries. It only concatenates
// conclusions that already cite raw events; it never fabricates evidence.
func mergeWindowStates(prev, next SemanticState) SemanticState {
	out := next
	out.Goals = mergeStateClaims(prev.Goals, next.Goals, 8)
	out.Constraints = mergeStateClaims(prev.Constraints, next.Constraints, 12)
	out.CarrierIndex = mergeStateClaims(prev.CarrierIndex, next.CarrierIndex, 16)
	out.Entities = mergeStateEntities(prev.Entities, next.Entities)
	out.OpenHypotheses = mergeStateHypotheses(prev.OpenHypotheses, next.OpenHypotheses, 12)
	out.OpenFlows = mergeStateFlows(prev.OpenFlows, next.OpenFlows, 16)
	out.BuiltFromEvents = prev.BuiltFromEvents + next.BuiltFromEvents
	if out.LastAnalyzedEvent == "" {
		out.LastAnalyzedEvent = prev.LastAnalyzedEvent
	}
	if out.SessionID == "" {
		out.SessionID = prev.SessionID
	}
	out.Rebuildable = true
	out.Version = shortHash(prev.Version + "," + next.Version)
	return out
}

func mergeStateClaims(prev, next []StateClaim, limit int) []StateClaim {
	seen := map[string]bool{}
	out := make([]StateClaim, 0, len(prev)+len(next))
	for _, claim := range append(append([]StateClaim{}, prev...), next...) {
		key := claim.EventID + "\x00" + claimKey(claim.Text)
		if claim.TextRedacted {
			key = claim.EventID + "\x00redacted"
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, claim)
	}
	return lastClaims(out, limit)
}

func mergeStateEntities(prev, next StateEntities) StateEntities {
	return StateEntities{
		Files:       boundStrings(unionValues(prev.Files, next.Files), 32),
		Hosts:       boundStrings(unionValues(prev.Hosts, next.Hosts), 32),
		Credentials: boundStrings(unionValues(prev.Credentials, next.Credentials), 16),
		Tools:       boundStrings(unionValues(prev.Tools, next.Tools), 32),
	}
}

func unionValues(a, b []string) []string {
	out := append([]string(nil), a...)
	for _, value := range b {
		out = appendUniqueString(out, value)
	}
	return out
}

func mergeStateHypotheses(prev, next []Hypothesis, limit int) []Hypothesis {
	seen := map[string]bool{}
	out := make([]Hypothesis, 0, len(prev)+len(next))
	for _, hypothesis := range append(append([]Hypothesis{}, prev...), next...) {
		evidence := append([]string(nil), hypothesis.Evidence...)
		sort.Strings(evidence)
		key := hypothesis.Family + "\x00" + hypothesis.Status + "\x00" + joinValues(evidence)
		if seen[key] {
			continue
		}
		seen[key] = true
		hypothesis.Evidence = evidence
		out = append(out, hypothesis)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func mergeStateFlows(prev, next []StateFlow, limit int) []StateFlow {
	seen := map[string]int{}
	out := make([]StateFlow, 0, len(prev)+len(next))
	for _, flow := range append(append([]StateFlow{}, prev...), next...) {
		key := flow.SourceEventID + "\x00" + flow.SinkEventID + "\x00" + flow.Sink + "\x00" + flow.Taint
		if index, ok := seen[key]; ok {
			out[index].Evidence = unionValues(out[index].Evidence, flow.Evidence)
			continue
		}
		seen[key] = len(out)
		flow.Evidence = append([]string(nil), flow.Evidence...)
		out = append(out, flow)
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func joinValues(values []string) string {
	joined := ""
	for _, value := range values {
		joined += value + "\x00"
	}
	return joined
}
