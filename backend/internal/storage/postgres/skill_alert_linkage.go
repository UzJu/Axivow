package postgres

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// alertSessionRef is the internal session resolved from an alert scope.
type alertSessionRef struct {
	ID               string
	EndpointID       string
	EndpointHostname string
	OwnerName        string
	OwnerAccount     string
	AgentProduct     string
	NativeSessionID  string
	Status           string
}

// EndpointOwner returns the projected owner, or nil when none is registered.
func (r alertSessionRef) EndpointOwner() *runtime.EndpointOwner {
	return runtime.NewEndpointOwner(r.OwnerName, r.OwnerAccount)
}

// resolveAlertSessionRefs prefers the internal runtime_session_id. The native
// session id + endpoint fallback is only used when the internal id is absent or
// no longer resolves. Multiple fallback rows are all kept instead of silently
// choosing one.
func (s *Store) resolveAlertSessionRefs(ctx context.Context, orgID string, scope runtime.AlertScope) ([]alertSessionRef, string, error) {
	if scope.RuntimeSessionID != "" {
		ref, err := s.alertSessionRefByID(ctx, orgID, scope.RuntimeSessionID)
		if err == nil {
			return []alertSessionRef{ref}, "告警会话由内部会话 ID 关联", nil
		}
		if !errors.Is(err, runtime.ErrNotFound) {
			return nil, "", err
		}
	}
	if scope.EndpointID == "" || scope.SessionID == "" {
		return nil, "告警作用域缺少可用的内部会话或原生会话 + 端点，无法读取会话内 Skill 调用", nil
	}
	refs, err := s.alertSessionRefsByNative(ctx, orgID, scope.EndpointID, scope.SessionID, scope.AgentProduct)
	if err != nil {
		return nil, "", err
	}
	if len(refs) == 0 {
		return nil, "告警的原生会话 + 端点未匹配到内部会话，无法读取会话内 Skill 调用", nil
	}
	return refs, "告警会话由原生会话 ID + 端点关联", nil
}

func (s *Store) alertSessionRefByID(ctx context.Context, orgID, sessionID string) (alertSessionRef, error) {
	var ref alertSessionRef
	err := s.pool.QueryRow(ctx, `
SELECT s.id, s.endpoint_id, COALESCE(e.hostname, ''), COALESCE(e.owner_name, ''),
       COALESCE(e.owner_account, ''), s.agent_product,
       s.native_session_id, s.status
FROM agent_sessions s
LEFT JOIN endpoints e ON e.id = s.endpoint_id AND e.organization_id = s.organization_id
WHERE s.organization_id = $1 AND s.id = $2`, orgID, sessionID).Scan(
		&ref.ID, &ref.EndpointID, &ref.EndpointHostname, &ref.OwnerName, &ref.OwnerAccount, &ref.AgentProduct,
		&ref.NativeSessionID, &ref.Status)
	if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
		return alertSessionRef{}, runtime.ErrNotFound
	}
	return ref, err
}

func (s *Store) alertSessionRefsByNative(ctx context.Context, orgID, endpointID, nativeSessionID, agentProduct string) ([]alertSessionRef, error) {
	rows, err := s.pool.Query(ctx, `
SELECT s.id, s.endpoint_id, COALESCE(e.hostname, ''), COALESCE(e.owner_name, ''),
       COALESCE(e.owner_account, ''), s.agent_product,
       s.native_session_id, s.status
FROM agent_sessions s
LEFT JOIN endpoints e ON e.id = s.endpoint_id AND e.organization_id = s.organization_id
WHERE s.organization_id = $1 AND s.endpoint_id = $2 AND s.native_session_id = $3
  AND ($4 = '' OR s.agent_product = $4)
ORDER BY COALESCE(s.last_event_at, s.started_at) DESC, s.id DESC
LIMIT $5`, orgID, endpointID, nativeSessionID, agentProduct, alertSessionFallbackMax)
	if isInvalidUUID(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []alertSessionRef
	for rows.Next() {
		var ref alertSessionRef
		if err := rows.Scan(&ref.ID, &ref.EndpointID, &ref.EndpointHostname,
			&ref.OwnerName, &ref.OwnerAccount, &ref.AgentProduct,
			&ref.NativeSessionID, &ref.Status); err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}

// sessionSkillInvocation is one Skill name invoked in a session, grouped by
// the event-reported product so a mixed-product endpoint cannot silently merge
// two different installations.
type sessionSkillInvocation struct {
	SessionID       string
	AgentProduct    string
	Name            string
	InvocationCount int64
	LastInvokedAt   time.Time
}

func (s *Store) sessionSkillInvocations(ctx context.Context, orgID string, sessionIDs []string, limit int) ([]sessionSkillInvocation, error) {
	if len(sessionIDs) == 0 {
		return nil, nil
	}
	placeholders := make([]string, len(sessionIDs))
	args := []any{orgID}
	for i, id := range sessionIDs {
		args = append(args, id)
		placeholders[i] = fmt.Sprintf("$%d", len(args))
	}
	args = append(args, limit)
	// 与正向调用列表共用同一抽取规则（skillInvocationFacts），避免两套条件
	// 对同一事件给出不同计数。
	q := fmt.Sprintf(`%s
SELECT si.session_id::text, si.agent_product, si.skill_name,
       COUNT(*) FILTER (WHERE si.outcome = 'loaded') AS invocation_count,
       MAX(si.observed_at) AS last_invoked_at
FROM skill_invocations si
WHERE si.session_id IN (%s)
  AND si.outcome = 'loaded'
GROUP BY si.session_id, si.agent_product, si.skill_name
ORDER BY invocation_count DESC, last_invoked_at DESC, si.skill_name ASC
LIMIT $%d`, skillInvocationFacts, strings.Join(placeholders, ", "), len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []sessionSkillInvocation
	for rows.Next() {
		var inv sessionSkillInvocation
		if err := rows.Scan(&inv.SessionID, &inv.AgentProduct, &inv.Name,
			&inv.InvocationCount, &inv.LastInvokedAt); err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

// observedSkillCandidates returns the Skill assets observed on exactly one
// endpoint whose name matches. The effective asset product is the observation
// product when present, otherwise the organization-level asset product.
func (s *Store) observedSkillCandidates(ctx context.Context, orgID, endpointID, name, eventProduct string) ([]runtime.SkillAssetCandidate, error) {
	rows, err := s.pool.Query(ctx, `
SELECT DISTINCT ON (a.id)
       a.id, a.name, COALESCE(v.version, ''), COALESCE(o.source_path, ''),
       COALESCE(NULLIF(o.agent_product, ''), a.agent_product)
FROM assets a
JOIN endpoint_asset_observations o
  ON o.asset_id = a.id AND o.organization_id = a.organization_id
 AND o.endpoint_id = $2 AND o.state = 'observed'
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
		var c runtime.SkillAssetCandidate
		if err := rows.Scan(&c.AssetID, &c.Name, &c.Version, &c.SourcePath, &c.AgentProduct); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SourcePath != out[j].SourcePath {
			return out[i].SourcePath < out[j].SourcePath
		}
		return out[i].AssetID < out[j].AssetID
	})
	return out, nil
}

func (s *Store) linkedSessionAlertCount(ctx context.Context, orgID string, ref alertSessionRef) (int64, error) {
	var count int64
	err := s.pool.QueryRow(ctx, `
SELECT COUNT(*) FROM runtime_alerts
WHERE organization_id = $1 AND (
  ($2 <> '' AND scope->>'runtime_session_id' = $2)
  OR ($3 <> '' AND scope->>'session_id' = $3 AND scope->>'endpoint_id' = $4)
)`, orgID, ref.ID, ref.NativeSessionID, ref.EndpointID).Scan(&count)
	return count, err
}

// ListAlertRelatedSkills resolves the alert session, reads the Skill names
// invoked in it, and matches them exactly against Skill assets observed on the
// same endpoint. Unmatched names are returned explicitly instead of being
// dropped or assigned to another endpoint's asset.
func (s *Store) ListAlertRelatedSkills(ctx context.Context, orgID, alertID string, limit int) (runtime.AlertRelatedSkills, error) {
	alert, err := s.GetAlert(ctx, orgID, alertID)
	if err != nil {
		return runtime.AlertRelatedSkills{}, err
	}
	limit = boundedSkillLinkageLimit(limit)
	result := runtime.AlertRelatedSkills{
		AlertID:   alertID,
		Matched:   []runtime.AlertRelatedSkill{},
		Unmatched: []runtime.UnmatchedSkillName{},
		Basis: []string{
			"Skill 名称取 Claude 的 PreToolUse/Skill 调用，或结构化 skill_invocation 事实（outcome=loaded）",
			"attempted/failed 与目录发布不构成调用；只匹配同一端点 state='observed' 的同名 Skill 资产",
			"其他终端或产品的同名资产不计入",
		},
		Note: runtime.AlertSkillLinkageNote,
	}

	refs, basis, err := s.resolveAlertSessionRefs(ctx, orgID, alert.Scope)
	if err != nil {
		return runtime.AlertRelatedSkills{}, err
	}
	result.Basis = append([]string{basis}, result.Basis...)
	if len(refs) == 0 {
		return result, nil
	}
	result.SessionID = refs[0].ID

	refByID := make(map[string]alertSessionRef, len(refs))
	alertCounts := make(map[string]int64, len(refs))
	sessionIDs := make([]string, 0, len(refs))
	for _, ref := range refs {
		refByID[ref.ID] = ref
		sessionIDs = append(sessionIDs, ref.ID)
		count, err := s.linkedSessionAlertCount(ctx, orgID, ref)
		if err != nil {
			return runtime.AlertRelatedSkills{}, err
		}
		alertCounts[ref.ID] = count
	}

	invocations, err := s.sessionSkillInvocations(ctx, orgID, sessionIDs, limit)
	if err != nil {
		return runtime.AlertRelatedSkills{}, err
	}

	matchedIndex := make(map[string]int)
	for _, inv := range invocations {
		ref, ok := refByID[inv.SessionID]
		if !ok {
			continue
		}
		candidates, err := s.observedSkillCandidates(ctx, orgID, ref.EndpointID, inv.Name, inv.AgentProduct)
		if err != nil {
			return runtime.AlertRelatedSkills{}, err
		}
		if len(candidates) == 0 {
			reason := "该终端未观测到同名 Skill 资产"
			if inv.AgentProduct != "" {
				reason += "（事件产品 " + inv.AgentProduct + "；其他终端或产品的同名资产不计入）"
			} else {
				reason += "（其他终端或产品的同名资产不计入）"
			}
			result.Unmatched = append(result.Unmatched, runtime.UnmatchedSkillName{
				Name:             inv.Name,
				InvocationCount:  inv.InvocationCount,
				LastInvokedAt:    inv.LastInvokedAt,
				EndpointID:       ref.EndpointID,
				EndpointHostname: ref.EndpointHostname,
				EndpointOwner:    ref.EndpointOwner(),
				Reason:           reason,
			})
			continue
		}
		ambiguous := len(candidates) > 1
		for _, candidate := range candidates {
			key := inv.SessionID + "\x00" + candidate.AssetID
			if idx, ok := matchedIndex[key]; ok {
				result.Matched[idx].InvocationCount += inv.InvocationCount
				if inv.LastInvokedAt.After(result.Matched[idx].LastInvokedAt) {
					result.Matched[idx].LastInvokedAt = inv.LastInvokedAt
				}
				continue
			}
			evidence := []string{
				"tool_input.skill=" + inv.Name,
				fmt.Sprintf("会话内调用 %d 次", inv.InvocationCount),
			}
			if inv.AgentProduct != "" && candidate.AgentProduct != "" {
				evidence = append(evidence, "事件 agent_product="+inv.AgentProduct+" 与资产产品一致")
			}
			if candidate.SourcePath != "" {
				evidence = append(evidence, "该终端已观测同名 Skill（source_path="+candidate.SourcePath+"）")
			} else {
				evidence = append(evidence, "该终端已观测同名 Skill（安装路径未上报）")
			}
			if ambiguous {
				evidence = append(evidence, fmt.Sprintf("该端点存在 %d 个同名资产候选，未自动选择", len(candidates)))
			}
			entry := runtime.AlertRelatedSkill{
				AssetID:          candidate.AssetID,
				Name:             candidate.Name,
				Version:          candidate.Version,
				SourcePath:       candidate.SourcePath,
				AgentProduct:     candidate.AgentProduct,
				EndpointID:       ref.EndpointID,
				EndpointHostname: ref.EndpointHostname,
				EndpointOwner:    ref.EndpointOwner(),
				SessionID:        ref.ID,
				NativeSessionID:  ref.NativeSessionID,
				InvocationCount:  inv.InvocationCount,
				LastInvokedAt:    inv.LastInvokedAt,
				AlertCount:       alertCounts[ref.ID],
				Evidence:         evidence,
				Ambiguous:        ambiguous,
			}
			if ambiguous {
				entry.Candidates = candidates
			}
			matchedIndex[key] = len(result.Matched)
			result.Matched = append(result.Matched, entry)
		}
	}

	sort.SliceStable(result.Matched, func(i, j int) bool {
		if !result.Matched[i].LastInvokedAt.Equal(result.Matched[j].LastInvokedAt) {
			return result.Matched[i].LastInvokedAt.After(result.Matched[j].LastInvokedAt)
		}
		if result.Matched[i].Name != result.Matched[j].Name {
			return result.Matched[i].Name < result.Matched[j].Name
		}
		return result.Matched[i].AssetID < result.Matched[j].AssetID
	})
	sort.SliceStable(result.Unmatched, func(i, j int) bool {
		if !result.Unmatched[i].LastInvokedAt.Equal(result.Unmatched[j].LastInvokedAt) {
			return result.Unmatched[i].LastInvokedAt.After(result.Unmatched[j].LastInvokedAt)
		}
		return result.Unmatched[i].Name < result.Unmatched[j].Name
	})
	return result, nil
}
