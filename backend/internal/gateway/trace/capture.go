package trace

import (
	"crypto/sha256"
	"strings"
)

// ShouldCapture decides whether a trace's (redacted) bodies are stored.
// Sampling is deterministic on the trace id so retries of the same request
// make the same decision. Sensitive decisions (force=true) are always kept.
func ShouldCapture(traceID, sample string, force bool) bool {
	if force {
		return true
	}
	percent := 0
	switch strings.ToLower(strings.TrimSpace(sample)) {
	case "100%":
		percent = 100
	case "50%":
		percent = 50
	case "20%":
		percent = 20
	case "10%":
		percent = 10
	case "high_risk_only", "":
		percent = 0
	default:
		return false
	}
	if percent <= 0 {
		return false
	}
	if percent >= 100 {
		return true
	}
	sum := sha256.Sum256([]byte(traceID))
	v := int(sum[0])<<8 | int(sum[1])
	return v%100 < percent
}
