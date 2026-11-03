package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// assetLink is the resolved asset linkage for one ingested runtime event.
// Source is empty when resolution failed; empty means unknown, whereas
// runtime.AssetLinkSourceNone means "checked and no asset matched".
type assetLink struct {
	AssetID        string
	AssetVersionID string
	Source         string
}

// linkStatus is the outcome of matching event evidence to assets.
type linkStatus int

const (
	linkNone linkStatus = iota
	linkUnique
	linkAmbiguous
)

// assetLinkQuerier is the read surface shared by pgxpool.Pool and pgx.Tx.
type assetLinkQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// nullableID maps an empty asset/version id to SQL NULL so a malformed or empty
// value never fails a uuid cast.
func nullableID(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}

// eventToolFields is the minimal, bounded projection used for asset matching.
// Only tool_name and tool_input.skill are read; all other tool input stays out
// of the matching path.
type eventToolFields struct {
	ToolName string
	Skill    string
}

func parseEventToolFields(raw []byte) (eventToolFields, bool) {
	if len(raw) == 0 {
		return eventToolFields{}, false
	}
	var payload struct {
		ToolName  string          `json:"tool_name"`
		ToolInput json.RawMessage `json:"tool_input"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return eventToolFields{}, false
	}
	out := eventToolFields{ToolName: strings.TrimSpace(payload.ToolName)}
	if len(payload.ToolInput) > 0 {
		var input struct {
			Skill string `json:"skill"`
		}
		if err := json.Unmarshal(payload.ToolInput, &input); err == nil {
			out.Skill = strings.TrimSpace(input.Skill)
		}
	}
	return out, true
}

// parseMCPToolName splits the Claude Code style "<mcp__server__tool>" tool name.
// Names outside that shape are not MCP tool calls and yield ok=false.
func parseMCPToolName(name string) (server, tool string, ok bool) {
	const prefix = "mcp__"
	if !strings.HasPrefix(name, prefix) {
		return "", "", false
	}
	rest := strings.TrimPrefix(name, prefix)
	index := strings.Index(rest, "__")
	if index <= 0 {
		return "", "", false
	}
	server, tool = rest[:index], rest[index+2:]
	if server == "" || tool == "" {
		return "", "", false
	}
	return server, tool, true
}

// pickUniqueSkillAsset reduces observed candidates to one asset. Candidates
// from different assets are ambiguous and must not be assigned arbitrarily.
func pickUniqueSkillAsset(candidates []runtime.SkillAssetCandidate) (string, linkStatus) {
	ids := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		ids = append(ids, candidate.AssetID)
	}
	return pickUniqueID(ids)
}

// pickUniqueID deduplicates ids and reports unique/ambiguous/none.
func pickUniqueID(ids []string) (string, linkStatus) {
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		seen[id] = struct{}{}
	}
	switch len(seen) {
	case 0:
		return "", linkNone
	case 1:
		for id := range seen {
			return id, linkUnique
		}
	}
	return "", linkAmbiguous
}

// pickUniqueVersion returns the only non-empty version id, or "" when there are
// no versions or more than one distinct version.
func pickUniqueVersion(ids []string) string {
	unique := ""
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if unique == "" {
			unique = id
			continue
		}
		if id != unique {
			return ""
		}
	}
	return unique
}

// resolveEventAssetLink resolves and validates asset linkage inside a savepoint
// so a resolution failure (bad data, unexpected query error) can never abort the
// surrounding ingest transaction or the rest of the batch. Logs carry identifiers
// only, never event bodies.
func (s *Store) resolveEventAssetLink(ctx context.Context, tx pgx.Tx, orgID string, e runtime.Event) assetLink {
	if _, err := tx.Exec(ctx, "SAVEPOINT event_asset_link"); err != nil {
		slog.Warn("创建运行时事件资产关联保存点失败",
			"event_id", e.EventID, "endpoint_id", e.EndpointID, "error", err)
		return assetLink{}
	}
	link, err := s.resolveEventAssetLinkInTx(ctx, tx, orgID, e)
	if err != nil {
		if _, rbErr := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT event_asset_link"); rbErr != nil {
			slog.Warn("回滚运行时事件资产关联保存点失败",
				"event_id", e.EventID, "endpoint_id", e.EndpointID, "error", rbErr)
			return assetLink{}
		}
		slog.Warn("运行时事件资产关联解析失败，按未知处理",
			"event_id", e.EventID, "endpoint_id", e.EndpointID, "error", err)
		return assetLink{}
	}
	if _, err := tx.Exec(ctx, "RELEASE SAVEPOINT event_asset_link"); err != nil {
		slog.Warn("释放运行时事件资产关联保存点失败",
			"event_id", e.EventID, "endpoint_id", e.EndpointID, "error", err)
		return assetLink{}
	}
	return link
}

func (s *Store) resolveEventAssetLinkInTx(ctx context.Context, tx pgx.Tx, orgID string, e runtime.Event) (assetLink, error) {
	// 1. Agent-reported linkage wins when the asset belongs to this organization.
	if reported := strings.TrimSpace(e.AssetID); reported != "" {
		var belongs bool
		if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM assets WHERE organization_id = $1 AND id::text = $2)`,
			orgID, reported).Scan(&belongs); err != nil {
			return assetLink{}, err
		}
		if belongs {
			version := ""
			if reportedVersion := strings.TrimSpace(e.AssetVersionID); reportedVersion != "" {
				var versionBelongs bool
				if err := tx.QueryRow(ctx, `
SELECT EXISTS (
  SELECT 1 FROM asset_versions
  WHERE organization_id = $1 AND asset_id::text = $2 AND id::text = $3)`,
					orgID, reported, reportedVersion).Scan(&versionBelongs); err != nil {
					return assetLink{}, err
				}
				if versionBelongs {
					version = reportedVersion
				}
			}
			if version == "" {
				resolved, err := resolveObservedAssetVersion(ctx, tx, orgID, e.EndpointID, reported, e.AgentProduct)
				if err != nil {
					return assetLink{}, err
				}
				version = resolved
			}
			return assetLink{AssetID: reported, AssetVersionID: version, Source: runtime.AssetLinkSourceAgent}, nil
		}
		slog.Warn("Agent 上报的资产不属于当前组织，改由 Backend 解析",
			"event_id", e.EventID, "endpoint_id", e.EndpointID, "asset_id", reported)
	}

	fields, _ := parseEventToolFields(e.NormalizedJSON)

	// 2. Skill invocation: tool_name='Skill' and tool_input.skill == asset name,
	// observed on the same endpoint with a consistent product.
	if fields.ToolName == "Skill" && fields.Skill != "" {
		candidates, err := skillLinkCandidates(ctx, tx, orgID, e.EndpointID, fields.Skill, e.AgentProduct)
		if err != nil {
			return assetLink{}, err
		}
		assetID, status := pickUniqueSkillAsset(candidates)
		switch status {
		case linkUnique:
			version, err := resolveObservedAssetVersion(ctx, tx, orgID, e.EndpointID, assetID, e.AgentProduct)
			if err != nil {
				return assetLink{}, err
			}
			return assetLink{AssetID: assetID, AssetVersionID: version, Source: runtime.AssetLinkSourceBackend}, nil
		case linkAmbiguous:
			return assetLink{Source: runtime.AssetLinkSourceAmbiguous}, nil
		}
	}

	// 3. MCP tool call: mcp__<server>__<tool> resolves to the mcp_tool asset,
	// falling back to the mcp_server asset. Only a unique observation is linked.
	if server, tool, ok := parseMCPToolName(fields.ToolName); ok {
		assetID, status, err := resolveMCPAsset(ctx, tx, orgID, e.EndpointID, server, tool, e.AgentProduct)
		if err != nil {
			return assetLink{}, err
		}
		switch status {
		case linkUnique:
			version, err := resolveObservedAssetVersion(ctx, tx, orgID, e.EndpointID, assetID, e.AgentProduct)
			if err != nil {
				return assetLink{}, err
			}
			return assetLink{AssetID: assetID, AssetVersionID: version, Source: runtime.AssetLinkSourceBackend}, nil
		case linkAmbiguous:
			return assetLink{Source: runtime.AssetLinkSourceAmbiguous}, nil
		}
	}

	// 4. Policy decisions reference the observation they were derived from.
	// That event already carries the resolved asset, so alerts inherit the
	// linkage instead of ending up permanently unattributed.
	if targetID := decisionTargetEventID(e.NormalizedJSON); targetID != "" {
		var assetID, versionID, source string
		err := tx.QueryRow(ctx, `
SELECT COALESCE(asset_id::text, ''), COALESCE(asset_version_id::text, ''), asset_link_source
FROM runtime_events
WHERE organization_id = $1 AND installation_id = $2 AND event_id = $3`,
			orgID, e.InstallationID, targetID).Scan(&assetID, &versionID, &source)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return assetLink{}, err
		}
		if err == nil && assetID != "" {
			return assetLink{AssetID: assetID, AssetVersionID: versionID, Source: runtime.AssetLinkSourceBackend}, nil
		}
	}

	return assetLink{Source: runtime.AssetLinkSourceNone}, nil
}

// decisionTargetEventID extracts target_event_id from a policy decision payload.
func decisionTargetEventID(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var payload struct {
		TargetEventID string `json:"target_event_id"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ""
	}
	return strings.TrimSpace(payload.TargetEventID)
}

// skillLinkCandidates mirrors skill_linkage.go's observedSkillCandidates rules:
// same endpoint, state='observed', exact name, and product equality whenever
// both sides report a product. One row per asset.
func skillLinkCandidates(ctx context.Context, q assetLinkQuerier, orgID, endpointID, name, eventProduct string) ([]runtime.SkillAssetCandidate, error) {
	rows, err := q.Query(ctx, `
SELECT DISTINCT ON (a.id)
       a.id, a.name, COALESCE(v.version, ''), COALESCE(o.source_path, ''),
       COALESCE(NULLIF(o.agent_product, ''), a.agent_product)
FROM assets a
JOIN endpoint_asset_observations o
  ON o.asset_id = a.id AND o.organization_id = a.organization_id
 AND o.endpoint_id::text = $2 AND o.state = 'observed'
LEFT JOIN asset_versions v ON v.id = o.asset_version_id
WHERE a.organization_id = $1 AND a.asset_type = 'skill' AND a.name = $3
  AND ($4 = '' OR COALESCE(NULLIF(o.agent_product, ''), a.agent_product) = ''
       OR COALESCE(NULLIF(o.agent_product, ''), a.agent_product) = $4)
ORDER BY a.id, o.last_seen_at DESC, o.id DESC`, orgID, endpointID, name, eventProduct)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []runtime.SkillAssetCandidate
	for rows.Next() {
		var candidate runtime.SkillAssetCandidate
		if err := rows.Scan(&candidate.AssetID, &candidate.Name, &candidate.Version,
			&candidate.SourcePath, &candidate.AgentProduct); err != nil {
			return nil, err
		}
		out = append(out, candidate)
	}
	return out, rows.Err()
}

// resolveMCPAsset prefers the tool-scoped asset ("server/tool") and falls back
// to the server asset. Ambiguity in either layer stops attribution.
func resolveMCPAsset(ctx context.Context, q assetLinkQuerier, orgID, endpointID, server, tool, product string) (string, linkStatus, error) {
	toolIDs, err := mcpAssetIDs(ctx, q, orgID, "mcp_tool", server+"/"+tool, endpointID, product)
	if err != nil {
		return "", linkNone, err
	}
	if id, status := pickUniqueID(toolIDs); status != linkNone {
		return id, status, nil
	}
	serverIDs, err := mcpAssetIDs(ctx, q, orgID, "mcp_server", server, endpointID, product)
	if err != nil {
		return "", linkNone, err
	}
	id, status := pickUniqueID(serverIDs)
	return id, status, nil
}

func mcpAssetIDs(ctx context.Context, q assetLinkQuerier, orgID, assetType, name, endpointID, product string) ([]string, error) {
	rows, err := q.Query(ctx, `
SELECT DISTINCT a.id::text
FROM assets a
JOIN endpoint_asset_observations o
  ON o.asset_id = a.id AND o.organization_id = a.organization_id
WHERE a.organization_id = $1 AND a.asset_type = $2 AND a.name = $3
  AND o.endpoint_id::text = $4 AND o.state = 'observed'
  AND ($5 = '' OR COALESCE(NULLIF(o.agent_product, ''), a.agent_product) = ''
       OR COALESCE(NULLIF(o.agent_product, ''), a.agent_product) = $5)`,
		orgID, assetType, name, endpointID, product)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// resolveObservedAssetVersion writes a version only when the same endpoint
// observation reports exactly one version for the asset (product-compatible).
func resolveObservedAssetVersion(ctx context.Context, q assetLinkQuerier, orgID, endpointID, assetID, product string) (string, error) {
	rows, err := q.Query(ctx, `
SELECT DISTINCT o.asset_version_id::text
FROM endpoint_asset_observations o
JOIN assets a ON a.id = o.asset_id AND a.organization_id = o.organization_id
WHERE o.organization_id = $1 AND o.asset_id::text = $2 AND o.endpoint_id::text = $3
  AND o.state = 'observed' AND o.asset_version_id IS NOT NULL
  AND ($4 = '' OR COALESCE(NULLIF(o.agent_product, ''), a.agent_product) = ''
       OR COALESCE(NULLIF(o.agent_product, ''), a.agent_product) = $4)`,
		orgID, assetID, endpointID, product)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return "", err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return pickUniqueVersion(ids), nil
}
