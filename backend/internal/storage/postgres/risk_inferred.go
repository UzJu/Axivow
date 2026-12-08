package postgres

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

var _ inventory.InferredAssetRiskStore = (*Store)(nil)

const (
	// Runtime alerts and sensitive events are evidence, not asset-level verdicts.
	limitationSensitiveNotAssetRisk = "敏感事件命中只说明事件包含敏感数据；该来源为会话级推断，不等于资产存在漏洞或风险等级。"
	limitationSessionInference      = "按会话 + 端点推断：同一会话内其他资产的运行时证据可能被计入，需结合会话上下文复核。"
	limitationSkillAmbiguous        = "同名 Skill 资产存在多个候选，或事件产品与资产产品无法同时确认；未把运行时证据归属到该资产。"
	limitationSkillNotObserved      = "该 Skill 资产未在同端点观测到安装状态（state=observed），无法推断运行时证据归属。"
	limitationUnknownSeverity       = "部分告警严重度为空或无法识别，等级按 unknown 处理而非 none。"
)

// inferredAssetMeta is the minimal asset identity needed for inference.
type inferredAssetMeta struct {
	ID      string
	Type    inventory.AssetType
	Name    string
	Product string
}

// ListInferredAssetRisks aggregates runtime evidence for the requested assets.
// Directly stored asset ids are read from the event/alert columns; Skill assets
// without a direct link fall back to the same name + endpoint + product rules
// used at ingestion, resolving through agent_sessions to alerts and DLP events.
// All queries are organization-scoped and batched; no per-asset query loops.
func (s *Store) ListInferredAssetRisks(ctx context.Context, orgID string, assetIDs []string) (map[string][]inventory.AssetRiskSourceSummary, error) {
	result := make(map[string][]inventory.AssetRiskSourceSummary)
	ids := dedupeStrings(assetIDs)
	if len(ids) == 0 {
		return result, nil
	}
	assets, err := s.loadInferredAssets(ctx, orgID, ids)
	if err != nil {
		return nil, err
	}
	if len(assets) == 0 {
		return result, nil
	}

	directAlerts, err := s.directRuntimeAlertSummaries(ctx, orgID, ids)
	if err != nil {
		return nil, err
	}
	directSensitive, err := s.directSensitiveSummaries(ctx, orgID, ids)
	if err != nil {
		return nil, err
	}
	for id := range assets {
		if summary, ok := directAlerts[id]; ok {
			result[id] = append(result[id], summary)
		}
		if summary, ok := directSensitive[id]; ok {
			result[id] = append(result[id], summary)
		}
	}

	var needAlerts, needSensitive []string
	for id, asset := range assets {
		if asset.Type != inventory.AssetTypeSkill {
			continue
		}
		if _, ok := directAlerts[id]; !ok {
			needAlerts = append(needAlerts, id)
		}
		if _, ok := directSensitive[id]; !ok {
			needSensitive = append(needSensitive, id)
		}
	}
	if len(needAlerts) == 0 && len(needSensitive) == 0 {
		return result, nil
	}
	inferred, err := s.inferSkillRuntimeRisks(ctx, orgID, assets, needAlerts, needSensitive)
	if err != nil {
		return nil, err
	}
	for id, summaries := range inferred {
		result[id] = append(result[id], summaries...)
	}
	return result, nil
}

// loadInferredAssets loads the requested assets that belong to the organization.
func (s *Store) loadInferredAssets(ctx context.Context, orgID string, ids []string) (map[string]inferredAssetMeta, error) {
	// 资产 id 来自 assets.id（UUID），按 uuid[] 绑定才能命中 (organization_id,
	// asset_id, ...) 索引；id::text = ANY 会阻止索引。
	rows, err := s.pool.Query(ctx, `
SELECT id::text, asset_type, name, agent_product
FROM assets
WHERE organization_id = $1 AND id = ANY($2::uuid[])`, orgID, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	assets := make(map[string]inferredAssetMeta, len(ids))
	for rows.Next() {
		var meta inferredAssetMeta
		if err := rows.Scan(&meta.ID, &meta.Type, &meta.Name, &meta.Product); err != nil {
			return nil, err
		}
		assets[meta.ID] = meta
	}
	return assets, rows.Err()
}

// directRuntimeAlertSummaries aggregates alerts already linked by asset_id.
// Closed-as-clean dispositions (false_positive, resolved) never count as risk.
func (s *Store) directRuntimeAlertSummaries(ctx context.Context, orgID string, ids []string) (map[string]inventory.AssetRiskSourceSummary, error) {
	rows, err := s.pool.Query(ctx, `
SELECT asset_id::text, count(*),
       count(*) FILTER (WHERE lower(severity) = 'critical'),
       count(*) FILTER (WHERE lower(severity) = 'high'),
       count(*) FILTER (WHERE lower(severity) = 'medium'),
       count(*) FILTER (WHERE lower(severity) = 'low'),
       count(*) FILTER (WHERE lower(severity) = 'info'),
       count(*) FILTER (WHERE lower(severity) NOT IN ('critical', 'high', 'medium', 'low', 'info')),
       max(last_seen)
FROM runtime_alerts
WHERE organization_id = $1 AND asset_id = ANY($2::uuid[])
  AND status NOT IN ('false_positive', 'resolved')
GROUP BY asset_id`, orgID, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]inventory.AssetRiskSourceSummary)
	for rows.Next() {
		var assetID string
		var summary inventory.AssetRiskSourceSummary
		var count, unknown int64
		var critical, high, medium, low, info int64
		var lastSeen time.Time
		if err := rows.Scan(&assetID, &count,
			&critical, &high, &medium, &low, &info, &unknown, &lastSeen); err != nil {
			return nil, err
		}
		summary.Source = inventory.RiskSourceRuntimeAlerts
		summary.AlertCount = int(count)
		summary.BySeverity = inventory.SeverityCounts{
			Critical: int(critical), High: int(high), Medium: int(medium),
			Low: int(low), Info: int(info),
		}
		summary.RiskLevel = summary.BySeverity.Level()
		summary.LastSeenAt = timePtr(lastSeen)
		summary.LinkBasis = inventory.RiskLinkAssetID
		summary.Inferred = false
		summary.Limitations = []string{}
		if unknown > 0 {
			summary.RiskLevel = inventory.RiskLevelUnknown
			summary.Limitations = append(summary.Limitations, limitationUnknownSeverity)
		}
		out[assetID] = summary
	}
	return out, rows.Err()
}

// directSensitiveSummaries aggregates DLP-tagged events already linked by
// asset_id. A DLP hit is not a vulnerability rating, so the level stays info.
func (s *Store) directSensitiveSummaries(ctx context.Context, orgID string, ids []string) (map[string]inventory.AssetRiskSourceSummary, error) {
	rows, err := s.pool.Query(ctx, `
SELECT asset_id::text, count(*), max(observed_at)
FROM runtime_events
WHERE organization_id = $1 AND asset_id = ANY($2::uuid[])
  AND normalized_fields ? '_axivow_dlp'
GROUP BY asset_id`, orgID, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]inventory.AssetRiskSourceSummary)
	for rows.Next() {
		var assetID string
		var count int64
		var lastSeen time.Time
		if err := rows.Scan(&assetID, &count, &lastSeen); err != nil {
			return nil, err
		}
		out[assetID] = sensitiveSummary(int(count), lastSeen, inventory.RiskLinkAssetID, false)
	}
	return out, rows.Err()
}

func sensitiveSummary(eventCount int, lastSeen time.Time, basis inventory.RiskLinkBasis, inferred bool) inventory.AssetRiskSourceSummary {
	limitations := []string{limitationSensitiveNotAssetRisk}
	if inferred {
		limitations = append(limitations, limitationSessionInference)
	}
	return inventory.AssetRiskSourceSummary{
		Source:      inventory.RiskSourceSensitive,
		RiskLevel:   inventory.RiskLevelInfo,
		EventCount:  eventCount,
		BySeverity:  inventory.SeverityCounts{Info: eventCount},
		LastSeenAt:  timePtr(lastSeen),
		LinkBasis:   basis,
		Inferred:    inferred,
		Limitations: limitations,
	}
}

// inferSkillRuntimeRisks links Skill invocations to their observed asset and
// then aggregates alerts/DLP evidence from the resolved runtime sessions.
func (s *Store) inferSkillRuntimeRisks(ctx context.Context, orgID string, assets map[string]inferredAssetMeta, needAlerts, needSensitive []string) (map[string][]inventory.AssetRiskSourceSummary, error) {
	wantAlerts := stringSet(needAlerts)
	wantSensitive := stringSet(needSensitive)
	targets := make(map[string]inferredAssetMeta)
	for id := range wantAlerts {
		targets[id] = assets[id]
	}
	for id := range wantSensitive {
		targets[id] = assets[id]
	}

	observed, err := s.skillObservedEndpoints(ctx, orgID, mapKeys(targets))
	if err != nil {
		return nil, err
	}
	endpointSet := map[string]struct{}{}
	nameSet := map[string]struct{}{}
	for id, meta := range targets {
		nameSet[meta.Name] = struct{}{}
		for endpointID := range observed[id] {
			endpointSet[endpointID] = struct{}{}
		}
	}
	endpointIDs := mapKeys(endpointSet)
	names := mapKeys(nameSet)

	candidates, err := s.skillCandidatesOnEndpoints(ctx, orgID, endpointIDs, names)
	if err != nil {
		return nil, err
	}
	ambiguousAssets := map[string]struct{}{}
	assetSessions := map[string]map[string]struct{}{}
	if len(endpointIDs) > 0 && len(names) > 0 {
		if err := s.scanSkillInvocations(ctx, orgID, endpointIDs, names, targets, candidates, ambiguousAssets, assetSessions); err != nil {
			return nil, err
		}
	}

	// Resolve limitation-only outcomes for assets that cannot be attributed.
	out := make(map[string][]inventory.AssetRiskSourceSummary)
	addLimitation := func(assetID, reason string) {
		if _, ok := wantAlerts[assetID]; ok {
			out[assetID] = append(out[assetID], inventory.AssetRiskSourceSummary{
				Source: inventory.RiskSourceRuntimeAlerts, RiskLevel: inventory.RiskLevelUnknown,
				AssessmentState: inventory.AssessmentStateUnknown,
				LinkBasis:       inventory.RiskLinkNone, Inferred: true, Limitations: []string{reason},
			})
		}
		if _, ok := wantSensitive[assetID]; ok {
			out[assetID] = append(out[assetID], inventory.AssetRiskSourceSummary{
				Source: inventory.RiskSourceSensitive, RiskLevel: inventory.RiskLevelUnknown,
				AssessmentState: inventory.AssessmentStateUnknown,
				LinkBasis:       inventory.RiskLinkNone, Inferred: true, Limitations: []string{reason},
			})
		}
	}

	// Only assets with at least one linked session need evidence aggregation.
	// Candidates outside the requested set are discarded here.
	linked := map[string]map[string]struct{}{}
	for assetID, sessions := range assetSessions {
		if _, requested := targets[assetID]; !requested {
			continue
		}
		if len(sessions) == 0 {
			continue
		}
		linked[assetID] = sessions
	}
	for assetID := range targets {
		if len(observed[assetID]) == 0 {
			delete(linked, assetID)
			addLimitation(assetID, limitationSkillNotObserved)
			continue
		}
		if _, bad := ambiguousAssets[assetID]; bad {
			delete(linked, assetID)
			addLimitation(assetID, limitationSkillAmbiguous)
			continue
		}
		if len(linked[assetID]) == 0 {
			continue // 已观测该资产、但没有可归属的运行时调用：不是缺口。
		}
	}

	if len(linked) == 0 {
		return out, nil
	}
	sessionIDs := map[string]struct{}{}
	assetsBySession := map[string][]string{}
	for assetID, sessions := range linked {
		for sessionID := range sessions {
			sessionIDs[sessionID] = struct{}{}
			assetsBySession[sessionID] = append(assetsBySession[sessionID], assetID)
		}
	}
	refs, err := s.inferredSessionRefs(ctx, orgID, mapKeys(sessionIDs))
	if err != nil {
		return nil, err
	}

	if len(wantAlerts) > 0 {
		if err := s.attachInferredAlerts(ctx, orgID, refs, assetsBySession, out); err != nil {
			return nil, err
		}
	}
	if len(wantSensitive) > 0 {
		if err := s.attachInferredSensitive(ctx, orgID, mapKeys(sessionIDs), assetsBySession, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// skillObservedEndpoints returns the endpoints where each target asset is
// currently observed (state='observed').
func (s *Store) skillObservedEndpoints(ctx context.Context, orgID string, assetIDs []string) (map[string]map[string]struct{}, error) {
	rows, err := s.pool.Query(ctx, `
SELECT o.asset_id::text, o.endpoint_id::text
FROM endpoint_asset_observations o
WHERE o.organization_id = $1 AND o.asset_id = ANY($2::uuid[]) AND o.state = 'observed'`, orgID, assetIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]map[string]struct{})
	for rows.Next() {
		var assetID, endpointID string
		if err := rows.Scan(&assetID, &endpointID); err != nil {
			return nil, err
		}
		if out[assetID] == nil {
			out[assetID] = map[string]struct{}{}
		}
		out[assetID][endpointID] = struct{}{}
	}
	return out, rows.Err()
}

// skillCandidate is one same-name Skill asset observed on an endpoint.
type skillCandidate struct {
	AssetID string
	Product string
}

// skillCandidatesOnEndpoints returns every same-name Skill asset observed on
// the relevant endpoints, so ambiguity across assets outside the request is
// still visible.
func (s *Store) skillCandidatesOnEndpoints(ctx context.Context, orgID string, endpointIDs, names []string) (map[string][]skillCandidate, error) {
	rows, err := s.pool.Query(ctx, `
SELECT DISTINCT a.id::text, a.name, o.endpoint_id::text,
       COALESCE(NULLIF(o.agent_product, ''), a.agent_product)
FROM assets a
JOIN endpoint_asset_observations o
  ON o.asset_id = a.id AND o.organization_id = a.organization_id
WHERE a.organization_id = $1 AND a.asset_type = 'skill'
  AND a.name = ANY($2) AND o.endpoint_id = ANY($3::uuid[]) AND o.state = 'observed'`,
		orgID, names, endpointIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string][]skillCandidate)
	for rows.Next() {
		var assetID, name, endpointID, product string
		if err := rows.Scan(&assetID, &name, &endpointID, &product); err != nil {
			return nil, err
		}
		key := endpointID + "\x00" + name
		out[key] = append(out[key], skillCandidate{AssetID: assetID, Product: product})
	}
	return out, rows.Err()
}

// scanSkillInvocations joins PreToolUse Skill calls to unique candidates on the
// same endpoint and records the resulting runtime sessions. Multiple compatible
// candidates mark every target candidate ambiguous instead of picking one.
func (s *Store) scanSkillInvocations(ctx context.Context, orgID string, endpointIDs, names []string, targets map[string]inferredAssetMeta, candidates map[string][]skillCandidate, ambiguousAssets map[string]struct{}, assetSessions map[string]map[string]struct{}) error {
	rows, err := s.pool.Query(ctx, `
SELECT DISTINCT ev.endpoint_id::text, ev.agent_product,
       ev.normalized_fields->'tool_input'->>'skill' AS skill,
       ev.session_id::text
FROM runtime_events ev
WHERE ev.organization_id = $1
  AND ev.endpoint_id = ANY($2::uuid[])
  AND ev.native_event_name = 'PreToolUse'
  AND ev.normalized_fields->>'tool_name' = 'Skill'
  AND ev.session_id IS NOT NULL
  AND COALESCE(ev.normalized_fields->'tool_input'->>'skill', '') = ANY($3)`,
		orgID, endpointIDs, names)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var endpointID, product, skill, sessionID string
		if err := rows.Scan(&endpointID, &product, &skill, &sessionID); err != nil {
			return err
		}
		candidateKey := endpointID + "\x00" + skill
		compatible := make([]skillCandidate, 0, len(candidates[candidateKey]))
		for _, candidate := range candidates[candidateKey] {
			if product == "" || candidate.Product == "" || candidate.Product == product {
				compatible = append(compatible, candidate)
			}
		}
		switch len(compatible) {
		case 1:
			assetID := compatible[0].AssetID
			if assetSessions[assetID] == nil {
				assetSessions[assetID] = map[string]struct{}{}
			}
			assetSessions[assetID][sessionID] = struct{}{}
		default:
			if len(compatible) > 1 {
				for _, candidate := range compatible {
					if _, ok := targets[candidate.AssetID]; ok {
						ambiguousAssets[candidate.AssetID] = struct{}{}
					}
				}
			}
		}
	}
	return rows.Err()
}

// inferredSessionRef is the runtime session used to look up alerts. The native
// session id + endpoint pair is the fallback key for uncorrelated alerts.
type inferredSessionRef struct {
	ID         string
	EndpointID string
	NativeID   string
}

func (s *Store) inferredSessionRefs(ctx context.Context, orgID string, sessionIDs []string) (map[string]inferredSessionRef, error) {
	rows, err := s.pool.Query(ctx, `
SELECT id::text, endpoint_id::text, COALESCE(native_session_id, '')
FROM agent_sessions
WHERE organization_id = $1 AND id = ANY($2::uuid[])`, orgID, sessionIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]inferredSessionRef, len(sessionIDs))
	for rows.Next() {
		var ref inferredSessionRef
		if err := rows.Scan(&ref.ID, &ref.EndpointID, &ref.NativeID); err != nil {
			return nil, err
		}
		out[ref.ID] = ref
	}
	return out, rows.Err()
}

// attachInferredAlerts aggregates alerts in the linked sessions. An alert is
// counted at most once per asset even when it matches both the internal session
// id and the native session fallback.
func (s *Store) attachInferredAlerts(ctx context.Context, orgID string, refs map[string]inferredSessionRef, assetsBySession map[string][]string, out map[string][]inventory.AssetRiskSourceSummary) error {
	sessionIDs := make([]string, 0, len(refs))
	nativeIDs := make([]string, 0, len(refs))
	endpointIDs := make([]string, 0, len(refs))
	nativeKey := map[string][]string{} // native+endpoint -> internal session ids
	for id, ref := range refs {
		sessionIDs = append(sessionIDs, id)
		if ref.NativeID == "" {
			continue
		}
		nativeIDs = append(nativeIDs, ref.NativeID)
		endpointIDs = append(endpointIDs, ref.EndpointID)
		key := ref.NativeID + "\x00" + ref.EndpointID
		nativeKey[key] = append(nativeKey[key], id)
	}
	if len(sessionIDs) == 0 {
		return nil
	}

	rows, err := s.pool.Query(ctx, `
SELECT id::text,
       COALESCE(scope->>'runtime_session_id', ''),
       COALESCE(scope->>'session_id', ''),
       COALESCE(scope->>'endpoint_id', ''),
       lower(severity), last_seen
FROM runtime_alerts
WHERE organization_id = $1
  AND status NOT IN ('false_positive', 'resolved')
  AND ((scope->>'runtime_session_id') = ANY($2)
       OR ((scope->>'session_id') <> '' AND (scope->>'session_id') = ANY($3)
           AND (scope->>'endpoint_id') = ANY($4)))`,
		orgID, sessionIDs, nativeIDs, endpointIDs)
	if err != nil {
		return err
	}
	defer rows.Close()

	type alertAgg struct {
		count        int
		bySeverity   inventory.SeverityCounts
		lastSeen     time.Time
		unknownLevel bool
	}
	aggs := map[string]*alertAgg{}
	counted := map[string]map[string]struct{}{} // asset -> alert ids
	record := func(assetID, alertID, severity string, lastSeen time.Time) {
		if counted[assetID] == nil {
			counted[assetID] = map[string]struct{}{}
		}
		if _, ok := counted[assetID][alertID]; ok {
			return
		}
		counted[assetID][alertID] = struct{}{}
		agg := aggs[assetID]
		if agg == nil {
			agg = &alertAgg{}
			aggs[assetID] = agg
		}
		agg.count++
		if severityKnown(severity) {
			agg.bySeverity.Add(severity)
		} else {
			agg.unknownLevel = true
		}
		if lastSeen.After(agg.lastSeen) {
			agg.lastSeen = lastSeen
		}
	}

	for rows.Next() {
		var alertID, runtimeSessionID, nativeID, endpointID, severity string
		var lastSeen time.Time
		if err := rows.Scan(&alertID, &runtimeSessionID, &nativeID, &endpointID, &severity, &lastSeen); err != nil {
			return err
		}
		resolved := map[string]struct{}{}
		if runtimeSessionID != "" {
			if _, ok := refs[runtimeSessionID]; ok {
				resolved[runtimeSessionID] = struct{}{}
			}
		} else if nativeID != "" {
			for _, id := range nativeKey[nativeID+"\x00"+endpointID] {
				resolved[id] = struct{}{}
			}
		}
		for sessionID := range resolved {
			for _, assetID := range assetsBySession[sessionID] {
				record(assetID, alertID, severity, lastSeen)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for assetID, agg := range aggs {
		summary := inventory.AssetRiskSourceSummary{
			Source:      inventory.RiskSourceRuntimeAlerts,
			RiskLevel:   agg.bySeverity.Level(),
			AlertCount:  agg.count,
			BySeverity:  agg.bySeverity,
			LastSeenAt:  timePtr(agg.lastSeen),
			LinkBasis:   inventory.RiskLinkSessionEndpoint,
			Inferred:    true,
			Limitations: []string{limitationSessionInference},
		}
		if agg.unknownLevel || (agg.count > 0 && summary.RiskLevel == inventory.RiskLevelNone) {
			summary.RiskLevel = inventory.RiskLevelUnknown
			summary.Limitations = append(summary.Limitations, limitationUnknownSeverity)
		}
		out[assetID] = append(out[assetID], summary)
	}
	return nil
}

// attachInferredSensitive aggregates DLP-tagged events in linked sessions.
func (s *Store) attachInferredSensitive(ctx context.Context, orgID string, sessionIDs []string, assetsBySession map[string][]string, out map[string][]inventory.AssetRiskSourceSummary) error {
	if len(sessionIDs) == 0 {
		return nil
	}
	rows, err := s.pool.Query(ctx, `
SELECT session_id::text, count(*), max(observed_at)
FROM runtime_events
WHERE organization_id = $1 AND session_id = ANY($2::uuid[])
  AND normalized_fields ? '_axivow_dlp'
GROUP BY session_id`, orgID, sessionIDs)
	if err != nil {
		return err
	}
	defer rows.Close()

	type eventAgg struct {
		count    int
		lastSeen time.Time
	}
	aggs := map[string]*eventAgg{}
	for rows.Next() {
		var sessionID string
		var count int64
		var lastSeen time.Time
		if err := rows.Scan(&sessionID, &count, &lastSeen); err != nil {
			return err
		}
		for _, assetID := range assetsBySession[sessionID] {
			agg := aggs[assetID]
			if agg == nil {
				agg = &eventAgg{}
				aggs[assetID] = agg
			}
			agg.count += int(count)
			if lastSeen.After(agg.lastSeen) {
				agg.lastSeen = lastSeen
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	assetIDs := make([]string, 0, len(aggs))
	for assetID := range aggs {
		assetIDs = append(assetIDs, assetID)
	}
	sort.Strings(assetIDs)
	for _, assetID := range assetIDs {
		agg := aggs[assetID]
		out[assetID] = append(out[assetID], sensitiveSummary(agg.count, agg.lastSeen, inventory.RiskLinkSessionEndpoint, true))
	}
	return nil
}

func stringSet(values []string) map[string]struct{} {
	out := make(map[string]struct{}, len(values))
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			out[value] = struct{}{}
		}
	}
	return out
}

func dedupeStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}

func mapKeys[V any](values map[string]V) []string {
	out := make([]string, 0, len(values))
	for key := range values {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

func timePtr(value time.Time) *time.Time {
	return &value
}

func severityKnown(severity string) bool {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "critical", "high", "medium", "low", "info":
		return true
	default:
		return false
	}
}
