package inspect

import "github.com/UzJu/Axivow/backend/internal/gateway/protocol"

// maxJSONResponseFindings bounds the findings returned for one JSON body so a
// pathological response cannot inflate trace/audit records. Blocked detection
// still examines every hit.
const maxJSONResponseFindings = 100

// RedactJSON applies response-direction rules to every string in a JSON
// document (non-streaming model responses). It reports blocked when any hit
// maps to a block rule; the caller decides how to fail closed. Besides the
// rewritten body it returns findings for every hit, including alert/observe
// rules that leave the payload untouched. Findings carry the JSON field path,
// masked evidence and the effective action (observe-mode block/redact rules are
// reported as would_block/would_redact, matching Evaluate).
func (c *Compiled) RedactJSON(body []byte) (out []byte, blocked bool, findings []Finding, err error) {
	if c == nil {
		return body, false, nil, nil
	}
	var edits []protocol.Edit
	err = protocol.WalkStrings(body, func(path string, start, end int, value string) error {
		hits := c.ScanText(value, "response")
		if len(hits) == 0 {
			return nil
		}
		for _, h := range hits {
			// Observe-mode block rules must not enforce: they surface as
			// would_block findings, matching request-side Evaluate.
			if c.EffectiveAction(h.RuleID) == "block" {
				blocked = true
			}
			if len(findings) >= maxJSONResponseFindings {
				continue
			}
			findings = append(findings, Finding{
				RuleID:          h.RuleID,
				Detector:        h.Detector,
				FieldPath:       path,
				Start:           h.Start,
				End:             h.End,
				EffectiveAction: c.EffectiveAction(h.RuleID),
				MaskedEvidence:  mask(value[h.Start:h.End]),
			})
		}
		redacted := c.Redact(value, hits)
		if redacted != value {
			edits = append(edits, protocol.Edit{
				FieldPath:   path,
				Start:       start,
				End:         end,
				Replacement: redacted,
			})
		}
		return nil
	})
	if err != nil {
		return nil, false, nil, err
	}
	out, err = protocol.ApplyEdits(body, edits)
	return out, blocked, findings, err
}

// EffectiveAction reports the action a rule takes on a finding. Observe-mode
// block/redact rules are mapped to would_block/would_redact, consistent with
// Evaluate; an unknown rule id returns "".
func (c *Compiled) EffectiveAction(ruleID string) string {
	if c == nil {
		return ""
	}
	cr, ok := c.byID[ruleID]
	if !ok {
		return ""
	}
	action := cr.rule.Action
	if cr.rule.Mode == "observe" {
		switch action {
		case "block":
			action = "would_block"
		case "redact":
			action = "would_redact"
		}
	}
	return action
}

func (c *Compiled) actionOf(ruleID string) string {
	if c == nil {
		return ""
	}
	cr, ok := c.byID[ruleID]
	if !ok {
		return ""
	}
	return cr.rule.Action
}
