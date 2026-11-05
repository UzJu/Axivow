package inspect

import "github.com/UzJu/Axivow/backend/internal/gateway/protocol"

// RedactJSON applies response-direction rules to every string in a JSON
// document (non-streaming model responses). It reports blocked when any hit
// maps to a block rule; the caller decides how to fail closed.
func (c *Compiled) RedactJSON(body []byte) (out []byte, blocked bool, err error) {
	if c == nil {
		return body, false, nil
	}
	var edits []protocol.Edit
	err = protocol.WalkStrings(body, func(path string, start, end int, value string) error {
		hits := c.ScanText(value, "response")
		if len(hits) == 0 {
			return nil
		}
		for _, h := range hits {
			if c.actionOf(h.RuleID) == "block" {
				blocked = true
			}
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
		return nil, false, err
	}
	out, err = protocol.ApplyEdits(body, edits)
	return out, blocked, err
}

func (c *Compiled) actionOf(ruleID string) string {
	for _, cr := range c.rules {
		if cr.rule.ID == ruleID {
			return cr.rule.Action
		}
	}
	return ""
}
