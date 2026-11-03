package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

var _ inventory.AssetRiskStore = (*Store)(nil)

// riskFindingAggregate is the per-asset rollup of stored assessment findings.
// Coverage gaps are counted separately and never enter findingCount or
// bySeverity, so an incomplete check cannot be rendered as a risk finding.
type riskFindingAggregate struct {
	findingCount     int
	openFindingCount int
	coverageGapCount int
	bySeverity       inventory.SeverityCounts
	lastSeenAt       *time.Time
}

// riskAssessmentRun is the newest assessment run for an asset plus whether the
// newest asset version has a run of its own. The distinction drives the
// latest_version_not_assessed limitation without hiding older evidence.
type riskAssessmentRun struct {
	hasVersion            bool
	latestVersionAssessed bool
	state                 string
	lastAssessedAt        *time.Time
}

// ListAssetRiskSummaries aggregates the directly keyed risk sources (Skill
// findings and MCP configuration/catalogue risk) for the requested assets.
// Assets outside the organization or not found are omitted; the order follows
// assetIDs. Runtime sources are evidence-linked and are merged by the HTTP
// layer through inventory.InferredAssetRiskStore.
func (s *Store) ListAssetRiskSummaries(ctx context.Context, orgID string, assetIDs []string) ([]inventory.AssetRiskSummary, error) {
	if len(assetIDs) == 0 {
		return []inventory.AssetRiskSummary{}, nil
	}
	assets, err := s.riskSummaryAssets(ctx, orgID, assetIDs)
	if err != nil {
		return nil, err
	}
	skillIDs := make([]string, 0, len(assets))
	mcpIDs := make([]string, 0, len(assets))
	for _, id := range assetIDs {
		asset, ok := assets[id]
		if !ok {
			continue
		}
		switch asset.AssetType {
		case inventory.AssetTypeSkill:
			skillIDs = append(skillIDs, id)
		case inventory.AssetTypeMCPServer:
			mcpIDs = append(mcpIDs, id)
		}
	}

	findings, err := s.riskSummarySkillFindings(ctx, orgID, skillIDs)
	if err != nil {
		return nil, err
	}
	runs, err := s.riskSummaryAssessmentRuns(ctx, orgID, skillIDs)
	if err != nil {
		return nil, err
	}
	servers, err := s.riskSummaryMCPServers(ctx, orgID, mcpIDs)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(servers))
	for _, server := range servers {
		if server.Name != "" {
			names = append(names, server.Name)
		}
	}
	tools, err := s.listMCPRiskTools(ctx, orgID, names)
	if err != nil {
		return nil, err
	}
	toolsByServer := make(map[string][]inventory.MCPToolSummary, len(servers))
	for _, tool := range tools {
		toolsByServer[tool.Server] = append(toolsByServer[tool.Server], tool)
	}

	now := time.Now().UTC()
	out := make([]inventory.AssetRiskSummary, 0, len(assets))
	for _, id := range assetIDs {
		asset, ok := assets[id]
		if !ok {
			continue
		}
		switch asset.AssetType {
		case inventory.AssetTypeSkill:
			asset.Sources = append(asset.Sources, skillFindingsRiskSource(findings[id], runs[id]))
		case inventory.AssetTypeMCPServer:
			server, observed := servers[id]
			if observed {
				asset.Sources = append(asset.Sources, mcpConfigRiskSource(server, toolsByServer[server.Name], now))
			} else {
				asset.Sources = append(asset.Sources, mcpConfigUnobservedRiskSource())
			}
		}
		out = append(out, asset)
	}
	return out, nil
}

func (s *Store) riskSummaryAssets(ctx context.Context, orgID string, assetIDs []string) (map[string]inventory.AssetRiskSummary, error) {
	rows, err := s.pool.Query(ctx, `
SELECT id::text, asset_type, name, agent_product
FROM assets
WHERE organization_id = $1 AND id = ANY($2::uuid[])`, orgID, assetIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]inventory.AssetRiskSummary, len(assetIDs))
	for rows.Next() {
		item := inventory.AssetRiskSummary{
			RiskState:           inventory.RiskStateUnknown,
			RiskLevel:           inventory.RiskLevelUnknown,
			Sources:             []inventory.AssetRiskSourceSummary{},
			UnauthorizedSources: []inventory.RiskSource{},
			Limitations:         []string{},
		}
		if err := rows.Scan(&item.AssetID, &item.AssetType, &item.Name, &item.AgentProduct); err != nil {
			return nil, err
		}
		out[item.AssetID] = item
	}
	return out, rows.Err()
}

func (s *Store) riskSummarySkillFindings(ctx context.Context, orgID string, assetIDs []string) (map[string]riskFindingAggregate, error) {
	out := make(map[string]riskFindingAggregate, len(assetIDs))
	if len(assetIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
SELECT asset_id::text,
  count(*) FILTER (WHERE category NOT LIKE 'coverage.%' AND state NOT IN ('false_positive','resolved'))::int,
  count(*) FILTER (WHERE category NOT LIKE 'coverage.%' AND state = 'open')::int,
  count(*) FILTER (WHERE category LIKE 'coverage.%')::int,
  count(*) FILTER (WHERE category NOT LIKE 'coverage.%' AND state NOT IN ('false_positive','resolved') AND severity = 'critical')::int,
  count(*) FILTER (WHERE category NOT LIKE 'coverage.%' AND state NOT IN ('false_positive','resolved') AND severity = 'high')::int,
  count(*) FILTER (WHERE category NOT LIKE 'coverage.%' AND state NOT IN ('false_positive','resolved') AND severity = 'medium')::int,
  count(*) FILTER (WHERE category NOT LIKE 'coverage.%' AND state NOT IN ('false_positive','resolved') AND severity = 'low')::int,
  count(*) FILTER (WHERE category NOT LIKE 'coverage.%' AND state NOT IN ('false_positive','resolved') AND severity = 'info')::int,
  max(created_at)
FROM findings
WHERE organization_id = $1 AND asset_id = ANY($2::uuid[])
GROUP BY asset_id`, orgID, assetIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var assetID string
		var agg riskFindingAggregate
		if err := rows.Scan(&assetID,
			&agg.findingCount, &agg.openFindingCount, &agg.coverageGapCount,
			&agg.bySeverity.Critical, &agg.bySeverity.High, &agg.bySeverity.Medium,
			&agg.bySeverity.Low, &agg.bySeverity.Info, &agg.lastSeenAt); err != nil {
			return nil, err
		}
		out[assetID] = agg
	}
	return out, rows.Err()
}

func (s *Store) riskSummaryAssessmentRuns(ctx context.Context, orgID string, assetIDs []string) (map[string]riskAssessmentRun, error) {
	out := make(map[string]riskAssessmentRun, len(assetIDs))
	if len(assetIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
WITH latest_version AS (
  SELECT DISTINCT ON (v.asset_id) v.asset_id, v.id
  FROM asset_versions v
  JOIN assets a ON a.id = v.asset_id AND a.organization_id = v.organization_id
  WHERE v.organization_id = $1 AND v.asset_id = ANY($2::uuid[]) AND a.asset_type = 'skill'
  ORDER BY v.asset_id, v.created_at DESC, v.id DESC
), latest_run AS (
  SELECT DISTINCT ON (v.asset_id) v.asset_id, r.state, r.completed_at
  FROM assessment_runs r
  JOIN asset_versions v ON v.id = r.asset_version_id AND v.organization_id = r.organization_id
  JOIN assets a ON a.id = v.asset_id AND a.organization_id = v.organization_id
  WHERE r.organization_id = $1 AND v.asset_id = ANY($2::uuid[]) AND a.asset_type = 'skill'
  ORDER BY v.asset_id, r.created_at DESC, r.id DESC
)
SELECT lv.asset_id::text,
  EXISTS (
    SELECT 1 FROM assessment_runs current_run
    WHERE current_run.organization_id = $1 AND current_run.asset_version_id = lv.id
  ),
  COALESCE(lr.state, ''),
  lr.completed_at
FROM latest_version lv
LEFT JOIN latest_run lr ON lr.asset_id = lv.asset_id`, orgID, assetIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var assetID string
		run := riskAssessmentRun{hasVersion: true}
		if err := rows.Scan(&assetID, &run.latestVersionAssessed, &run.state, &run.lastAssessedAt); err != nil {
			return nil, err
		}
		out[assetID] = run
	}
	return out, rows.Err()
}

// riskSummaryMCPServers mirrors the catalogue aggregation in ListMCPServers
// but filters one batch of asset ids. Servers without a current observed
// configuration are absent from the result; the caller reports them as not
// assessed instead of inventing configuration findings.
func (s *Store) riskSummaryMCPServers(ctx context.Context, orgID string, assetIDs []string) (map[string]inventory.MCPServerSummary, error) {
	out := make(map[string]inventory.MCPServerSummary, len(assetIDs))
	if len(assetIDs) == 0 {
		return out, nil
	}
	q := fmt.Sprintf(`
SELECT a.id::text, a.name, a.observed, a.approved, a.updated_at,
  count(DISTINCT o.endpoint_id) FILTER (WHERE %[1]s) AS endpoint_count,
  count(DISTINCT o.agent_product) FILTER (WHERE %[1]s AND o.agent_product <> '') AS product_count,
  coalesce(array_agg(DISTINCT o.agent_product) FILTER (WHERE %[1]s AND o.agent_product <> ''), '{}'::text[]) AS products,
  count(*) FILTER (WHERE o.state = 'observed' AND NOT (%[1]s)) AS coverage_count,
  coalesce((array_agg(o.metadata->>'transport' ORDER BY o.last_seen_at DESC) FILTER (WHERE %[1]s))[1], '') AS transport,
  coalesce((array_agg(coalesce(o.metadata->>'command', o.metadata->>'endpoint') ORDER BY o.last_seen_at DESC) FILTER (WHERE %[1]s))[1], '') AS target
FROM assets a
JOIN endpoint_asset_observations o ON o.asset_id = a.id AND o.organization_id = a.organization_id
WHERE a.organization_id = $1 AND a.asset_type = 'mcp_server' AND a.id = ANY($2::uuid[])
GROUP BY a.id, a.name, a.observed, a.approved, a.updated_at
HAVING count(*) FILTER (WHERE %[1]s) > 0`, mcpObservedPredicate)
	rows, err := s.pool.Query(ctx, q, orgID, assetIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item inventory.MCPServerSummary
		if err := rows.Scan(&item.AssetID, &item.Name, &item.Observed, &item.Approved, &item.UpdatedAt,
			&item.EndpointCount, &item.ProductCount, &item.Products, &item.CoverageCount,
			&item.Transport, &item.Target); err != nil {
			return nil, err
		}
		if item.Products == nil {
			item.Products = []string{}
		}
		out[item.AssetID] = item
	}
	return out, rows.Err()
}

// skillFindingsRiskSource projects the stored findings rollup. Older evidence
// stays visible when the newest version has not been assessed; the limitation
// says so instead of dropping the finding counts.
func skillFindingsRiskSource(agg riskFindingAggregate, run riskAssessmentRun) inventory.AssetRiskSourceSummary {
	source := inventory.AssetRiskSourceSummary{
		Source:           inventory.RiskSourceSkillFindings,
		RiskLevel:        inventory.RiskLevelUnknown,
		FindingCount:     agg.findingCount,
		OpenFindingCount: agg.openFindingCount,
		CoverageGapCount: agg.coverageGapCount,
		BySeverity:       agg.bySeverity,
		LastSeenAt:       agg.lastSeenAt,
		AssessmentState:  inventory.AssessmentStateNotRun,
		LinkBasis:        inventory.RiskLinkAssetID,
		Inferred:         false,
		Limitations:      []string{},
	}
	if agg.findingCount > 0 {
		source.RiskLevel = agg.bySeverity.Level()
	}
	if run.hasVersion {
		source.AssessmentState = mapRiskAssessmentState(run.state)
		source.LastAssessedAt = run.lastAssessedAt
		if run.state == "completed" && agg.findingCount == 0 {
			source.RiskLevel = inventory.RiskLevelNone
		}
		if !run.latestVersionAssessed && (agg.findingCount > 0 || agg.coverageGapCount > 0) {
			source.Limitations = append(source.Limitations, "latest_version_not_assessed")
		}
	}
	return source
}

// mcpConfigRiskSource maps AssessMCPServerRisk into the shared source shape.
// The server risk level is reused as assessed; severity buckets come from the
// findings returned by the same pure assessment.
func mcpConfigRiskSource(server inventory.MCPServerSummary, tools []inventory.MCPToolSummary, now time.Time) inventory.AssetRiskSourceSummary {
	risk := inventory.AssessMCPServerRisk(server, tools, now)
	bySeverity := inventory.SeverityCounts{}
	for _, finding := range risk.Findings {
		bySeverity.Add(finding.Severity)
	}
	level := inventory.RiskLevel(risk.RiskLevel)
	if level == "" {
		level = inventory.RiskLevelUnknown
	}
	limitations := risk.Limitations
	if limitations == nil {
		limitations = []string{}
	}
	assessedAt := risk.AssessedAt
	return inventory.AssetRiskSourceSummary{
		Source:          inventory.RiskSourceMCPConfig,
		RiskLevel:       level,
		FindingCount:    risk.FindingCount,
		BySeverity:      bySeverity,
		LastAssessedAt:  &assessedAt,
		AssessmentState: inventory.AssessmentStateCompleted,
		LinkBasis:       inventory.RiskLinkAssetID,
		Inferred:        false,
		Limitations:     limitations,
	}
}

// mcpConfigUnobservedRiskSource reports an MCP asset that currently has no
// observed configuration. It is not "none": no rule ran, so the state is
// not_run/unknown and the limitation says why.
func mcpConfigUnobservedRiskSource() inventory.AssetRiskSourceSummary {
	return inventory.AssetRiskSourceSummary{
		Source:          inventory.RiskSourceMCPConfig,
		RiskLevel:       inventory.RiskLevelUnknown,
		AssessmentState: inventory.AssessmentStateNotRun,
		LinkBasis:       inventory.RiskLinkAssetID,
		Inferred:        false,
		Limitations:     []string{"mcp_config_not_observed"},
	}
}

// mapRiskAssessmentState folds the finer-grained run lifecycle into the
// AssetRiskSourceSummary enum. partial means the run finished without covering
// every stage, so it is inconclusive rather than completed.
func mapRiskAssessmentState(state string) inventory.AssessmentState {
	switch state {
	case "":
		return inventory.AssessmentStateNotRun
	case "queued":
		return inventory.AssessmentStateQueued
	case "static_running", "ai_running", "sandbox_pending", "sandbox_running":
		return inventory.AssessmentStateRunning
	case "completed":
		return inventory.AssessmentStateCompleted
	case "partial", "inconclusive":
		return inventory.AssessmentStateInconclusive
	case "failed":
		return inventory.AssessmentStateFailed
	default:
		return inventory.AssessmentStateUnknown
	}
}
