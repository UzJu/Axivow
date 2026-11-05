package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

// aiAlertProtectionID marks alerts created by the contextual model rather than
// a deterministic rule. RuleID stays empty so the console can show an AI-only
// source instead of attributing the hit to a rule.
const aiAlertProtectionID = "runtime.ai-context"

type aiAlertQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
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

	severity := aiAlertSeverity(j)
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
	name := aiAlertName(j.DetectionName)
	key := aiAlertDedupKey(j.SessionID, category, j.Categories, j.ControlPoint)
	alert := runtime.Alert{
		OrganizationID:      j.OrganizationID,
		DedupKey:            key,
		ProtectionID:        aiAlertProtectionID,
		RuleID:              "",
		DetectionName:       name,
		AggregationVersion:  2,
		DetectionKey:        key,
		Shadow:              j.Shadow,
		PeakSeverity:        severity,
		FirstDetectionName:  name,
		LatestDetectionName: name,
		LatestJudgmentID:    j.ID,
		Severity:            severity,
		RuleSeverity:        severity,
		Category:            category,
		ControlPoint:        j.ControlPoint,
		DecisionAction:      "would_block",
		RuleMode:            "ai",
		Reason:              reason,
		Evidence:            []string{},
		Status:              runtime.AlertOpen,
		Count:               1,
		FirstSeen:           j.CreatedAt,
		LastSeen:            now,
		EvidenceEventIDs:    evidenceIDs,
		EffectStatus:        "not_applied",
		PolicyVersion:       j.PolicyVersion,
		ModelVersion:        modelVersion,
		Scope:               scope,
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
	if _, err := q.Exec(ctx, `
INSERT INTO runtime_alert_detections
  (organization_id, alert_id, judgment_id, detection_name, category, severity, shadow, reason, created_at)
VALUES ($1, $2, NULLIF($3, '')::uuid, $4, $5, $6, $7, $8, $9)`,
		j.OrganizationID, id, j.ID, name, category, severity, j.Shadow, reason, now); err != nil {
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

func aiAlertSeverity(j judgment.Judgment) string {
	if j.Shadow {
		return "info"
	}
	severity := "low"
	switch {
	case j.RiskScore >= 80:
		severity = "critical"
	case j.RiskScore >= 60:
		severity = "high"
	case j.RiskScore >= 40:
		severity = "medium"
	}
	// A high score without adequate confidence must not create a critical
	// human-facing alert.
	if j.Confidence > 0 && j.Confidence < 0.5 && severityRankAI(severity) > severityRankAI("medium") {
		severity = "medium"
	}
	return severity
}

func severityRankAI(severity string) int {
	switch severity {
	case "critical":
		return 4
	case "high":
		return 3
	case "medium":
		return 2
	case "low":
		return 1
	default:
		return 0
	}
}

func aiAlertDedupKey(sessionID, primaryCategory string, categories []string, controlPoint string) string {
	sorted := append([]string(nil), categories...)
	sort.Strings(sorted)
	sum := sha256.Sum256([]byte(strings.Join(sorted, ",")))
	key := "ai|v2|" + sessionID + "|" + primaryCategory + "|" + controlPoint
	return key + "|" + hex.EncodeToString(sum[:4])
}
