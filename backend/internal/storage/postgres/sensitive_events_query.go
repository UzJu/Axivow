package postgres

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// sensitiveEventQuery 保存列表、计数与 facets 聚合共享的过滤条件和参数，
// 保证四个扫描阶段使用完全一致的 filter 语义。读模型
// runtime_dlp_events 只包含带 `_axivow_dlp` 元数据的事件，因此基础条件不再
// 需要 JSONB 键判断，也不再扫描原始 runtime_events。
//
// join 只在读取 hostname / native_session_id 或搜索过滤时参与：join 的
// endpoints / agent_sessions 都是主键行，不会改变行数，且保持与原始表一致的
// “实时归属”语义（端点改名、会话原生 ID 以当前值为准）。
type sensitiveEventQuery struct {
	where []string
	args  []any
	// listJoins 用于列表投影（hostname / native_session_id 必须读取）。
	listJoins string
	// aggJoins 只在过滤条件引用 endpoints/agent_sessions 时包含 join。
	aggJoins string
	// noMatch 表示过滤条件不可能匹配任何行（例如非法 UUID），
	// 直接返回空页，无需访问数据库。
	noMatch bool
}

const sensitiveEventFrom = " FROM runtime_dlp_events e"

const sensitiveEventExtraJoins = `
 LEFT JOIN endpoints en ON en.id = e.endpoint_id
 LEFT JOIN agent_sessions s ON s.id = e.session_id`

const sensitiveEventListJoins = sensitiveEventFrom + sensitiveEventExtraJoins

func newSensitiveEventQuery(orgID string, filter runtime.SensitiveEventFilter) sensitiveEventQuery {
	q := sensitiveEventQuery{
		where:     []string{"e.organization_id = $1"},
		args:      []any{orgID},
		listJoins: sensitiveEventListJoins,
	}
	add := func(condition string, value any) {
		q.args = append(q.args, value)
		q.where = append(q.where, fmt.Sprintf(condition, len(q.args)))
	}
	if filter.EndpointID != "" {
		var endpointID pgtype.UUID
		if err := endpointID.Scan(filter.EndpointID); err != nil {
			// 非法 UUID 与任何 endpoint_id 都不相等，直接返回空结果，
			// 不访问数据库。
			q.noMatch = true
			return q
		}
		add("e.endpoint_id = $%d", endpointID)
	}
	if filter.AgentProduct != "" {
		// 精确匹配 Agent 产品；空值表示不筛选。
		add("e.agent_product = $%d", filter.AgentProduct)
	}
	if filter.Category != "" {
		// 类别已由投影展开为 text[]，数组包含判断命中 GIN array_ops 索引
		// runtime_dlp_events_categories_idx；重复类别不影响匹配。
		add("e.categories @> ARRAY[$%d::text]", filter.Category)
	}
	if filter.Event != "" {
		add("e.native_event_name = $%d", filter.Event)
	}
	switch filter.Action {
	case "applied":
		q.where = append(q.where, "e.action = 'applied'")
	case "detected":
		q.where = append(q.where, "e.action = 'detected'")
	}
	if filter.Search != "" {
		q.args = append(q.args, "%"+filter.Search+"%")
		// 四个 ILIKE 复用同一个占位符。旧实现把一个参数交给三个 %d，
		// fmt.Sprintf 会填入 %!d(MISSING)，搜索请求实际返回 SQL 语法错误。
		n := len(q.args)
		q.where = append(q.where, fmt.Sprintf(
			"(en.hostname ILIKE $%d OR COALESCE(s.os_user_id,'') ILIKE $%d OR COALESCE(s.native_session_id,'') ILIKE $%d OR e.native_event_name ILIKE $%d)", n, n, n, n))
		q.aggJoins = sensitiveEventExtraJoins
	}
	if filter.From != nil {
		add("e.observed_at >= $%d", *filter.From)
	}
	if filter.To != nil {
		add("e.observed_at <= $%d", *filter.To)
	}
	return q
}

func (q sensitiveEventQuery) whereSQL() string {
	return " WHERE " + strings.Join(q.where, " AND ")
}

// sensitiveEventListSQL 生成分页列表查询。ORDER BY 与读模型索引
// runtime_dlp_events_read_idx (organization_id, observed_at DESC, event_id DESC)
// 的键序一致，因此带 LIMIT 的翻页可以提前结束扫描。
func sensitiveEventListSQL(q sensitiveEventQuery, limit, offset int) (string, []any) {
	query := `SELECT e.event_id, COALESCE(e.endpoint_id::text,''), COALESCE(en.hostname,''),
       COALESCE(en.owner_name,''), COALESCE(en.owner_account,''), e.agent_product,
       COALESCE(s.native_session_id,''), COALESCE(s.os_user_id,''), e.native_event_name,
       e.normalized_fields, e.observed_at,
       COALESCE(e.asset_id::text, ''), COALESCE(e.asset_version_id::text, ''),
       COALESCE(e.normalized_fields->>'tool_name', ''),
       COALESCE(e.normalized_fields->'tool_input'->>'skill', '')` +
		q.listJoins + q.whereSQL() +
		fmt.Sprintf(" ORDER BY e.observed_at DESC, e.event_id DESC LIMIT $%d OFFSET $%d",
			len(q.args)+1, len(q.args)+2)
	args := make([]any, 0, len(q.args)+2)
	args = append(args, q.args...)
	args = append(args, limit, offset)
	return query, args
}

// sensitiveEventCountSQL 是 facets 聚合失败时的回退计数（保持聚合 best-effort
// 语义：facets 可以为空，但 Total 必须准确）。
func sensitiveEventCountSQL(q sensitiveEventQuery) (string, []any) {
	return `SELECT count(*)` + sensitiveEventFrom + q.aggJoins + q.whereSQL(), q.args
}

// sensitiveEventFacetSQL 用三条分支的 UNION ALL 一次请求取回动作分布、类别
// 分布、原生事件分布和总数。动作分组对每个匹配行恰好分组一次，因此其计数
// 之和就是 Total，省掉独立的 count(*) 全量扫描。
//
// 类别 facet 直接对投影的 categories 列做 unnest 聚合：投影时非数组的损坏
// categories 已降级为空数组，该行仍贡献动作 facet，只是不贡献类别 facet。
// 事件 facet 按 native_event_name 聚合命中事件数（不是分类数）。
func sensitiveEventFacetSQL(q sensitiveEventQuery) (string, []any) {
	query := `SELECT kind, value, n FROM (
    SELECT 'action'::text AS kind, e.action AS value, count(*) AS n` +
		sensitiveEventFrom + q.aggJoins + q.whereSQL() + `
    GROUP BY 2
    UNION ALL
    SELECT 'category'::text AS kind, cat.category AS value, count(*) AS n` +
		sensitiveEventFrom + q.aggJoins + `
    CROSS JOIN LATERAL unnest(e.categories) AS cat(category)` +
		q.whereSQL() + `
    GROUP BY cat.category
    UNION ALL
    SELECT 'event'::text AS kind, e.native_event_name AS value, count(*) AS n` +
		sensitiveEventFrom + q.aggJoins + q.whereSQL() + `
    GROUP BY 2
) facets
ORDER BY kind, n DESC, value`
	return query, q.args
}

// sensitiveFacets 聚合当前筛选结果中的分类和动作分布，并返回匹配总数。
// 查询失败时返回错误，由调用方回退到独立 count（facets 保持 best-effort）。
func (s *Store) sensitiveFacets(ctx context.Context, q sensitiveEventQuery) (runtime.SensitiveEventFacets, int, error) {
	facets := emptySensitiveFacets()
	query, args := sensitiveEventFacetSQL(q)
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return facets, 0, err
	}
	defer rows.Close()
	total := 0
	categories := make([]runtime.SensitiveFacet, 0, 8)
	actions := make([]runtime.SensitiveFacet, 0, 2)
	events := make([]runtime.SensitiveFacet, 0, 8)
	for rows.Next() {
		var kind, value string
		var n int
		if err := rows.Scan(&kind, &value, &n); err != nil {
			return emptySensitiveFacets(), 0, err
		}
		switch kind {
		case "action":
			actions = append(actions, runtime.SensitiveFacet{Value: value, Count: n})
			total += n
		case "category":
			categories = append(categories, runtime.SensitiveFacet{Value: value, Count: n})
		case "event":
			// event facet 只是辅助维度，不参与 Total（Total 仍来自动作分组）。
			events = append(events, runtime.SensitiveFacet{Value: value, Count: n})
		}
	}
	if err := rows.Err(); err != nil {
		return emptySensitiveFacets(), 0, err
	}
	facets.Categories = categories
	facets.Actions = actions
	facets.Events = events
	return facets, total, nil
}

func emptySensitiveFacets() runtime.SensitiveEventFacets {
	return runtime.SensitiveEventFacets{
		Categories: []runtime.SensitiveFacet{},
		Actions:    []runtime.SensitiveFacet{},
		Events:     []runtime.SensitiveFacet{},
	}
}
