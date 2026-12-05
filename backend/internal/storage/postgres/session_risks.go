package postgres

import (
	"context"
	"time"
)

// EndpointSessionRisk 是端点某个会话的最高恶意/可疑研判快照，供 Agent 低频
// 拉取后写入本地缓存。字段顺序与 transport 层声明的读取端口保持一致：两侧
// 都使用同一个匿名结构体形状，避免 transport 依赖具体存储适配包。
type EndpointSessionRisk = struct {
	NativeSessionID string
	RiskScore       int
	Verdict         string
	ControlPoint    string
	RuleID          string
	AlertID         string
	UpdatedAt       time.Time
}

// ListEndpointSessionRisks 返回某端点最近 since 之后仍有事件的会话中风险最高
// 的恶意/可疑研判，按该研判处时间倒序。
//
// runtime_judgments.session_id 有两种来源：持续研判保存内部会话 UUID，同步
// 研判保存原生会话 ID。两种形式都要匹配；原生 ID 形式还要求 judgment 的
// endpoint_id 与会话一致，避免不同端点恰好同名会话互相串数据。没有风险研判
// 的会话不返回。limit 上限 200。
func (s *Store) ListEndpointSessionRisks(ctx context.Context, orgID, endpointID string, since time.Time, limit int) ([]EndpointSessionRisk, error) {
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	// 两个会话键（内部 UUID / 原生 ID + 端点）分别用部分索引
	// (organization_id, session_id, risk_score DESC, created_at DESC) 取各自
	// 最高分再合并。原来的 OR 谓词迫使 PostgreSQL 为每个会话扫描/排序该
	// session_id 的全部研判，且无法利用 risk_score 排序。
	rows, err := s.pool.Query(ctx, `
SELECT s.native_session_id, best.risk_score, COALESCE(best.verdict, ''),
       COALESCE(best.control_point, ''), COALESCE(best.rule_id, ''),
       COALESCE(best.alert_id::text, ''), best.created_at
FROM agent_sessions s
JOIN LATERAL (
    SELECT branch.risk_score, branch.verdict, branch.control_point, branch.rule_id,
           branch.alert_id, branch.created_at
    FROM (
        (SELECT j.risk_score, j.verdict, j.control_point, j.rule_id, j.alert_id, j.created_at
         FROM runtime_judgments j
         WHERE j.organization_id = s.organization_id
           AND j.verdict IN ('malicious', 'suspicious')
           AND j.shadow = false
           AND j.session_id = s.id::text
         ORDER BY j.risk_score DESC, j.created_at DESC
         LIMIT 1)
        UNION ALL
        (SELECT j.risk_score, j.verdict, j.control_point, j.rule_id, j.alert_id, j.created_at
         FROM runtime_judgments j
         WHERE j.organization_id = s.organization_id
           AND j.verdict IN ('malicious', 'suspicious')
           AND j.shadow = false
           AND j.session_id = s.native_session_id
           AND j.endpoint_id = s.endpoint_id
         ORDER BY j.risk_score DESC, j.created_at DESC
         LIMIT 1)
    ) branch
    ORDER BY branch.risk_score DESC, branch.created_at DESC
    LIMIT 1
) best ON true
WHERE s.organization_id = $1 AND s.endpoint_id = $2 AND s.last_event_at >= $3
ORDER BY best.created_at DESC
LIMIT $4`, orgID, endpointID, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]EndpointSessionRisk, 0, limit)
	for rows.Next() {
		var item EndpointSessionRisk
		if err := rows.Scan(&item.NativeSessionID, &item.RiskScore, &item.Verdict,
			&item.ControlPoint, &item.RuleID, &item.AlertID, &item.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
