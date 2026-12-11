package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

const (
	skillLinkageDefaultLimit = 20
	skillLinkageMaxLimit     = 100
	skillLinkageMaxOffset    = 1000000
	// alertSessionFallbackMax bounds how many internal sessions a native
	// session id + endpoint pair may expand to.
	alertSessionFallbackMax = 10
)

func boundedSkillLinkageLimit(limit int) int {
	if limit <= 0 {
		return skillLinkageDefaultLimit
	}
	if limit > skillLinkageMaxLimit {
		return skillLinkageMaxLimit
	}
	return limit
}

// loadSkillAsset returns the Skill name and product used as the linkage key.
// Non-Skill or missing assets are reported as not found so the route never
// links runtime evidence to a non-Skill asset.
func (s *Store) loadSkillAsset(ctx context.Context, orgID, assetID string) (string, string, error) {
	var name, product string
	err := s.pool.QueryRow(ctx, `
SELECT name, agent_product
FROM assets
WHERE organization_id = $1 AND id = $2 AND asset_type = 'skill'`, orgID, assetID).Scan(&name, &product)
	if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
		return "", "", runtime.ErrNotFound
	}
	return name, product, err
}

// skillInvocationFacts 是正向调用与告警反向关联共用的抽取规则。它同时接受：
//   - Claude 形状：PreToolUse + tool_name=Skill + tool_input.skill；
//   - 结构化调用事实：normalized_fields.skill_invocation（DSH 的 tool/call、
//     工具结果与显式 skill-invocation 用户消息）。
//
// 只保留 outcome=loaded 的调用：attempted/failed 不证明 Skill 内容被加载，
// 不能据此建立告警关联。同一 occurrence 的 attempt 与 result 按 occurrence_id
// 去重，目录发布（skill-catalog）不产生调用事实。
const skillInvocationFacts = `
WITH raw_skill_invocations AS (
    SELECT ev.session_id,
           ev.endpoint_id,
           ev.agent_product,
           ev.observed_at,
           COALESCE(NULLIF(ev.native_tool_id, ''), ev.event_id) AS occurrence_id,
           ev.normalized_fields->'tool_input'->>'skill' AS skill_name,
           'loaded'::text AS outcome
    FROM runtime_events ev
    WHERE ev.organization_id = $1
      AND ev.native_event_name = 'PreToolUse'
      AND ev.normalized_fields->>'tool_name' = 'Skill'
      AND COALESCE(ev.normalized_fields->'tool_input'->>'skill', '') <> ''
    UNION ALL
    SELECT ev.session_id,
           ev.endpoint_id,
           ev.agent_product,
           ev.observed_at,
           COALESCE(
             NULLIF(ev.normalized_fields->'skill_invocation'->>'occurrence_id', ''),
             NULLIF(ev.native_tool_id, ''),
             ev.event_id
           ) AS occurrence_id,
           ev.normalized_fields->'skill_invocation'->>'name' AS skill_name,
           COALESCE(ev.normalized_fields->'skill_invocation'->>'outcome', '') AS outcome
    FROM runtime_events ev
    WHERE ev.organization_id = $1
      AND jsonb_typeof(ev.normalized_fields->'skill_invocation') = 'object'
      AND COALESCE(ev.normalized_fields->'skill_invocation'->>'name', '') <> ''
),
skill_invocations AS (
    SELECT DISTINCT ON (session_id, occurrence_id)
           session_id, endpoint_id, agent_product, observed_at, occurrence_id, skill_name, outcome
    FROM raw_skill_invocations
    ORDER BY session_id, occurrence_id,
             CASE outcome WHEN 'loaded' THEN 0 WHEN 'failed' THEN 1 ELSE 2 END,
             observed_at DESC
)`

// skillInvocationSessions is the shared CTE for listing invocations. It keeps
// only events observed on an endpoint where the asset is currently installed
// (state = 'observed') and matches the Skill name exactly. Product equality is
// required only when both the event and the asset report one.
const skillInvocationSessions = skillInvocationFacts + `
, observed_endpoints AS (
    SELECT DISTINCT o.endpoint_id
    FROM endpoint_asset_observations o
    WHERE o.organization_id = $1 AND o.asset_id = $2 AND o.state = 'observed'
),
session_hits AS (
    SELECT s.id AS session_id,
           s.endpoint_id,
           COALESCE(e.hostname, '') AS hostname,
           COALESCE(e.owner_name, '') AS owner_name,
           COALESCE(e.owner_account, '') AS owner_account,
           s.agent_product,
           s.native_session_id,
           s.status,
           MAX(si.observed_at) AS last_invoked_at,
           (ARRAY_AGG(COALESCE(si.occurrence_id, '')
                      ORDER BY si.observed_at DESC))[1] AS tool_use_id,
           COUNT(*) FILTER (WHERE si.outcome = 'loaded') AS invocation_count,
           COUNT(*) FILTER (WHERE si.outcome = 'failed') AS failed_count,
           COUNT(*) FILTER (WHERE si.outcome = 'attempted') AS attempted_count
    FROM skill_invocations si
    JOIN observed_endpoints oe ON oe.endpoint_id = si.endpoint_id
    JOIN agent_sessions s ON s.id = si.session_id
      AND s.organization_id = $1
      AND s.endpoint_id = si.endpoint_id
    LEFT JOIN endpoints e ON e.id = s.endpoint_id AND e.organization_id = s.organization_id
    WHERE si.skill_name = $3
      AND ($4 = '' OR si.agent_product = '' OR si.agent_product = $4)
    GROUP BY s.id, s.endpoint_id, e.hostname, e.owner_name, e.owner_account,
             s.agent_product, s.native_session_id, s.status
)`

// ListSkillRuntimeInvocations aggregates invocations of one Skill asset per
// session. Only sessions on endpoints where the asset is observed are counted;
// a same-name Skill on another endpoint is never included.
func (s *Store) ListSkillRuntimeInvocations(ctx context.Context, orgID, assetID string, limit, offset int) (runtime.SkillRuntimeInvocationPage, error) {
	name, product, err := s.loadSkillAsset(ctx, orgID, assetID)
	if err != nil {
		return runtime.SkillRuntimeInvocationPage{}, err
	}
	limit = boundedSkillLinkageLimit(limit)
	if offset < 0 {
		offset = 0
	}
	if offset > skillLinkageMaxOffset {
		offset = skillLinkageMaxOffset
	}

	page := runtime.SkillRuntimeInvocationPage{Items: []runtime.SkillRuntimeInvocation{}, Limit: limit, Offset: offset}

	// 分页窗口计数与页数据一次查出，避免同一份 skill_invocations 聚合执行两遍；
	// 窗口函数在 LIMIT/OFFSET 之前计数，仍是“全部会话数”。
	rows, err := s.pool.Query(ctx, skillInvocationSessions+`
SELECT sh.session_id, sh.endpoint_id, sh.hostname, sh.owner_name, sh.owner_account, sh.agent_product,
       sh.native_session_id, sh.status, sh.last_invoked_at, sh.tool_use_id,
       sh.invocation_count, sh.failed_count, sh.attempted_count,
       (SELECT COUNT(*) FROM runtime_alerts a
        WHERE a.organization_id = $1 AND (
          a.scope->>'runtime_session_id' = sh.session_id::text
          OR (sh.native_session_id <> ''
              AND a.scope->>'session_id' = sh.native_session_id
              AND a.scope->>'endpoint_id' = sh.endpoint_id::text)
        )) AS alert_count,
       count(*) OVER() AS total
FROM session_hits sh
ORDER BY sh.last_invoked_at DESC, sh.session_id DESC
LIMIT $5 OFFSET $6`, orgID, assetID, name, product, limit, offset)
	if err != nil {
		return runtime.SkillRuntimeInvocationPage{}, err
	}
	defer rows.Close()
	total := 0
	for rows.Next() {
		var item runtime.SkillRuntimeInvocation
		var ownerName, ownerAccount string
		if err := rows.Scan(
			&item.SessionID, &item.EndpointID, &item.EndpointHostname, &ownerName, &ownerAccount, &item.AgentProduct,
			&item.NativeSessionID, &item.SessionStatus, &item.LastInvokedAt, &item.ToolUseID,
			&item.InvocationCount, &item.FailedCount, &item.AttemptedCount, &item.AlertCount,
			&total,
		); err != nil {
			return runtime.SkillRuntimeInvocationPage{}, err
		}
		item.EndpointOwner = runtime.NewEndpointOwner(ownerName, ownerAccount)
		page.Items = append(page.Items, item)
	}
	if err := rows.Err(); err != nil {
		return runtime.SkillRuntimeInvocationPage{}, err
	}
	if len(page.Items) == 0 && offset > 0 {
		// 窗口计数只随结果行返回；空页（offset 越过末尾）时单独计数，保持 Total
		// 始终表示全部会话数。
		if err := s.pool.QueryRow(ctx, skillInvocationSessions+`
SELECT COUNT(*) FROM session_hits`, orgID, assetID, name, product).Scan(&page.Total); err != nil {
			return runtime.SkillRuntimeInvocationPage{}, err
		}
		return page, nil
	}
	page.Total = total
	return page, nil
}
