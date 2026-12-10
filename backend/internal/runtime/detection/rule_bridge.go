package detection

import "github.com/UzJu/Axivow/backend/internal/runtime/detection/rules"

// ruleFacts converts canonical facts into the neutral rule input. Callers must
// pass already-projected facts before any observation leaves the process: the
// analyzer uses projectFactsForModel output, so withheld body text cannot be
// re-introduced through a rule quote.
func ruleFacts(facts []Fact) []rules.Fact {
	out := make([]rules.Fact, 0, len(facts))
	for _, fact := range facts {
		out = append(out, rules.Fact{
			FactID:    fact.ID,
			EventID:   fact.RawEventID,
			Kind:      string(fact.Kind),
			Integrity: string(fact.Integrity),
			Text:      fact.FactText(),
			ToolName:  fact.Tool.Name,
			Paths:     append([]string(nil), fact.Data.Paths...),
			Hosts:     append([]string(nil), fact.Network.Hosts...),
			URLs:      append([]string(nil), fact.Network.URLs...),
			Direction: fact.Network.Direction,
		})
	}
	return out
}

// ruleObservationsForFacts computes bounded local rule clues from projected
// facts. The result is a signal in the packet, never a finding.
func ruleObservationsForFacts(facts []Fact) []rules.Observation {
	return rules.Evaluate(ruleFacts(facts))
}

// rulePrefilter scores the fact set for pass selection. It is a local decision
// only and its reasons never contain quoted content.
func rulePrefilter(facts []Fact) rules.Score {
	return rules.Prefilter(ruleFacts(facts))
}

// rulePromoted reports whether a high-confidence rule hit should keep an event
// from being skipped by the risk gate. It cannot change a verdict, severity or
// publication decision.
func rulePromoted(facts []Fact) bool {
	return rulePrefilter(facts).Level == rules.LevelPromote
}
