package postgres

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

// aiAlertProtectionID marks alerts created by the contextual model rather than
// a deterministic rule. RuleID stays empty so the console can show an AI-only
// source instead of attributing the hit to a rule.
const aiAlertProtectionID = "runtime.ai-context"

type aiAlertQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// upsertAIAlert turns a risk-bearing continuous judgment into a persistent,
// deduplicated alert. It is intentionally limited to judgments without a rule
// id: rule-backed sync judgments already have a rule alert and are attached to
// it by the alert query. Shadow judgments still produce an alert (the judgment
// carries the shadow flag); they never claim an actual block.
func (s *Store) upsertAIAlert(ctx context.Context, q aiAlertQuerier, j judgment.Judgment) (string, error) {
	if strings.TrimSpace(j.AlertID) != "" || strings.TrimSpace(j.SessionID) == "" {
		return "", nil
	}
	if strings.TrimSpace(j.RuleID) != "" || j.Status != judgment.StatusSucceeded {
		return "", nil
	}
	if j.Verdict != judgment.VerdictMalicious && j.Verdict != judgment.VerdictSuspicious {
		return "", nil
	}
	var scope runtime.AlertScope
	var nativeSession, product, instance, osUser string
	err := q.QueryRow(ctx, `
SELECT endpoint_id, COALESCE(native_session_id, ''), agent_product,
       agent_instance_id, os_user_id
FROM agent_sessions
WHERE organization_id = $1 AND id::text = $2`, j.OrganizationID, j.SessionID).Scan(
		&scope.EndpointID, &nativeSession, &product, &instance, &osUser)
	if err != nil {
		if err == pgx.ErrNoRows {
			return "", nil
		}
		return "", err
	}
	scope.SessionID = nativeSession
	scope.RuntimeSessionID = j.SessionID
	scope.AgentProduct = product
	scope.AgentInstanceID = instance
	scope.OSUserID = osUser

	severity := aiAlertSeverity(j.RiskScore)
	category := "ai.context"
	if len(j.Categories) > 0 && strings.TrimSpace(j.Categories[0]) != "" {
		category = strings.TrimSpace(j.Categories[0])
	}
	reason := strings.TrimSpace(j.Rationale)
	if reason == "" {
		reason = "AI contextual judgment matched"
	}
	if len(reason) > 1000 {
		reason = reason[:1000]
	}
	evidenceIDs := make([]string, 0, len(j.Evidence))
	for _, item := range j.Evidence {
		if strings.TrimSpace(item.EventID) != "" {
			evidenceIDs = append(evidenceIDs, item.EventID)
		}
	}
	now := j.UpdatedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	modelVersion := j.ModelName
	if modelVersion == "" {
		modelVersion = j.ModelProfile
	}
	alert := runtime.Alert{
		OrganizationID:   j.OrganizationID,
		DedupKey:         "ai|" + j.SessionID + "|" + category,
		ProtectionID:     aiAlertProtectionID,
		RuleID:           "",
		DetectionName:    aiAlertName(j.DetectionName),
		Severity:         severity,
		RuleSeverity:     severity,
		Category:         category,
		ControlPoint:     j.ControlPoint,
		DecisionAction:   "would_block",
		RuleMode:         "ai",
		Reason:           reason,
		Evidence:         []string{},
		Status:           runtime.AlertOpen,
		Count:            1,
		FirstSeen:        j.CreatedAt,
		LastSeen:         now,
		EvidenceEventIDs: evidenceIDs,
		EffectStatus:     "not_applied",
		PolicyVersion:    j.PolicyVersion,
		ModelVersion:     modelVersion,
		Scope:            scope,
	}
	if alert.FirstSeen.IsZero() {
		alert.FirstSeen = now
	}
	args, err := alertArgs(j.OrganizationID, alert)
	if err != nil {
		return "", err
	}
	var id string
	if err := q.QueryRow(ctx, alertUpsertSQL, args...).Scan(&id); err != nil {
		return "", err
	}
	return id, nil
}

func aiAlertName(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	runes := []rune(value)
	if len(runes) > 40 {
		value = string(runes[:40])
	}
	return value
}

func aiAlertSeverity(score int) string {
	switch {
	case score >= 80:
		return "critical"
	case score >= 60:
		return "high"
	case score >= 40:
		return "medium"
	default:
		return "low"
	}
}
