package postgres

import (
	"context"
	"fmt"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// 终端分组分页默认值与上限。EndpointCount 仍是筛选范围内完整去重终端数，
// 分页只影响一次返回的终端行。
const (
	sensitiveSummaryDefaultEndpointLimit = 50
	sensitiveSummaryMaxEndpointLimit     = 200
)

// SummarizeSensitiveEvents 聚合当前筛选范围内的命中：总数、分类构成、未归属
// 终端数，以及按命中数倒序分页的终端分组。所有查询共享 newSensitiveEventQuery
// 生成的 WHERE，保证与列表、facets 完全一致的筛选语义。
func (s *Store) SummarizeSensitiveEvents(ctx context.Context, orgID string, filter runtime.SensitiveEventFilter) (runtime.SensitiveEventSummary, error) {
	endpointLimit := filter.EndpointLimit
	if endpointLimit <= 0 {
		endpointLimit = sensitiveSummaryDefaultEndpointLimit
	}
	if endpointLimit > sensitiveSummaryMaxEndpointLimit {
		endpointLimit = sensitiveSummaryMaxEndpointLimit
	}
	endpointOffset := filter.EndpointOffset
	if endpointOffset < 0 {
		endpointOffset = 0
	}

	summary := runtime.SensitiveEventSummary{
		Categories:     []runtime.SensitiveFacet{},
		Endpoints:      []runtime.SensitiveEndpointGroup{},
		EndpointLimit:  endpointLimit,
		EndpointOffset: endpointOffset,
	}
	q := newSensitiveEventQuery(orgID, filter)
	if q.noMatch {
		return summary, nil
	}
	// 终端分组始终需要 endpoints join；搜索过滤时 aggJoins 已包含两个 join。
	from := sensitiveEventFrom
	if q.aggJoins != "" {
		from += q.aggJoins
	} else {
		from += "\n LEFT JOIN endpoints en ON en.id = e.endpoint_id"
	}

	if err := s.pool.QueryRow(ctx,
		`SELECT count(*),
		        count(DISTINCT e.endpoint_id) FILTER (WHERE e.endpoint_id IS NOT NULL),
		        count(*) FILTER (WHERE e.endpoint_id IS NULL)`+
			from+q.whereSQL(),
		q.args...).Scan(&summary.Total, &summary.EndpointCount, &summary.UnassignedCount); err != nil {
		return runtime.SensitiveEventSummary{}, err
	}

	categoryRows, err := s.pool.Query(ctx,
		`SELECT cat.category, count(*) AS n`+from+`
 CROSS JOIN LATERAL unnest(e.categories) AS cat(category)`+q.whereSQL()+`
 GROUP BY cat.category
 ORDER BY n DESC, cat.category`, q.args...)
	if err != nil {
		return runtime.SensitiveEventSummary{}, err
	}
	defer categoryRows.Close()
	for categoryRows.Next() {
		var facet runtime.SensitiveFacet
		if err := categoryRows.Scan(&facet.Value, &facet.Count); err != nil {
			return runtime.SensitiveEventSummary{}, err
		}
		summary.Categories = append(summary.Categories, facet)
	}
	if err := categoryRows.Err(); err != nil {
		return runtime.SensitiveEventSummary{}, err
	}

	// LIMIT/OFFSET 参数化，不拼接用户值或内部值。
	endpointQuery := `SELECT e.endpoint_id::text,
		        COALESCE(en.hostname, ''),
		        COALESCE(en.owner_name, ''),
		        COALESCE(en.owner_account, ''),
		        count(*) AS event_count,
		        COALESCE(array_agg(DISTINCT e.agent_product) FILTER (WHERE e.agent_product <> ''), '{}'::text[]),
		        min(e.observed_at),
		        max(e.observed_at)` + from + q.whereSQL() + `
   AND e.endpoint_id IS NOT NULL
 GROUP BY e.endpoint_id, en.hostname, en.owner_name, en.owner_account
 ORDER BY event_count DESC, max(e.observed_at) DESC, e.endpoint_id
 LIMIT $` + fmt.Sprint(len(q.args)+1) + ` OFFSET $` + fmt.Sprint(len(q.args)+2)
	endpointArgs := make([]any, 0, len(q.args)+2)
	endpointArgs = append(endpointArgs, q.args...)
	endpointArgs = append(endpointArgs, endpointLimit, endpointOffset)
	endpointRows, err := s.pool.Query(ctx, endpointQuery, endpointArgs...)
	if err != nil {
		return runtime.SensitiveEventSummary{}, err
	}
	defer endpointRows.Close()
	for endpointRows.Next() {
		group := runtime.SensitiveEndpointGroup{Categories: []runtime.SensitiveFacet{}}
		var ownerName, ownerAccount string
		if err := endpointRows.Scan(
			&group.EndpointID,
			&group.Hostname,
			&ownerName,
			&ownerAccount,
			&group.EventCount,
			&group.AgentProducts,
			&group.FirstSeen,
			&group.LastSeen,
		); err != nil {
			return runtime.SensitiveEventSummary{}, err
		}
		group.EndpointOwner = runtime.NewEndpointOwner(ownerName, ownerAccount)
		summary.Endpoints = append(summary.Endpoints, group)
	}
	if err := endpointRows.Err(); err != nil {
		return runtime.SensitiveEventSummary{}, err
	}

	// 分类构成只针对本页返回的终端聚合；空页直接跳过，避免构造非法数组。
	if len(summary.Endpoints) > 0 {
		endpointIDs := make([]string, 0, len(summary.Endpoints))
		for i := range summary.Endpoints {
			endpointIDs = append(endpointIDs, summary.Endpoints[i].EndpointID)
		}
		categoriesByEndpoint, err := s.sensitiveEndpointCategories(ctx, from, q, endpointIDs)
		if err != nil {
			return runtime.SensitiveEventSummary{}, err
		}
		for i := range summary.Endpoints {
			if items, ok := categoriesByEndpoint[summary.Endpoints[i].EndpointID]; ok {
				summary.Endpoints[i].Categories = items
			}
		}
	}
	return summary, nil
}

// sensitiveEndpointCategories 返回每个终端内的分类构成，保持与全局分类一致
// 的逐元素计数语义（重复分类计多次）。endpointIDs 限定为本页返回的终端，
// 参数化绑定为 uuid[]，避免为未返回的终端做无谓聚合。
func (s *Store) sensitiveEndpointCategories(ctx context.Context, from string, q sensitiveEventQuery, endpointIDs []string) (map[string][]runtime.SensitiveFacet, error) {
	args := make([]any, 0, len(q.args)+1)
	args = append(args, q.args...)
	args = append(args, endpointIDs)
	rows, err := s.pool.Query(ctx,
		`SELECT e.endpoint_id::text, cat.category, count(*) AS n`+from+`
 CROSS JOIN LATERAL unnest(e.categories) AS cat(category)`+q.whereSQL()+`
   AND e.endpoint_id = ANY($`+fmt.Sprint(len(q.args)+1)+`::uuid[])
 GROUP BY e.endpoint_id, cat.category
 ORDER BY e.endpoint_id, n DESC, cat.category`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string][]runtime.SensitiveFacet)
	for rows.Next() {
		var endpointID string
		var facet runtime.SensitiveFacet
		if err := rows.Scan(&endpointID, &facet.Value, &facet.Count); err != nil {
			return nil, err
		}
		result[endpointID] = append(result[endpointID], facet)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}
