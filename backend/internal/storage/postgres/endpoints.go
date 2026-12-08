package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
)

const endpointFrom = `
FROM endpoints e
LEFT JOIN LATERAL (
    SELECT installation_id, agent_version
    FROM agent_installations
    WHERE endpoint_id = e.id
    ORDER BY created_at DESC
    LIMIT 1
) i ON true
LEFT JOIN LATERAL (
    SELECT r.target_version
    FROM agent_rollout_targets t
    JOIN agent_rollouts r ON r.id = t.rollout_id
    WHERE t.endpoint_id = e.id
      AND t.status IN ('pending','offered','acknowledged','downloading','applying','restarted')
      AND r.status IN ('active','paused')
    ORDER BY t.updated_at DESC, t.id DESC
    LIMIT 1
) tv ON true
LEFT JOIN LATERAL (
    SELECT a.id, a.status,
           COALESCE(NULLIF(a.parameters->>'release_version', ''), a.reason) AS target_version,
           COALESCE(a.result_evidence, '{}'::jsonb) AS result_evidence,
           a.updated_at
    FROM control_actions a
    WHERE a.organization_id = e.organization_id
      AND a.type = 'upgrade'
      AND a.target_type = 'endpoint'
      AND a.target_id = e.id::text
    ORDER BY a.created_at DESC
    LIMIT 1
) up ON true`

// endpointSelect loads the full row including the capability matrix. The
// matrix holds hundreds of entries per endpoint, so list responses use
// endpointSummarySelect unless the caller explicitly asks for capabilities.
const endpointSelect = `
SELECT e.id, e.organization_id, e.hostname, e.os, e.architecture, e.group_id, e.status,
       e.policy_version, e.spool_depth, e.last_heartbeat_at, e.last_seen_at, e.created_at, e.capabilities,
       COALESCE(i.installation_id, ''), COALESCE(i.agent_version, ''),
       COALESCE(tv.target_version, ''),
       e.owner_name, e.owner_account,
       COALESCE(up.id::text, ''), COALESCE(up.status, ''), up.result_evidence, up.updated_at,
       COALESCE(up.target_version, '')` + endpointFrom

// endpointSummarySelect returns the same row without e.capabilities, so the
// console list neither transfers nor parses the stored JSON matrix.
const endpointSummarySelect = `
SELECT e.id, e.organization_id, e.hostname, e.os, e.architecture, e.group_id, e.status,
       e.policy_version, e.spool_depth, e.last_heartbeat_at, e.last_seen_at, e.created_at,
       COALESCE(i.installation_id, ''), COALESCE(i.agent_version, ''),
       COALESCE(tv.target_version, ''),
       e.owner_name, e.owner_account,
       COALESCE(up.id::text, ''), COALESCE(up.status, ''), up.result_evidence, up.updated_at,
       COALESCE(up.target_version, '')` + endpointFrom

// decodeUpgradeEvidence extracts the Agent-reported progress fields stored in
// control_actions.result_evidence. Unknown shapes are treated as absent.
func decodeUpgradeEvidence(raw []byte) (stage, outcome, reason string) {
	if len(raw) == 0 {
		return "", "", ""
	}
	var evidence map[string]any
	if err := json.Unmarshal(raw, &evidence); err != nil {
		return "", "", ""
	}
	stage, _ = evidence["stage"].(string)
	outcome, _ = evidence["outcome"].(string)
	reason, _ = evidence["reason"].(string)
	return stage, outcome, reason
}

// endpointUpgradeFromScan fills the latest upgrade action decoration, if any.
func endpointUpgradeFromScan(targetVersion, actionID, status string, evidence []byte, updatedAt *time.Time) *inventory.EndpointUpgrade {
	if actionID == "" && status == "" {
		return nil
	}
	stage, outcome, reason := decodeUpgradeEvidence(evidence)
	return &inventory.EndpointUpgrade{
		ActionID:      actionID,
		TargetVersion: targetVersion,
		Status:        status,
		Stage:         stage,
		Outcome:       outcome,
		Reason:        reason,
		UpdatedAt:     updatedAt,
	}
}

// upgradeTargetRelevant reports whether target is still ahead of the reported
// agent version. An action or plan whose target is not above the installed
// version is history; rendering it as current state produces a row like
// "Agent v0.8.2 / 目标版本 v0.8.1 升级成功".
func upgradeTargetRelevant(agentVersion, target string) bool {
	target = strings.TrimSpace(target)
	if target == "" {
		return false
	}
	agentVersion = strings.TrimSpace(agentVersion)
	if agentVersion == "" {
		return true
	}
	return rollout.CompareVersions(agentVersion, target) < 0
}

// resolveUpgradeTarget keeps the rollout target while it is still ahead of the
// installed version, falls back to the latest upgrade action's target, and
// drops the action decoration once the endpoint already reached it.
func resolveUpgradeTarget(e *inventory.Endpoint, actionTarget, actionID, status string, evidence []byte, updatedAt *time.Time) {
	rolloutTarget := strings.TrimSpace(e.TargetAgentVersion)
	if upgradeTargetRelevant(e.AgentVersion, actionTarget) {
		e.Upgrade = endpointUpgradeFromScan(actionTarget, actionID, status, evidence, updatedAt)
	}
	switch {
	case upgradeTargetRelevant(e.AgentVersion, rolloutTarget):
		e.TargetAgentVersion = rolloutTarget
	case upgradeTargetRelevant(e.AgentVersion, actionTarget):
		e.TargetAgentVersion = strings.TrimSpace(actionTarget)
	default:
		e.TargetAgentVersion = ""
	}
}

func scanEndpoint(row rowScanner) (inventory.Endpoint, error) {
	var e inventory.Endpoint
	var caps []byte
	var ownerName, ownerAccount string
	var upgradeActionID, upgradeStatus, upgradeTargetVersion string
	var upgradeEvidence []byte
	var upgradeUpdatedAt *time.Time
	err := row.Scan(
		&e.ID, &e.OrganizationID, &e.Hostname, &e.OS, &e.Architecture, &e.GroupID,
		&e.Status, &e.PolicyVersion, &e.SpoolDepth, &e.LastHeartbeatAt, &e.LastSeenAt, &e.CreatedAt, &caps,
		&e.InstallationID, &e.AgentVersion, &e.TargetAgentVersion,
		&ownerName, &ownerAccount,
		&upgradeActionID, &upgradeStatus, &upgradeEvidence, &upgradeUpdatedAt, &upgradeTargetVersion,
	)
	if err == nil && len(caps) > 0 {
		_ = json.Unmarshal(caps, &e.Capabilities)
	}
	if e.Capabilities == nil {
		e.Capabilities = []inventory.Capability{}
	}
	if ownerName != "" {
		e.Owner = &inventory.EndpointOwner{Name: ownerName, Account: ownerAccount}
	}
	if err == nil {
		resolveUpgradeTarget(&e, upgradeTargetVersion, upgradeActionID, upgradeStatus, upgradeEvidence, upgradeUpdatedAt)
	}
	return e, err
}

// scanEndpointSummary scans endpointSummarySelect rows: identical to
// scanEndpoint but without the capability matrix. Capabilities stays nil and is
// omitted from the JSON response.
func scanEndpointSummary(row rowScanner) (inventory.Endpoint, error) {
	var e inventory.Endpoint
	var ownerName, ownerAccount string
	var upgradeActionID, upgradeStatus, upgradeTargetVersion string
	var upgradeEvidence []byte
	var upgradeUpdatedAt *time.Time
	err := row.Scan(
		&e.ID, &e.OrganizationID, &e.Hostname, &e.OS, &e.Architecture, &e.GroupID,
		&e.Status, &e.PolicyVersion, &e.SpoolDepth, &e.LastHeartbeatAt, &e.LastSeenAt, &e.CreatedAt,
		&e.InstallationID, &e.AgentVersion, &e.TargetAgentVersion,
		&ownerName, &ownerAccount,
		&upgradeActionID, &upgradeStatus, &upgradeEvidence, &upgradeUpdatedAt, &upgradeTargetVersion,
	)
	if ownerName != "" {
		e.Owner = &inventory.EndpointOwner{Name: ownerName, Account: ownerAccount}
	}
	if err == nil {
		resolveUpgradeTarget(&e, upgradeTargetVersion, upgradeActionID, upgradeStatus, upgradeEvidence, upgradeUpdatedAt)
	}
	return e, err
}

// endpointFilterConditions appends the filters shared by ListEndpoints and
// CountEndpoints. Query matches the hostname or an observed asset's name,
// source path or product, so server-side search keeps the console behavior.
func endpointFilterConditions(q string, args *[]any, filter inventory.EndpointFilter) string {
	if filter.Status != "" {
		*args = append(*args, string(filter.Status))
		q += fmt.Sprintf(` AND e.status = $%d`, len(*args))
	}
	if filter.GroupID != "" {
		*args = append(*args, filter.GroupID)
		q += fmt.Sprintf(` AND e.group_id = $%d`, len(*args))
	}
	if filter.OS != "" {
		*args = append(*args, filter.OS)
		q += fmt.Sprintf(` AND e.os = $%d`, len(*args))
	}
	if filter.AgentProduct != "" {
		*args = append(*args, filter.AgentProduct)
		q += fmt.Sprintf(` AND EXISTS (SELECT 1 FROM endpoint_asset_observations o
			WHERE o.organization_id = e.organization_id AND o.endpoint_id = e.id AND o.agent_product = $%d)`, len(*args))
	}
	if filter.DepartmentID != "" {
		*args = append(*args, filter.DepartmentID)
		deptParam := len(*args)
		if filter.IncludeDescendants {
			// $1 is the organization ID in both ListEndpoints and
			// CountEndpoints, so the recursive CTE stays organization-scoped.
			q += fmt.Sprintf(` AND e.group_id IN (
				WITH RECURSIVE sub AS (
					SELECT id FROM endpoint_groups WHERE organization_id = $1 AND id = $%d
					UNION ALL
					SELECT g.id FROM endpoint_groups g
					JOIN sub ON g.parent_id = sub.id
					WHERE g.organization_id = $1
				)
				SELECT id FROM sub)`, deptParam)
		} else {
			q += fmt.Sprintf(` AND e.group_id = $%d`, deptParam)
		}
	}
	if filter.Unassigned {
		q += ` AND e.group_id IS NULL`
	}
	if filter.Query != "" {
		*args = append(*args, "%"+filter.Query+"%")
		pattern := len(*args)
		q += fmt.Sprintf(` AND (e.hostname ILIKE $%d OR e.owner_name ILIKE $%d OR e.owner_account ILIKE $%d OR EXISTS (
			SELECT 1 FROM endpoint_asset_observations o
			JOIN assets a ON a.id = o.asset_id AND a.organization_id = o.organization_id
			WHERE o.organization_id = e.organization_id AND o.endpoint_id = e.id
			  AND (a.name ILIKE $%d OR o.source_path ILIKE $%d OR o.agent_product ILIKE $%d)))`,
			pattern, pattern, pattern, pattern, pattern, pattern)
	}
	return q
}

func (s *Store) ListEndpoints(ctx context.Context, orgID, cursor string, limit int, filter inventory.EndpointFilter) ([]inventory.Endpoint, string, error) {
	return s.listEndpoints(ctx, endpointSelect, orgID, cursor, limit, filter, scanEndpoint)
}

// ListEndpointSummaries returns console list rows without the capability
// matrix. The stored matrix is tens of kilobytes per endpoint; skipping it
// avoids reading, parsing and serializing hundreds of capability entries per
// row. Ordering, filtering and cursor semantics match ListEndpoints.
func (s *Store) ListEndpointSummaries(ctx context.Context, orgID, cursor string, limit int, filter inventory.EndpointFilter) ([]inventory.Endpoint, string, error) {
	return s.listEndpoints(ctx, endpointSummarySelect, orgID, cursor, limit, filter, scanEndpointSummary)
}

func (s *Store) listEndpoints(ctx context.Context, selectQuery, orgID, cursor string, limit int, filter inventory.EndpointFilter, scan func(rowScanner) (inventory.Endpoint, error)) ([]inventory.Endpoint, string, error) {
	if limit <= 0 {
		limit = 50
	}
	q := selectQuery + ` WHERE e.organization_id = $1`
	args := []any{orgID}
	q = endpointFilterConditions(q, &args, filter)
	if cursor != "" {
		args = append(args, cursor)
		q += fmt.Sprintf(` AND e.id > $%d`, len(args))
	}
	args = append(args, limit+1)
	q += fmt.Sprintf(` ORDER BY e.id ASC LIMIT $%d`, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	var endpoints []inventory.Endpoint
	for rows.Next() {
		e, err := scan(rows)
		if err != nil {
			return nil, "", err
		}
		endpoints = append(endpoints, e)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	next := ""
	if len(endpoints) > limit {
		endpoints = endpoints[:limit]
		next = endpoints[limit-1].ID
	}
	return endpoints, next, nil
}

func (s *Store) CountEndpoints(ctx context.Context, orgID string, filter inventory.EndpointFilter) (int, error) {
	q := `SELECT COUNT(*) FROM endpoints e WHERE e.organization_id = $1`
	args := []any{orgID}
	q = endpointFilterConditions(q, &args, filter)
	var total int
	if err := s.pool.QueryRow(ctx, q, args...).Scan(&total); err != nil {
		return 0, err
	}
	return total, nil
}

func (s *Store) GetEndpoint(ctx context.Context, orgID, endpointID string) (inventory.Endpoint, error) {
	e, err := scanEndpoint(s.pool.QueryRow(ctx,
		endpointSelect+` WHERE e.organization_id = $1 AND e.id = $2`, orgID, endpointID))
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.Endpoint{}, inventory.ErrNotFound
	}
	return e, err
}

func scanGroup(row rowScanner) (inventory.EndpointGroup, error) {
	var g inventory.EndpointGroup
	var labels []byte
	err := row.Scan(&g.ID, &g.OrganizationID, &g.Name, &labels, &g.CreatedAt)
	if err != nil {
		return g, err
	}
	if len(labels) > 0 {
		if err := json.Unmarshal(labels, &g.Labels); err != nil {
			return g, err
		}
	}
	return g, nil
}

func (s *Store) ListEndpointGroups(ctx context.Context, orgID, cursor string, limit int) ([]inventory.EndpointGroup, string, error) {
	if limit <= 0 {
		limit = 50
	}
	q := `SELECT id, organization_id, name, labels, created_at FROM endpoint_groups WHERE organization_id = $1`
	args := []any{orgID}
	if cursor != "" {
		args = append(args, cursor)
		q += fmt.Sprintf(` AND id > $%d`, len(args))
	}
	args = append(args, limit+1)
	q += fmt.Sprintf(` ORDER BY id ASC LIMIT $%d`, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	var groups []inventory.EndpointGroup
	for rows.Next() {
		g, err := scanGroup(rows)
		if err != nil {
			return nil, "", err
		}
		groups = append(groups, g)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	next := ""
	if len(groups) > limit {
		groups = groups[:limit]
		next = groups[limit-1].ID
	}
	return groups, next, nil
}

func (s *Store) GetEndpointGroup(ctx context.Context, orgID, groupID string) (inventory.EndpointGroup, error) {
	g, err := scanGroup(s.pool.QueryRow(ctx,
		`SELECT id, organization_id, name, labels, created_at FROM endpoint_groups WHERE organization_id = $1 AND id = $2`,
		orgID, groupID))
	if errors.Is(err, pgx.ErrNoRows) {
		return inventory.EndpointGroup{}, inventory.ErrNotFound
	}
	return g, err
}

func (s *Store) CreateEndpointGroup(ctx context.Context, orgID string, input inventory.EndpointGroupCreate) (inventory.EndpointGroup, error) {
	labels, err := json.Marshal(input.Labels)
	if err != nil {
		return inventory.EndpointGroup{}, err
	}
	var id string
	err = s.pool.QueryRow(ctx, `
INSERT INTO endpoint_groups (organization_id, name, labels) VALUES ($1, $2, $3)
RETURNING id`, orgID, input.Name, labels).Scan(&id)
	if err != nil {
		if isUniqueViolation(err) {
			return inventory.EndpointGroup{}, fmt.Errorf("设备组名已存在: %s", input.Name)
		}
		return inventory.EndpointGroup{}, err
	}
	return s.GetEndpointGroup(ctx, orgID, id)
}

func (s *Store) UpdateEndpointGroup(ctx context.Context, orgID, groupID string, input inventory.EndpointGroupCreate) (inventory.EndpointGroup, error) {
	labels, err := json.Marshal(input.Labels)
	if err != nil {
		return inventory.EndpointGroup{}, err
	}
	tag, err := s.pool.Exec(ctx, `
UPDATE endpoint_groups SET name = $1, labels = $2 WHERE organization_id = $3 AND id = $4`,
		input.Name, labels, orgID, groupID)
	if err != nil {
		if isUniqueViolation(err) {
			return inventory.EndpointGroup{}, fmt.Errorf("设备组名已存在: %s", input.Name)
		}
		return inventory.EndpointGroup{}, err
	}
	if tag.RowsAffected() == 0 {
		return inventory.EndpointGroup{}, inventory.ErrNotFound
	}
	return s.GetEndpointGroup(ctx, orgID, groupID)
}

// SetEndpointCapabilities merges the reported capability matrix into the
// endpoint's stored matrix. Entries sharing (agent_product, surface) with the
// report are replaced; other products and surfaces are preserved, so a Codex
// report cannot erase Claude Code capabilities on the same host. A report
// without any agent_product comes from a legacy agent and replaces the whole
// matrix, preserving the previous behavior.
func (s *Store) SetEndpointCapabilities(ctx context.Context, orgID, endpointID string, caps []inventory.Capability) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var raw []byte
	if err := tx.QueryRow(ctx,
		`SELECT capabilities FROM endpoints WHERE organization_id = $1 AND id = $2 FOR UPDATE`,
		orgID, endpointID).Scan(&raw); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return inventory.ErrNotFound
		}
		return err
	}
	var existing []inventory.Capability
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &existing); err != nil {
			return fmt.Errorf("解析端点现有能力列表: %w", err)
		}
	}
	data, err := json.Marshal(mergeCapabilities(existing, caps))
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx,
		`UPDATE endpoints SET capabilities = $1 WHERE organization_id = $2 AND id = $3`,
		data, orgID, endpointID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// CountEndpointsWithCapability counts the organization's endpoints whose
// reported capability matrix contains the given capability/state pair. It backs
// the egress publish guard: a block policy that no endpoint can consume must
// not be presented as protecting anything.
func (s *Store) CountEndpointsWithCapability(ctx context.Context, orgID, capability, state string) (int, error) {
	var count int
	err := s.pool.QueryRow(ctx, `
SELECT count(*)
FROM endpoints e
CROSS JOIN LATERAL jsonb_array_elements(e.capabilities) AS c
WHERE e.organization_id = $1
  AND lower(c->>'capability') = lower($2)
  AND lower(c->>'state') = lower($3)`, orgID, capability, state).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("统计端点能力: %w", err)
	}
	return count, nil
}

// CountEndpointEgressReadiness groups the organization's live endpoints by
// whether their reported policy:egress:v1 capability allows the delivery layer
// to include the egress section. Only an explicit "supported" state delivers;
// every other state and endpoints without the capability are counted separately
// so the console can explain a withheld policy instead of guessing.
func (s *Store) CountEndpointEgressReadiness(ctx context.Context, orgID string) (inventory.EndpointEgressReadiness, error) {
	var out inventory.EndpointEgressReadiness
	err := s.pool.QueryRow(ctx, `
WITH per_endpoint AS (
  SELECT (
    SELECT c->>'state'
    FROM jsonb_array_elements(e.capabilities) c
    WHERE lower(c->>'capability') = 'policy:egress:v1'
    LIMIT 1
  ) AS state
  FROM endpoints e
  WHERE e.organization_id = $1
    AND e.status NOT IN ('revoked', 'uninstalling', 'uninstalled', 'uninstall_failed', 'uninstall_partial')
)
SELECT
  count(*),
  count(*) FILTER (WHERE lower(state) = 'supported'),
  count(*) FILTER (WHERE lower(state) IN ('unsupported', 'permission_denied', 'failed', 'managed_override')),
  count(*) FILTER (WHERE state IS NULL OR lower(state) NOT IN ('supported', 'unsupported', 'permission_denied', 'failed', 'managed_override'))
FROM per_endpoint`, orgID).Scan(&out.Total, &out.Supported, &out.Unsupported, &out.PendingReview)
	if err != nil {
		return inventory.EndpointEgressReadiness{}, fmt.Errorf("统计端点出口能力: %w", err)
	}
	return out, nil
}

// mergeCapabilities replaces entries that share (agent_product, surface) with
// the incoming report while retaining every other entry. When the incoming
// report has no agent_product at all it is treated as legacy and returned
// as-is (a whole-matrix replace).
func mergeCapabilities(existing, incoming []inventory.Capability) []inventory.Capability {
	scoped := false
	for _, c := range incoming {
		if c.AgentProduct != "" {
			scoped = true
			break
		}
	}
	if !scoped {
		return incoming
	}
	type surfaceKey struct{ product, surface string }
	replaced := make(map[surfaceKey]struct{}, len(incoming))
	reportedProduct := make(map[string]struct{}, len(incoming))
	for _, c := range incoming {
		replaced[surfaceKey{c.AgentProduct, c.Surface}] = struct{}{}
		if c.AgentProduct != "" && c.Surface != "" {
			reportedProduct[c.AgentProduct] = struct{}{}
		}
	}
	out := make([]inventory.Capability, 0, len(existing)+len(incoming))
	for _, c := range existing {
		if _, ok := replaced[surfaceKey{c.AgentProduct, c.Surface}]; ok {
			continue
		}
		// 能力探测超时产生的占位条目没有 surface；同一产品随后成功上报时
		// 必须丢弃，否则旧占位会与真实结果并存。
		if c.Surface == "" && c.AgentProduct != "" {
			if _, ok := reportedProduct[c.AgentProduct]; ok {
				continue
			}
		}
		out = append(out, c)
	}
	return append(out, incoming...)
}
