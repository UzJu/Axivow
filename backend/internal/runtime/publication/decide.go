// Package publication owns the single gate that decides whether a completed
// detection judgment becomes a runtime alert, and the stable alert identity
// used to aggregate repeated hits.
//
// It is pure logic: callers pass the already-computed suppression facts as
// booleans so the package never imports the judgment domain.
package publication

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
)

// AggregationVersion identifies the current alert identity contract. Legacy
// rows keep their older version and are read through the existing path.
const AggregationVersion = 3

// Lane values used inside the alert key.
const (
	LaneDetection      = "detection"
	LaneSelfProtection = "self-protection"
)

// Decision is the publication outcome for one judgment.
type Decision struct {
	Publish            bool
	SuppressedReason   string
	AlertKey           string
	AggregationVersion int
}

// Input carries the bounded facts needed to publish one detection result.
// ExperimentSuppressed is computed by the caller from the experiment
// projection rules; control-arm suppression is enforced here as well so an
// inconsistent caller cannot publish a control hit.
type Input struct {
	SessionID    string
	Lane         string
	Family       string
	Categories   []string
	ControlPoint string
	ExperimentID string
	Arm          string
	Shadow       bool
	Verdict      string
	Status       string
	// ExperimentSuppressed marks an experiment arm whose projection forbids an
	// alert (for example alert_projection_off or count_only).
	ExperimentSuppressed bool
}

// Decide applies the publication gate. Only a successful, actionable
// (malicious or suspicious) judgment with a session and no experiment
// suppression publishes.
func Decide(in Input) Decision {
	decision := Decision{
		AlertKey:           AlertKey(in),
		AggregationVersion: AggregationVersion,
	}
	if strings.TrimSpace(in.SessionID) == "" {
		decision.SuppressedReason = "session_missing"
		return decision
	}
	if !strings.EqualFold(strings.TrimSpace(in.Status), "succeeded") {
		decision.SuppressedReason = "status_not_succeeded"
		return decision
	}
	if !actionableVerdict(in.Verdict) {
		decision.SuppressedReason = "verdict_not_actionable"
		return decision
	}
	if strings.EqualFold(strings.TrimSpace(in.Arm), "control_no_alert") {
		decision.SuppressedReason = "control_no_alert"
		return decision
	}
	if in.ExperimentSuppressed {
		decision.SuppressedReason = "experiment_projection_suppressed"
		return decision
	}
	decision.Publish = true
	return decision
}

func actionableVerdict(verdict string) bool {
	switch strings.ToLower(strings.TrimSpace(verdict)) {
	case "malicious", "suspicious":
		return true
	default:
		return false
	}
}

// AlertKey builds the stable runtime alert identity:
//
//	rt|v1|<lane>|<session>|<anchorScope>|<digest>[|exp:<id>|arm:<arm>]
//
// anchorScope is a bounded normalization of the primary (sorted) category and
// the control point, so the same family set never fragments the alert when the
// model returns categories in a different order. digest is the first four bytes
// of the SHA-256 over the sorted categories. The key contains no free text.
func AlertKey(in Input) string {
	lane := token(in.Lane, 32)
	if lane == "" {
		lane = LaneDetection
	}
	session := token(in.SessionID, 96)
	categories := normalizedCategories(in.Categories)
	anchor := anchorScope(categories, in.Family, in.ControlPoint)
	key := "rt|v1|" + lane + "|" + session + "|" + anchor + "|" + digest(categories)
	if experiment := token(in.ExperimentID, 64); experiment != "" {
		key += "|exp:" + experiment + "|arm:" + token(in.Arm, 32)
	}
	return key
}

// anchorScope joins the primary category and control point into a bounded,
// deterministic token. The primary category is the first sorted category; the
// family and a generic default act only as fallbacks.
func anchorScope(categories []string, family, controlPoint string) string {
	primary := ""
	if len(categories) > 0 {
		primary = categories[0]
	}
	if primary == "" {
		primary = token(family, 32)
	}
	parts := []string{}
	if primary != "" {
		parts = append(parts, primary)
	}
	if cp := token(controlPoint, 32); cp != "" {
		parts = append(parts, cp)
	}
	anchor := token(strings.Join(parts, "."), 64)
	if anchor == "" {
		return "session"
	}
	return anchor
}

func digest(categories []string) string {
	sum := sha256.Sum256([]byte(strings.Join(categories, ",")))
	return hex.EncodeToString(sum[:4])
}

func normalizedCategories(categories []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(categories))
	for _, category := range categories {
		category = token(category, 48)
		if category == "" || seen[category] {
			continue
		}
		seen[category] = true
		out = append(out, category)
	}
	sort.Strings(out)
	return out
}

// token lowercases a value and keeps only bounded identifier characters. Any
// other byte becomes an underscore; leading and trailing separators are
// trimmed. It never returns raw free text.
func token(value string, limit int) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var builder strings.Builder
	lastUnderscore := false
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			builder.WriteRune(r)
			lastUnderscore = false
		default:
			if !lastUnderscore {
				builder.WriteByte('_')
				lastUnderscore = true
			}
		}
		if builder.Len() >= limit {
			break
		}
	}
	return strings.Trim(builder.String(), "_.")
}
