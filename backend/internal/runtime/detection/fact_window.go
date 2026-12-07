package detection

import "github.com/UzJu/Axivow/backend/internal/runtime"

// ExtractFacts converts persisted runtime events into canonical facts. One
// event may yield a primary fact plus derived file/network/subagent facts. The
// raw event remains authoritative for fields this layer does not understand.
func ExtractFacts(sessionID string, events []runtime.StoredEvent, maxFacts int) ([]Fact, []string) {
	if maxFacts <= 0 {
		maxFacts = DefaultMaxFacts
	}
	var facts []Fact
	var reasons []string
	seenCalls := map[string]struct{}{}
	seenResults := map[string]struct{}{}
	for _, event := range events {
		if isPostToolBatchEvent(event) {
			batchFacts, batchReasons, handled := extractBatchFacts(sessionID, event, seenCalls, seenResults)
			if !handled {
				reasons = appendUniqueString(reasons, "posttoolbatch_without_tool_calls")
				continue
			}
			for _, reason := range batchReasons {
				reasons = appendUniqueString(reasons, reason)
			}
			trackToolIDs(batchFacts, seenCalls, seenResults)
			for _, fact := range batchFacts {
				facts = append(facts, fact)
				if len(facts) >= maxFacts {
					return facts, appendUniqueString(reasons, "fact_budget_cap")
				}
			}
			continue
		}
		extracted, reason := ExtractFact(sessionID, event)
		if reason != "" {
			reasons = appendUniqueString(reasons, reason)
		}
		trackToolIDs(extracted, seenCalls, seenResults)
		for _, fact := range extracted {
			facts = append(facts, fact)
			if len(facts) >= maxFacts {
				return facts, appendUniqueString(reasons, "fact_budget_cap")
			}
		}
	}
	return facts, reasons
}
