package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// Model endpoint evidence comes in three shapes, and only some of them name a
// model:
//
//   - a declared model (metadata.model + optional model_provider);
//   - a provider configuration that serves a declared model (Codex
//     `model_providers`, metadata.provider/name + base_url);
//   - a bare endpoint (environment variable or base URL).
//
// A provider configuration is not a model. It is folded into the declaration
// that references it from the same endpoint, AI product and source file, and
// contributes its address as evidence. Without a declaration it stays a
// provider configuration row, and the console labels it as such.
//
// The same applies to a bare address in a settings file that also declares
// exactly one model (Claude Code `model` + `env.ANTHROPIC_BASE_URL`): it
// describes that model's endpoint, so it is not reported as a second row.
const modelUsageRawCTE = `raw AS (
  SELECT o.id, o.asset_id, o.endpoint_id, o.agent_product,
         o.source_scope, o.source_key, o.source_path, o.permission_state, o.state,
         o.first_seen_at, o.last_seen_at, o.metadata,
         a.name AS asset_name, a.approved,
         COALESCE(NULLIF(o.metadata->>'model',''), '') AS model_reported,
         -- Clients may decorate a model id with a context-window annotation
         -- such as "deepseek-flash[1m]". The annotation is not part of the
         -- model identity; identity and display use the bare id.
         COALESCE(NULLIF(trim(regexp_replace(o.metadata->>'model',
           '[[:space:]]*\[1m\][[:space:]]*$', '', 'i')), ''), '') AS model_id,
         COALESCE(NULLIF(o.metadata->>'model_provider',''), '') AS decl_provider,
         COALESCE(NULLIF(o.metadata->>'provider',''), NULLIF(o.metadata->>'name',''), '') AS cfg_provider,
         COALESCE(NULLIF(o.metadata->>'endpoint',''), NULLIF(o.metadata->>'base_url','')) AS address,
         COALESCE(NULLIF(o.metadata->>'env_var',''), NULLIF(o.metadata->>'env_key','')) AS env_key,
         ` + modelUsageUsable + ` AS usable,
         ` + modelUsageGap + ` AS gap
  FROM endpoint_asset_observations o
  JOIN assets a ON a.id = o.asset_id AND a.organization_id = o.organization_id
  WHERE %s
),
provider_cfg AS (
  SELECT endpoint_id, agent_product, source_scope, cfg_provider AS provider_id,
         MIN(NULLIF(address,'')) AS address,
         MIN(COALESCE(NULLIF(metadata->>'name',''), NULLIF(metadata->>'provider',''))) AS provider_name
  FROM raw
  WHERE model_id = '' AND cfg_provider <> ''
  GROUP BY endpoint_id, agent_product, source_scope, cfg_provider
),
decl AS (
  SELECT DISTINCT endpoint_id, agent_product, source_scope, decl_provider AS provider_id,
         'model:' || lower(decl_provider) || ':' || lower(model_id) AS group_key
  FROM raw
  WHERE model_id <> ''
),
-- One declared model per source file: bare address evidence in that file
-- belongs to it. Several declarations make the pairing ambiguous, so the
-- endpoints stay separate rows.
scope_decl AS (
  SELECT endpoint_id, agent_product, source_scope,
         MIN(group_key) AS group_key,
         COUNT(DISTINCT group_key) AS decl_count
  FROM decl
  GROUP BY endpoint_id, agent_product, source_scope
),
endpoint_scope AS (
  SELECT endpoint_id, agent_product, source_scope,
         (array_agg(address ORDER BY env_key NULLS LAST, address)
            FILTER (WHERE COALESCE(address,'') <> ''))[1] AS address,
         (array_agg(env_key ORDER BY env_key)
            FILTER (WHERE COALESCE(env_key,'') <> ''))[1] AS env_key
  FROM raw
  WHERE model_id = '' AND cfg_provider = ''
  GROUP BY endpoint_id, agent_product, source_scope
),
obs AS (
  SELECT r.*,
         CASE
           WHEN r.model_id <> '' THEN 'model:' || lower(r.decl_provider) || ':' || lower(r.model_id)
           WHEN d.group_key IS NOT NULL THEN d.group_key
           WHEN sd.decl_count = 1 AND r.cfg_provider = '' THEN sd.group_key
           WHEN r.cfg_provider <> '' THEN 'provider:' || lower(r.cfg_provider) || ':' || lower(COALESCE(pc.address,''))
           WHEN r.address <> '' THEN 'url:' || lower(rtrim(r.address,'/'))
           WHEN r.env_key <> '' THEN 'env:' || lower(r.env_key)
           ELSE 'name:' || lower(r.asset_name)
         END AS group_key,
         CASE
           WHEN r.model_id <> '' THEN 'model'
           WHEN d.group_key IS NOT NULL THEN 'model'
           WHEN sd.decl_count = 1 AND r.cfg_provider = '' THEN 'model'
           WHEN r.cfg_provider <> '' THEN 'provider'
           ELSE 'endpoint'
         END AS kind,
         (r.model_id <> '') AS declared,
         CASE
           WHEN r.model_id <> ''
           THEN r.metadata
                || jsonb_build_object('model', r.model_id)
                || CASE WHEN r.model_reported <> ''
                         AND r.model_reported <> r.model_id
                        THEN jsonb_build_object('model_reported', r.model_reported)
                        ELSE '{}'::jsonb END
                || CASE WHEN COALESCE(NULLIF(r.metadata->>'endpoint',''),
                                      NULLIF(r.metadata->>'base_url',''), '') = ''
                         AND COALESCE(pc.address, es.address, '') <> ''
                        THEN jsonb_build_object('base_url', COALESCE(pc.address, es.address))
                        ELSE '{}'::jsonb END
                || CASE WHEN COALESCE(pc.provider_name,'') <> ''
                        THEN jsonb_build_object('name', pc.provider_name)
                        ELSE '{}'::jsonb END
                || CASE WHEN COALESCE(es.env_key,'') <> ''
                        THEN jsonb_build_object('env_var', es.env_key)
                        ELSE '{}'::jsonb END
           ELSE r.metadata
         END AS display_metadata
  FROM raw r
  LEFT JOIN decl d
    ON r.model_id = '' AND r.cfg_provider <> ''
   AND d.endpoint_id = r.endpoint_id AND d.agent_product = r.agent_product
   AND d.source_scope = r.source_scope AND d.provider_id = r.cfg_provider
  LEFT JOIN scope_decl sd
    ON sd.endpoint_id = r.endpoint_id AND sd.agent_product = r.agent_product
   AND sd.source_scope = r.source_scope
  LEFT JOIN provider_cfg pc
    ON pc.endpoint_id = r.endpoint_id AND pc.agent_product = r.agent_product
   AND pc.source_scope = r.source_scope
   AND pc.provider_id = CASE WHEN r.model_id <> '' THEN r.decl_provider ELSE r.cfg_provider END
  LEFT JOIN endpoint_scope es
    ON es.endpoint_id = r.endpoint_id AND es.agent_product = r.agent_product
   AND es.source_scope = r.source_scope
)`

const modelUsageUsable = `(o.state = 'observed' AND (o.permission_state = 'observed' OR o.permission_state = ''))`
const modelUsageGap = `(o.state = 'observed' AND o.permission_state <> 'observed' AND o.permission_state <> '')`

// modelUsageObs builds the resolution CTE with the caller's filters applied
// once, so list, summary and drill-down share one definition of a model
// observation.
func modelUsageObs(orgID string, filter inventory.ModelUsageFilter) (string, []any) {
	args := []any{orgID}
	where := `o.organization_id = $1 AND a.asset_type = 'model_endpoint'`
	add := func(value any, clause string) {
		args = append(args, value)
		where += fmt.Sprintf(clause, len(args))
	}
	if filter.AgentProduct != "" {
		add(filter.AgentProduct, ` AND o.agent_product = $%d`)
	}
	if filter.EndpointID != "" {
		add(filter.EndpointID, ` AND o.endpoint_id = $%d`)
	}
	if filter.Approved != nil {
		add(*filter.Approved, ` AND a.approved = $%d`)
	}
	return `WITH ` + fmt.Sprintf(modelUsageRawCTE, where), args
}

// ListModelUsage returns one page of model identities, most used first. Each
// row carries aggregate counts only; terminal-level evidence is paged
// separately. ModelUsageSummary supplies the total across pages.
//
// The group aggregates, the representative sample row and the per-product
// breakdown are produced by one statement. The observation CTE parses the JSON
// metadata once and is materialised for its three consumers; the previous shape
// re-ran the whole resolution CTE in a second query just to attach products.
func (s *Store) ListModelUsage(ctx context.Context, orgID string, filter inventory.ModelUsageFilter, offset, limit int) ([]inventory.ModelEndpointUsage, error) {
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	cte, args := modelUsageObs(orgID, filter)
	q := cte + `
, agg AS (
  SELECT group_key,
         COUNT(DISTINCT endpoint_id) FILTER (WHERE usable) AS endpoint_count,
         COUNT(DISTINCT asset_id) FILTER (WHERE usable) AS asset_count,
         COUNT(DISTINCT asset_id) FILTER (WHERE usable AND approved) AS approved_count,
         COUNT(*) FILTER (WHERE gap) AS coverage_count,
         MIN(first_seen_at) FILTER (WHERE usable) AS first_seen_at,
         MAX(last_seen_at) FILTER (WHERE usable) AS last_seen_at,
         COALESCE(array_agg(DISTINCT address) FILTER (WHERE usable AND address <> ''), '{}'::text[]) AS addresses,
         (array_agg(asset_name ORDER BY usable DESC, declared DESC, last_seen_at DESC))[1] AS sample_name,
         (array_agg(display_metadata ORDER BY usable DESC, declared DESC, last_seen_at DESC))[1] AS sample_metadata,
         (array_agg(kind ORDER BY usable DESC, declared DESC, last_seen_at DESC))[1] AS sample_kind
  FROM obs GROUP BY group_key
), grouped AS (
  SELECT * FROM agg
  WHERE (agg.endpoint_count > 0 OR agg.coverage_count > 0)`
	if filter.Query != "" {
		args = append(args, "%"+filter.Query+"%")
		// Match the model identity or any asset name in the group, not only the
		// representative sample row, so summary and drill-down can share it.
		q += fmt.Sprintf(` AND (agg.group_key ILIKE $%d OR EXISTS (
  SELECT 1 FROM obs mo WHERE mo.group_key = agg.group_key AND mo.asset_name ILIKE $%d))`,
			len(args), len(args))
	}
	if filter.GroupKeys != nil {
		args = append(args, filter.GroupKeys)
		q += fmt.Sprintf(` AND agg.group_key = ANY($%d)`, len(args))
	}
	q += `), page AS (
  SELECT * FROM grouped`
	args = append(args, limit, offset)
	q += fmt.Sprintf(`
  ORDER BY endpoint_count DESC, group_key ASC
  LIMIT $%d OFFSET $%d`, len(args)-1, len(args))
	q += `
), products AS (
  SELECT group_key, agent_product,
         COUNT(DISTINCT endpoint_id) AS endpoint_count,
         COUNT(DISTINCT asset_id) AS asset_count
  FROM obs
  WHERE usable
  GROUP BY group_key, agent_product
)
SELECT p.group_key, COALESCE(p.sample_name, ''), COALESCE(p.sample_metadata, '{}'::jsonb),
       COALESCE(p.sample_kind, 'endpoint'),
       p.endpoint_count, p.asset_count, p.approved_count, p.coverage_count,
       p.first_seen_at, p.last_seen_at, p.addresses,
       pr.agent_product, pr.endpoint_count, pr.asset_count
FROM page p
LEFT JOIN products pr ON pr.group_key = p.group_key
ORDER BY p.endpoint_count DESC, p.group_key ASC, pr.agent_product ASC`

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []inventory.ModelEndpointUsage
	for rows.Next() {
		var item inventory.ModelEndpointUsage
		var metadata []byte
		var productAgent *string
		var productEndpoints, productAssets *int64
		if err := rows.Scan(&item.Key, &item.Name, &metadata, &item.Kind, &item.EndpointCount, &item.AssetCount,
			&item.ApprovedCount, &item.CoverageCount, &item.FirstSeenAt, &item.LastSeenAt, &item.Addresses,
			&productAgent, &productEndpoints, &productAssets); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].Key != item.Key {
			if len(metadata) > 0 {
				_ = json.Unmarshal(metadata, &item.Metadata)
			}
			item.Products = []inventory.ModelUsageProduct{}
			out = append(out, item)
		}
		if productAgent != nil {
			product := inventory.ModelUsageProduct{AgentProduct: *productAgent}
			if productEndpoints != nil {
				product.EndpointCount = *productEndpoints
			}
			if productAssets != nil {
				product.AssetCount = *productAssets
			}
			last := &out[len(out)-1]
			last.Products = append(last.Products, product)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// ModelUsageSummary aggregates the same filtered observations without
// pagination, so the overview stays correct on any page. It applies the
// query filter exactly like ListModelUsage does; an unfiltered summary next to
// a filtered list makes the page header contradict the table.
func (s *Store) ModelUsageSummary(ctx context.Context, orgID string, filter inventory.ModelUsageFilter) (inventory.ModelUsageSummary, error) {
	cte, args := modelUsageObs(orgID, filter)
	q := cte
	where := ""
	if filter.Query != "" {
		args = append(args, "%"+filter.Query+"%")
		q += fmt.Sprintf(`, matched AS (
  SELECT group_key FROM obs
  WHERE group_key ILIKE $%d OR asset_name ILIKE $%d
  GROUP BY group_key
)`, len(args), len(args))
		where = ` WHERE group_key IN (SELECT group_key FROM matched)`
	}
	if filter.GroupKeys != nil {
		args = append(args, filter.GroupKeys)
		if where == "" {
			where = fmt.Sprintf(` WHERE group_key = ANY($%d)`, len(args))
		} else {
			where += fmt.Sprintf(` AND group_key = ANY($%d)`, len(args))
		}
	}
	q += `
SELECT COUNT(DISTINCT group_key) FILTER (WHERE usable OR gap),
       COUNT(DISTINCT endpoint_id) FILTER (WHERE usable),
       COUNT(DISTINCT agent_product) FILTER (WHERE usable AND agent_product <> ''),
       COUNT(DISTINCT asset_id) FILTER (WHERE usable AND NOT approved),
       COUNT(*) FILTER (WHERE gap)
FROM obs` + where
	var summary inventory.ModelUsageSummary
	err := s.pool.QueryRow(ctx, q, args...).Scan(&summary.ModelCount, &summary.EndpointCount,
		&summary.ProductCount, &summary.PendingAssets, &summary.CoverageCount)
	return summary, err
}

// ListModelUsageObservations returns one page of terminals behind a model
// identity and the filtered total, newest observation first. Coverage gaps are
// excluded: only identified usage belongs here; the summary reports unreadable
// configurations separately.
//
// The filtered CTE is materialised once and serves both the total and the page
// through a lateral join, instead of re-running the JSON resolution CTE for a
// separate COUNT(*). The lateral join keeps the returned total correct even
// when the requested offset is past the last row.
func (s *Store) ListModelUsageObservations(ctx context.Context, orgID, groupKey, agentProduct, query string, offset, limit int) ([]inventory.ModelEndpointObservation, int64, error) {
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	args := []any{orgID}
	where := `o.organization_id = $1 AND a.asset_type = 'model_endpoint'`
	if agentProduct != "" {
		args = append(args, agentProduct)
		where += fmt.Sprintf(` AND o.agent_product = $%d`, len(args))
	}
	args = append(args, groupKey)
	keyArg := len(args)
	cte := `WITH ` + fmt.Sprintf(modelUsageRawCTE, where) + `,
endpoint_obs AS (
  SELECT o.id, o.endpoint_id, o.agent_product, o.source_scope, o.source_key, o.source_path,
         o.permission_state, o.state, o.display_metadata AS metadata, o.first_seen_at, o.last_seen_at,
         e.hostname, e.os, e.status
  FROM obs o
  JOIN endpoints e ON e.id = o.endpoint_id AND e.organization_id = $1
  WHERE o.usable AND o.group_key = $` + strconv.Itoa(keyArg) + `
    AND (o.kind <> 'model' OR o.declared)`
	if query != "" {
		args = append(args, "%"+query+"%")
		cte += fmt.Sprintf(` AND e.hostname ILIKE $%d`, len(args))
	}
	cte += `
)`
	args = append(args, limit, offset)
	q := cte + fmt.Sprintf(`
SELECT t.total, e.id, e.endpoint_id, e.hostname, e.os, e.status, e.agent_product,
       e.source_scope, e.source_key, e.source_path, e.permission_state, e.state,
       e.metadata, e.first_seen_at, e.last_seen_at
FROM (SELECT COUNT(*) AS total FROM endpoint_obs) t
LEFT JOIN LATERAL (
  SELECT id, endpoint_id, hostname, os, status, agent_product, source_scope, source_key,
         source_path, permission_state, state, metadata, first_seen_at, last_seen_at
  FROM endpoint_obs
  ORDER BY last_seen_at DESC, id DESC
  LIMIT $%d OFFSET $%d
) e ON true`, len(args)-1, len(args))
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []inventory.ModelEndpointObservation
	var total int64
	for rows.Next() {
		var id, endpointID, hostname, osName, status, product *string
		var scope, sourceKey, sourcePath, permissionState, state *string
		var metadata []byte
		var firstSeenAt, lastSeenAt *time.Time
		if err := rows.Scan(&total, &id, &endpointID, &hostname, &osName, &status, &product,
			&scope, &sourceKey, &sourcePath, &permissionState, &state,
			&metadata, &firstSeenAt, &lastSeenAt); err != nil {
			return nil, 0, err
		}
		if id == nil {
			// The page is empty (offset past the last row); only the total row exists.
			continue
		}
		item := inventory.ModelEndpointObservation{
			EndpointID:       derefString(endpointID),
			EndpointHostname: derefString(hostname),
			EndpointOS:       derefString(osName),
			EndpointStatus:   derefString(status),
			AgentProduct:     derefString(product),
			SourceScope:      derefString(scope),
			SourceKey:        derefString(sourceKey),
			SourcePath:       derefString(sourcePath),
			PermissionState:  derefString(permissionState),
			State:            derefString(state),
		}
		if firstSeenAt != nil {
			item.FirstSeenAt = *firstSeenAt
		}
		if lastSeenAt != nil {
			item.LastSeenAt = *lastSeenAt
		}
		if len(metadata) > 0 {
			_ = json.Unmarshal(metadata, &item.Metadata)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

// derefString returns the pointed-to string, or "" for a NULL column.
func derefString(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}
