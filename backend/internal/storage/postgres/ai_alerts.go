package postgres

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
	"github.com/UzJu/Axivow/backend/internal/runtime/publication"
)

// aiAlertProtectionID marks alerts created by the contextual model rather than
// a deterministic rule.
const aiAlertProtectionID = "runtime.ai-context"

type aiAlertQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

// errNativeSessionAmbiguous marks a native session that maps to more than one
// equally-ranked internal row. Callers must leave the runtime session id empty
// instead of picking one arbitrarily.
var errNativeSessionAmbiguous = errors.New("native_session_ambiguous")

// aiAlertSessionScope is the internal session projection used to build an AI
// alert scope.
type aiAlertSessionScope struct {
	EndpointID      string
	NativeSessionID string
	AgentProduct    string
	AgentInstanceID string
	OSUserID        string
}

// alertScopeForSession loads the internal session fields needed to build an AI
// alert scope. found=false means the id is not an internal session in orgID.
func (s *Store) alertScopeForSession(ctx context.Context, q aiAlertQuerier, orgID, sessionID string) (aiAlertSessionScope, bool, error) {
	var scope aiAlertSessionScope
	err := q.QueryRow(ctx, `
SELECT endpoint_id, COALESCE(native_session_id, ''), agent_product,
       agent_instance_id, os_user_id
FROM agent_sessions
WHERE organization_id = $1 AND id::text = $2`, orgID, sessionID).Scan(
		&scope.EndpointID, &scope.NativeSessionID, &scope.AgentProduct,
		&scope.AgentInstanceID, &scope.OSUserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return aiAlertSessionScope{}, false, nil
	}
	if err != nil {
		return aiAlertSessionScope{}, false, err
	}
	return scope, true, nil
}

// ResolveNativeSession maps a product-native session to exactly one internal
// agent_sessions id. Organization scope is mandatory. endpointID and
// agentProduct are hard filters when provided; osUserID, agentInstanceID,
// product and last_event_at order the remaining rows. Two rows with the same
// rank are ambiguous and return errNativeSessionAmbiguous; callers must not
// guess.
func (s *Store) ResolveNativeSession(ctx context.Context, orgID, endpointID, osUserID, agentInstanceID, product, nativeSessionID string) (string, error) {
	return s.resolveNativeSession(ctx, s.pool, orgID, endpointID, osUserID, agentInstanceID, product, nativeSessionID)
}

func (s *Store) resolveNativeSession(ctx context.Context, q aiAlertQuerier, orgID, endpointID, osUserID, agentInstanceID, product, nativeSessionID string) (string, error) {
	nativeSessionID = strings.TrimSpace(nativeSessionID)
	if strings.TrimSpace(orgID) == "" || nativeSessionID == "" {
		return "", nil
	}
	endpointID = strings.TrimSpace(endpointID)
	if endpointID != "" && !looksLikeInternalUUID(endpointID) {
		// A malformed endpoint scope must never widen the search to other
		// endpoints of the organization.
		return "", nil
	}
	rows, err := q.Query(ctx, `
WITH ranked AS (
  SELECT id::text AS id,
         COALESCE(endpoint_id = NULLIF($2, '')::uuid, false) AS endpoint_match,
         COALESCE(agent_product = NULLIF($4, ''), false) AS product_match,
         COALESCE(os_user_id = NULLIF($5, ''), false) AS os_user_match,
         COALESCE(agent_instance_id = NULLIF($6, ''), false) AS instance_match,
         COALESCE(last_event_at, 'epoch'::timestamptz) AS last_event_at
  FROM agent_sessions
  WHERE organization_id = $1
    AND native_session_id = $3
    AND ($2 = '' OR endpoint_id = NULLIF($2, '')::uuid)
    AND ($4 = '' OR agent_product = NULLIF($4, ''))
)
SELECT id, endpoint_match, product_match, os_user_match, instance_match, last_event_at
FROM ranked
ORDER BY endpoint_match DESC, product_match DESC, os_user_match DESC,
         instance_match DESC, last_event_at DESC, id
LIMIT 2`, orgID, endpointID, nativeSessionID, strings.TrimSpace(product),
		strings.TrimSpace(osUserID), strings.TrimSpace(agentInstanceID))
	if err != nil {
		return "", err
	}
	defer rows.Close()

	type candidate struct {
		id            string
		endpointMatch bool
		productMatch  bool
		osUserMatch   bool
		instanceMatch bool
		lastEventAt   time.Time
	}
	var candidates []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.id, &c.endpointMatch, &c.productMatch,
			&c.osUserMatch, &c.instanceMatch, &c.lastEventAt); err != nil {
			return "", err
		}
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if len(candidates) == 0 {
		return "", nil
	}
	if len(candidates) > 1 {
		a, b := candidates[0], candidates[1]
		if a.endpointMatch == b.endpointMatch && a.productMatch == b.productMatch &&
			a.osUserMatch == b.osUserMatch && a.instanceMatch == b.instanceMatch &&
			a.lastEventAt.Equal(b.lastEventAt) {
			return "", errNativeSessionAmbiguous
		}
	}
	return candidates[0].id, nil
}

// canonicalJudgmentSession returns the internal session id to persist for a
// judgment. An internal id already visible in orgID is returned unchanged. A
// non-internal (native) id is resolved deterministically; when it cannot be
// resolved the caller keeps its original value and no alert is created.
func (s *Store) canonicalJudgmentSession(ctx context.Context, q aiAlertQuerier, orgID, sessionID, endpointID string) (string, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return "", nil
	}
	var exists bool
	if err := q.QueryRow(ctx, `
SELECT EXISTS (
  SELECT 1 FROM agent_sessions WHERE organization_id = $1 AND id::text = $2
)`, orgID, sessionID).Scan(&exists); err != nil {
		return "", err
	}
	if exists {
		return sessionID, nil
	}
	// An internal-shaped id that is not visible in this organization is never
	// reinterpreted as a native session: that would cross tenant scope.
	if looksLikeInternalUUID(sessionID) {
		return "", nil
	}
	resolved, err := s.resolveNativeSession(ctx, q, orgID, endpointID, "", "", "", sessionID)
	if errors.Is(err, errNativeSessionAmbiguous) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return resolved, nil
}

// looksLikeInternalUUID accepts the canonical 8-4-4-4-12 hex form without
// pulling in an extra dependency. It only decides whether an id claims to be
// an internal agent_sessions id; existence is verified by a query.
func looksLikeInternalUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for i, r := range value {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
				return false
			}
		}
	}
	return true
}

// upsertAIAlert turns a risk-bearing continuous judgment into a persistent,
// deduplicated alert. It is intentionally limited to judgments without a rule
// id: rule hits no longer create alerts, and rule-backed judgments stay as
// policy-decision execution evidence. Shadow judgments still produce an alert
// (the judgment carries the shadow flag); they never claim an actual block.
// Publication and the alert identity are owned by publication.Decide so every
// caller applies the same gate and key format.
func (s *Store) upsertAIAlert(ctx context.Context, q aiAlertQuerier, j judgment.Judgment) (string, error) {
	sessionID := strings.TrimSpace(j.SessionID)
	if strings.TrimSpace(j.AlertID) != "" || sessionID == "" {
		return "", nil
	}
	if strings.TrimSpace(j.RuleID) != "" {
		return "", nil
	}
	projection := publication.Decide(publication.Input{
		SessionID: j.SessionID, Lane: publication.LaneDetection,
		Categories: j.Categories, ControlPoint: j.ControlPoint,
		ExperimentID: j.ExperimentID, Arm: j.Arm, Shadow: j.Shadow,
		Verdict: string(j.Verdict), Status: string(j.Status),
		ExperimentSuppressed: judgment.AlertSuppressedReason(j) != "",
	})
	if !projection.Publish {
		switch projection.SuppressedReason {
		case "control_no_alert", "experiment_projection_suppressed":
			slog.Warn("AI 告警按实验投影抑制",
				"no_alert_reason", projection.SuppressedReason,
				"organization_id", j.OrganizationID,
				"experiment_id", j.ExperimentID,
				"arm", j.Arm)
		}
		return "", nil
	}
	loaded, found, err := s.alertScopeForSession(ctx, q, j.OrganizationID, sessionID)
	if err != nil {
		return "", err
	}
	if !found && !looksLikeInternalUUID(sessionID) {
		// Second fallback: older callers may still carry the product-native
		// session. Resolve it inside the same organization; never guess among
		// multiple equally-ranked rows.
		resolved, resolveErr := s.resolveNativeSession(ctx, q, j.OrganizationID, j.EndpointID, "", "", "", sessionID)
		switch {
		case errors.Is(resolveErr, errNativeSessionAmbiguous):
			slog.Warn("AI 告警跳过：原生会话匹配到多个内部会话",
				"no_alert_reason", "native_session_ambiguous",
				"organization_id", j.OrganizationID, "endpoint_id", j.EndpointID)
			return "", nil
		case resolveErr != nil:
			return "", resolveErr
		case resolved == "":
			slog.Warn("AI 告警跳过：原生会话未解析到内部 ID",
				"no_alert_reason", "native_session_unresolved",
				"organization_id", j.OrganizationID, "endpoint_id", j.EndpointID)
			return "", nil
		default:
			sessionID = resolved
			j.SessionID = resolved
			loaded, found, err = s.alertScopeForSession(ctx, q, j.OrganizationID, sessionID)
			if err != nil {
				return "", err
			}
		}
	}
	if !found {
		return "", nil
	}
	scope := runtime.AlertScope{
		EndpointID:       loaded.EndpointID,
		SessionID:        loaded.NativeSessionID,
		RuntimeSessionID: sessionID,
		AgentProduct:     loaded.AgentProduct,
		AgentInstanceID:  loaded.AgentInstanceID,
		OSUserID:         loaded.OSUserID,
	}

	severity := aiAlertSeverity(j)
	// Category order follows model output; sorting keeps the alert display and
	// identity stable when the same family set returns in a different order.
	categories := append([]string(nil), j.Categories...)
	sort.Strings(categories)
	category := "ai.context"
	if len(categories) > 0 && strings.TrimSpace(categories[0]) != "" {
		category = strings.TrimSpace(categories[0])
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
	// Recompute after native-session resolution so the key always uses the
	// internal session id, matching the scope that will be stored.
	projection = publication.Decide(publication.Input{
		SessionID: j.SessionID, Lane: publication.LaneDetection,
		Categories: j.Categories, ControlPoint: j.ControlPoint,
		ExperimentID: j.ExperimentID, Arm: j.Arm, Shadow: j.Shadow,
		Verdict: string(j.Verdict), Status: string(j.Status),
		ExperimentSuppressed: judgment.AlertSuppressedReason(j) != "",
	})
	key := projection.AlertKey
	alert := runtime.Alert{
		OrganizationID:      j.OrganizationID,
		DedupKey:            key,
		ProtectionID:        aiAlertProtectionID,
		DetectionName:       name,
		AggregationVersion:  projection.AggregationVersion,
		DetectionKey:        key,
		ExperimentID:        j.ExperimentID,
		Arm:                 j.Arm,
		Shadow:              j.Shadow,
		PeakSeverity:        severity,
		FirstDetectionName:  name,
		LatestDetectionName: name,
		LatestJudgmentID:    j.ID,
		Severity:            severity,
		Category:            category,
		ControlPoint:        j.ControlPoint,
		DecisionAction:      "would_block",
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
	if j.Confidence > 0 && j.Confidence < 0.6 && severityRankAI(severity) > severityRankAI("medium") {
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
