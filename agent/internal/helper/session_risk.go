package helper

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// sessionRiskGapReason marks a sync control point whose Backend session risk
// could not be consulted. It is reported as a coverage gap, never as "safe".
const sessionRiskGapReason = "session_risk_unavailable"

// sessionRiskMaxAge bounds how old the daemon-written cache may be. The daemon
// refreshes it every 5 seconds; an older file means the signal is not current
// and must not be used to block or to claim the session was checked.
const sessionRiskMaxAge = 30 * time.Second

type helperSessionRiskEntry struct {
	RiskScore int    `json:"risk_score"`
	AlertID   string `json:"alert_id,omitempty"`
}

type helperSessionRiskCache struct {
	UpdatedAt string                            `json:"updated_at"`
	Sessions  map[string]helperSessionRiskEntry `json:"sessions"`
}

// backendSessionRiskScore resolves the current native session's risk from the
// daemon-written cache. checked is false when the cache is missing, corrupt,
// stale or there is no native session id; callers must record a coverage gap.
// A fresh cache without an entry is a valid "no elevated risk" answer.
func backendSessionRiskScore(policyPath, sessionID string) (float64, string, bool) {
	if policyPath == "" || sessionID == "" {
		return 0, "", false
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(policyPath), "session-risk.json"))
	if err != nil {
		return 0, "", false
	}
	var cache helperSessionRiskCache
	if json.Unmarshal(data, &cache) != nil || cache.Sessions == nil {
		return 0, "", false
	}
	updated, err := time.Parse(time.RFC3339, cache.UpdatedAt)
	if err != nil || time.Since(updated) > sessionRiskMaxAge {
		return 0, "", false
	}
	entry := cache.Sessions[sessionID]
	return float64(entry.RiskScore), entry.AlertID, true
}
