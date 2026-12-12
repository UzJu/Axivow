package postgres

import (
	"context"
	"sort"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// SessionTree groups sessions for the terminal-first console. Counts cover
// every session in the organization while only the most recent
// perInstanceLimit sessions are returned per agent instance.
func (s *Store) SessionTree(ctx context.Context, orgID string, perInstanceLimit int) (runtime.SessionTree, error) {
	if perInstanceLimit <= 0 {
		perInstanceLimit = 20
	}
	if perInstanceLimit > 100 {
		perInstanceLimit = 100
	}
	agentRisks, err := s.agentRiskCounts(ctx, orgID)
	if err != nil {
		return runtime.SessionTree{}, err
	}
	coverageGaps, err := s.coverageGapCounts(ctx, orgID)
	if err != nil {
		return runtime.SessionTree{}, err
	}
	// 实例计数用 GROUP BY（覆盖索引 index-only scan）一次算出，实例内会话
	// 用 LATERAL + LIMIT 走 (实例键, 活动时间 DESC) 索引取 Top-N。不要再用三个
	// 窗口函数对全组织会话排序后丢弃 rn > limit 的行。
	rows, err := s.pool.Query(ctx, `
WITH instances AS (
  SELECT s.endpoint_id, s.os_user_id, s.agent_product, s.agent_instance_id,
         COUNT(*) AS instance_total,
         COUNT(*) FILTER (WHERE s.status = 'active') AS instance_active
  FROM agent_sessions s
  WHERE s.organization_id = $1
  GROUP BY s.endpoint_id, s.os_user_id, s.agent_product, s.agent_instance_id
)
SELECT o.id, o.endpoint_id, COALESCE(e.hostname, ''), COALESCE(e.owner_name, ''),
       COALESCE(e.owner_account, ''), COALESCE(e.status::text, 'unknown'),
       COALESCE(e.os, ''), COALESCE(inst.agent_version, ''),
       COALESCE(e.last_seen_at, e.last_heartbeat_at),
       o.os_user_id, o.agent_instance_id, o.agent_product, COALESCE(o.native_session_id, ''),
       o.session_id_source, o.status, COALESCE(o.cwd, ''), COALESCE(o.transcript_path, ''),
       o.parent_session_id, o.started_at, o.ended_at, o.last_event_at, o.risk_score,
       i.instance_total, i.instance_active,
       COALESCE((SELECT r.surface FROM runtime_events r
                 WHERE r.session_id = o.id AND r.agent_product = o.agent_product
                   AND r.surface NOT IN ('', 'unknown')
                 ORDER BY r.observed_at DESC, r.sequence DESC, r.id DESC LIMIT 1), '')
FROM instances i
CROSS JOIN LATERAL (
  SELECT s.id, s.endpoint_id, s.os_user_id, s.agent_instance_id, s.agent_product,
         s.native_session_id, s.session_id_source, s.status, s.cwd, s.transcript_path,
         s.parent_session_id, s.started_at, s.ended_at, s.last_event_at, s.risk_score
  FROM agent_sessions s
  WHERE s.organization_id = $1
    AND s.endpoint_id = i.endpoint_id
    AND s.os_user_id = i.os_user_id
    AND s.agent_product = i.agent_product
    AND s.agent_instance_id = i.agent_instance_id
  ORDER BY COALESCE(s.last_event_at, s.started_at) DESC, s.id DESC
  LIMIT $2
) o
LEFT JOIN endpoints e ON e.id = o.endpoint_id
LEFT JOIN LATERAL (
  SELECT agent_version
  FROM agent_installations
  WHERE endpoint_id = o.endpoint_id
  ORDER BY created_at DESC
  LIMIT 1
) inst ON true
ORDER BY o.endpoint_id, o.os_user_id, o.agent_product, o.agent_instance_id,
         COALESCE(o.last_event_at, o.started_at) DESC, o.id DESC`, orgID, perInstanceLimit)
	if err != nil {
		return runtime.SessionTree{}, err
	}
	defer rows.Close()

	type agentNode struct {
		data    runtime.SessionTreeAgent
		session int
	}
	type userNode struct {
		data       runtime.SessionTreeUser
		agentOrder []string
		agents     map[string]*agentNode
	}
	type endpointNode struct {
		data      runtime.SessionTreeEndpoint
		userOrder []string
		users     map[string]*userNode
	}

	endpointNodes := map[string]*endpointNode{}
	userNodes := map[string]*userNode{}
	agentNodes := map[string]*agentNode{}

	for rows.Next() {
		var sess runtime.Session
		var endpointID, hostname, ownerName, ownerAccount, endpointStatus string
		var osName, agentVersion string
		var lastSeenAt *time.Time
		var instanceTotal, instanceActive int64
		if err := rows.Scan(
			&sess.ID, &sess.EndpointID, &hostname, &ownerName, &ownerAccount, &endpointStatus,
			&osName, &agentVersion, &lastSeenAt,
			&sess.OSUserID, &sess.AgentInstanceID, &sess.AgentProduct, &sess.NativeSessionID,
			&sess.SessionIDSource, &sess.Status, &sess.Cwd, &sess.TranscriptPath,
			&sess.ParentSessionID, &sess.StartedAt, &sess.EndedAt, &sess.LastEventAt, &sess.RiskScore,
			&instanceTotal, &instanceActive, &sess.Surface,
		); err != nil {
			return runtime.SessionTree{}, err
		}
		endpointID = sess.EndpointID

		ep := endpointNodes[endpointID]
		if ep == nil {
			ep = &endpointNode{
				data: runtime.SessionTreeEndpoint{
					EndpointID:       endpointID,
					Hostname:         hostname,
					EndpointOwner:    runtime.NewEndpointOwner(ownerName, ownerAccount),
					Status:           endpointStatus,
					OS:               osName,
					AgentVersion:     agentVersion,
					LastSeenAt:       lastSeenAt,
					CoverageGapCount: coverageGaps[endpointID],
				},
				users: map[string]*userNode{},
			}
			endpointNodes[endpointID] = ep
		}

		userKey := endpointID + "\x00" + sess.OSUserID
		user := userNodes[userKey]
		if user == nil {
			user = &userNode{
				data:   runtime.SessionTreeUser{OSUserID: sess.OSUserID},
				agents: map[string]*agentNode{},
			}
			userNodes[userKey] = user
			ep.userOrder = append(ep.userOrder, userKey)
			ep.users[userKey] = user
		}

		agentKey := userKey + "\x00" + sess.AgentProduct + "\x00" + sess.AgentInstanceID
		agent := agentNodes[agentKey]
		if agent == nil {
			risk := agentRisks[endpointID+"\x00"+sess.AgentProduct+"\x00"+sess.AgentInstanceID]
			agent = &agentNode{
				data: runtime.SessionTreeAgent{
					AgentProduct:    sess.AgentProduct,
					AgentInstanceID: sess.AgentInstanceID,
					SessionCount:    int(instanceTotal),
					ActiveCount:     int(instanceActive),
					RiskCount:       risk.Risk,
					BlockedCount:    risk.Blocked,
				},
			}
			agentNodes[agentKey] = agent
			user.agentOrder = append(user.agentOrder, agentKey)
			user.agents[agentKey] = agent
		}
		if agent.data.Surface == "" {
			agent.data.Surface = sess.Surface
		} else if sess.Surface != "" && agent.data.Surface != sess.Surface {
			agent.data.Surface = "mixed"
		}
		agent.data.Sessions = append(agent.data.Sessions, sess)
	}
	if err := rows.Err(); err != nil {
		return runtime.SessionTree{}, err
	}

	tree := runtime.SessionTree{
		Endpoints:   make([]runtime.SessionTreeEndpoint, 0, len(endpointNodes)),
		GeneratedAt: time.Now().UTC(),
	}
	for _, ep := range endpointNodes {
		ep.data.Users = make([]runtime.SessionTreeUser, 0, len(ep.userOrder))
		for _, userKey := range ep.userOrder {
			user := ep.users[userKey]
			user.data.Agents = make([]runtime.SessionTreeAgent, 0, len(user.agentOrder))
			for _, agentKey := range user.agentOrder {
				agent := user.agents[agentKey]
				user.data.SessionCount += agent.data.SessionCount
				user.data.ActiveCount += agent.data.ActiveCount
				ep.data.RiskCount += agent.data.RiskCount
				ep.data.BlockedCount += agent.data.BlockedCount
				user.data.Agents = append(user.data.Agents, agent.data)
			}
			sort.SliceStable(user.data.Agents, func(i, j int) bool {
				return user.data.Agents[i].SessionCount > user.data.Agents[j].SessionCount
			})
			ep.data.SessionCount += user.data.SessionCount
			ep.data.ActiveCount += user.data.ActiveCount
			ep.data.Users = append(ep.data.Users, user.data)
		}
		sort.SliceStable(ep.data.Users, func(i, j int) bool {
			return ep.data.Users[i].SessionCount > ep.data.Users[j].SessionCount
		})
		tree.TotalSessions += ep.data.SessionCount
		tree.ActiveSessions += ep.data.ActiveCount
		tree.RiskCount += ep.data.RiskCount
		tree.BlockedCount += ep.data.BlockedCount
		tree.CoverageGapCount += ep.data.CoverageGapCount
		tree.Endpoints = append(tree.Endpoints, ep.data)
	}
	sort.SliceStable(tree.Endpoints, func(i, j int) bool {
		if tree.Endpoints[i].SessionCount != tree.Endpoints[j].SessionCount {
			return tree.Endpoints[i].SessionCount > tree.Endpoints[j].SessionCount
		}
		return tree.Endpoints[i].Hostname < tree.Endpoints[j].Hostname
	})
	return tree, nil
}
