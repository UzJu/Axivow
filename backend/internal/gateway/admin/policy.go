package admin

import (
	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
)

// GatewayRules derives gateway inspection rules from the platform DLP policy.
// A deny rule blocks, a redact rule masks; observe-mode rules only alert. Each
// source rule applies to both request and response because the gateway inspects
// both directions of the same conversation.
func GatewayRules(rules []dlp.Rule, policyMode string) []inspect.Rule {
	out := make([]inspect.Rule, 0, len(rules)*2)
	for _, r := range rules {
		if r.Detector == "" {
			continue
		}
		action, mode := "redact", ""
		switch {
		case policyMode == "observe" || r.Mode == "observe":
			action, mode = "alert", "observe"
		case r.Action == "deny":
			action = "block"
		}
		for _, dir := range []string{"request", "response"} {
			out = append(out, inspect.Rule{
				ID:        r.ID + "-" + dir,
				Detector:  r.Detector,
				Direction: dir,
				Action:    action,
				Mode:      mode,
			})
		}
	}
	return out
}
