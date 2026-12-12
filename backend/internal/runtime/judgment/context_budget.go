package judgment

import (
	"encoding/json"
	"fmt"
)

// fitContextBudget shrinks the packet until its JSON fits maxChars. History is
// dropped oldest-first; when only the fixed part remains, the action excerpt is
// trimmed as the last resort. MaxChars is a byte bound (a conservative
// two-bytes-per-token estimate), never a model-reported token count.
func fitContextBudget(doc *contextDoc, text map[string]string, maxChars int) ([]byte, error) {
	for {
		raw, err := json.Marshal(doc)
		if err != nil {
			return nil, err
		}
		if len(raw) <= maxChars {
			finalizeCoverage(doc)
			return json.Marshal(doc)
		}
		if len(doc.History) == 0 {
			// The fixed part cannot be reduced further. Mark truncation and trim
			// the action excerpt rather than silently exceeding budget.
			doc.Coverage.Truncated = true
			if len(doc.Action.Input) > 0 {
				doc.Action.Input = nil
				// The excerpt was cleared, so the declared visibility must stop
				// claiming it was included.
				if doc.Coverage.ContentVisibility != nil {
					doc.Coverage.ContentVisibility["tool_input"] = "absent"
				}
				doc.Coverage.TruncationReasons = appendUnique(doc.Coverage.TruncationReasons, "token_budget_action_input")
			}
			finalizeCoverage(doc)
			raw, err = json.Marshal(doc)
			if err != nil {
				return nil, err
			}
			if len(raw) > maxChars {
				return nil, fmt.Errorf("研判上下文超过 token 预算")
			}
			return raw, nil
		}
		oldest := doc.History[0]
		delete(text, oldest.EventID)
		doc.History = doc.History[1:]
		doc.Coverage.Events--
		doc.Coverage.Truncated = true
		doc.Coverage.TruncationReasons = appendUnique(doc.Coverage.TruncationReasons, "token_budget_history")
	}
}
