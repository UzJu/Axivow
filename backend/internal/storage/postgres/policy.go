package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/policy"
)

func scanPolicy(row rowScanner) (policy.Policy, error) {
	var p policy.Policy
	err := row.Scan(&p.ID, &p.OrganizationID, &p.Name, &p.Category, &p.Mode, &p.Status, &p.CurrentRevision, &p.CreatedAt, &p.UpdatedAt)
	return p, err
}

const policyColumns = `id, organization_id, name, category, mode, status, current_revision, created_at, updated_at`

func (s *Store) ListPolicies(ctx context.Context, orgID, cursor string, limit int) ([]policy.Policy, string, error) {
	if limit <= 0 {
		limit = 50
	}
	q := `SELECT ` + policyColumns + `
FROM policies WHERE organization_id = $1`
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
	var out []policy.Policy
	for rows.Next() {
		p, err := scanPolicy(rows)
		if err != nil {
			return nil, "", err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(out) > limit {
		out = out[:limit]
		next = out[limit-1].ID
	}
	return out, next, nil
}

func (s *Store) GetPolicy(ctx context.Context, orgID, policyID string) (policy.Policy, error) {
	p, err := scanPolicy(s.pool.QueryRow(ctx,
		`SELECT `+policyColumns+`
FROM policies WHERE organization_id = $1 AND id = $2`, orgID, policyID))
	if errors.Is(err, pgx.ErrNoRows) {
		return policy.Policy{}, policy.ErrNotFound
	}
	return p, err
}

func (s *Store) GetPolicyByCategory(ctx context.Context, orgID, category string) (policy.Policy, error) {
	p, err := scanPolicy(s.pool.QueryRow(ctx,
		`SELECT `+policyColumns+`
FROM policies WHERE organization_id = $1 AND category = $2
ORDER BY created_at ASC LIMIT 1`, orgID, category))
	if errors.Is(err, pgx.ErrNoRows) {
		return policy.Policy{}, policy.ErrNotFound
	}
	return p, err
}

func (s *Store) CreatePolicy(ctx context.Context, orgID, name, category string) (policy.Policy, error) {
	if category == "" {
		category = policy.CategoryRuntime
	}
	var id string
	if err := s.pool.QueryRow(ctx,
		`INSERT INTO policies (organization_id, name, category) VALUES ($1, $2, $3) RETURNING id`,
		orgID, name, category).Scan(&id); err != nil {
		return policy.Policy{}, err
	}
	return s.GetPolicy(ctx, orgID, id)
}

func (s *Store) UpsertRevision(ctx context.Context, orgID, policyID string, revision int, yamlText, hash string) (policy.Revision, error) {
	_, err := s.pool.Exec(ctx, `
INSERT INTO policy_revisions (organization_id, policy_id, revision, policy_yaml, hash)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (policy_id, revision) DO UPDATE SET policy_yaml = EXCLUDED.policy_yaml, hash = EXCLUDED.hash`,
		orgID, policyID, revision, yamlText, hash)
	if err != nil {
		return policy.Revision{}, err
	}
	_, err = s.pool.Exec(ctx,
		`UPDATE policies SET current_revision = GREATEST(current_revision, $1), updated_at = now() WHERE id = $2 AND organization_id = $3`,
		revision, policyID, orgID)
	if err != nil {
		return policy.Revision{}, err
	}
	return s.GetRevision(ctx, orgID, policyID, revision)
}

func (s *Store) GetRevision(ctx context.Context, orgID, policyID string, revision int) (policy.Revision, error) {
	var r policy.Revision
	err := s.pool.QueryRow(ctx, `
SELECT id, organization_id, policy_id, revision, policy_yaml, hash, status, created_at
FROM policy_revisions WHERE organization_id = $1 AND policy_id = $2 AND revision = $3`,
		orgID, policyID, revision).Scan(&r.ID, &r.OrganizationID, &r.PolicyID, &r.Revision, &r.PolicyYAML, &r.Hash, &r.Status, &r.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return policy.Revision{}, policy.ErrNotFound
	}
	return r, err
}

// PublishedRevision returns the newest published revision of one policy.
func (s *Store) PublishedRevision(ctx context.Context, orgID, policyID string) (policy.Revision, bool, error) {
	var r policy.Revision
	err := s.pool.QueryRow(ctx, `
SELECT id, organization_id, policy_id, revision, policy_yaml, hash, status, created_at
FROM policy_revisions
WHERE organization_id = $1 AND policy_id = $2
  AND status IN ('observe_published', 'block_published')
ORDER BY created_at DESC, revision DESC
LIMIT 1`, orgID, policyID).Scan(
		&r.ID, &r.OrganizationID, &r.PolicyID, &r.Revision,
		&r.PolicyYAML, &r.Hash, &r.Status, &r.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return policy.Revision{}, false, nil
	}
	if err != nil {
		return policy.Revision{}, false, err
	}
	return r, true, nil
}

func (s *Store) PublishRevision(ctx context.Context, orgID, policyID string, revision int, mode policy.Mode) (policy.Policy, error) {
	status := policy.StatusObservePublished
	if mode == policy.ModeBlock {
		status = policy.StatusBlockPublished
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return policy.Policy{}, err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx,
		`UPDATE policy_revisions SET status = $1 WHERE organization_id = $2 AND policy_id = $3 AND revision = $4`,
		string(status), orgID, policyID, revision); err != nil {
		return policy.Policy{}, err
	}
	if _, err := tx.Exec(ctx,
		`UPDATE policy_revisions SET status = 'superseded' WHERE organization_id = $1 AND policy_id = $2 AND revision <> $3 AND status IN ('observe_published','block_published')`,
		orgID, policyID, revision); err != nil {
		return policy.Policy{}, err
	}
	if _, err := tx.Exec(ctx,
		`UPDATE policies SET mode = $1, status = $2, current_revision = $3, updated_at = now() WHERE id = $4 AND organization_id = $5`,
		string(mode), string(status), revision, policyID, orgID); err != nil {
		return policy.Policy{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return policy.Policy{}, err
	}
	return s.GetPolicy(ctx, orgID, policyID)
}

func (s *Store) Rollback(ctx context.Context, orgID, policyID string, toRevision int) (policy.Revision, error) {
	target, err := s.GetRevision(ctx, orgID, policyID, toRevision)
	if err != nil {
		return policy.Revision{}, err
	}
	p, err := s.GetPolicy(ctx, orgID, policyID)
	if err != nil {
		return policy.Revision{}, err
	}
	nextRevision := p.CurrentRevision + 1
	rev, err := s.UpsertRevision(ctx, orgID, policyID, nextRevision, target.PolicyYAML, target.Hash)
	if err != nil {
		return policy.Revision{}, err
	}
	_, _ = s.pool.Exec(ctx,
		`UPDATE policies SET status = 'rolled_back', updated_at = now() WHERE id = $1 AND organization_id = $2`,
		policyID, orgID)
	return rev, nil
}

// PublishedPolicy returns the most recently published revision (either mode)
// for organization-wide agent distribution.
func (s *Store) PublishedPolicy(ctx context.Context, orgID string) (string, string, bool, error) {
	var yamlText, hash string
	var revision int
	err := s.pool.QueryRow(ctx, `
SELECT r.policy_yaml, r.hash, r.revision
FROM policy_revisions r
WHERE r.organization_id = $1 AND r.status IN ('observe_published', 'block_published')
ORDER BY r.created_at DESC
LIMIT 1`, orgID).Scan(&yamlText, &hash, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return yamlText, fmt.Sprintf("rev-%d-%s", revision, hash[:12]), true, nil
}

// publishedRevision 是某分类最新已发布 revision 的快照信息。
type publishedRevision struct {
	YAML     string
	Hash     string
	Revision int
	Mode     string
	OK       bool
}

// latestPublishedRevision 返回组织内指定分类最新发布的 revision（任意 mode）。
func (s *Store) latestPublishedRevision(ctx context.Context, orgID, category string) (publishedRevision, error) {
	var out publishedRevision
	err := s.pool.QueryRow(ctx, `
SELECT r.policy_yaml, r.hash, r.revision, p.mode
FROM policy_revisions r
JOIN policies p ON p.id = r.policy_id AND p.organization_id = r.organization_id
WHERE r.organization_id = $1 AND p.category = $2
  AND r.status IN ('observe_published', 'block_published')
ORDER BY r.created_at DESC, r.revision DESC
LIMIT 1`, orgID, category).Scan(&out.YAML, &out.Hash, &out.Revision, &out.Mode)
	if errors.Is(err, pgx.ErrNoRows) {
		return publishedRevision{}, nil
	}
	if err != nil {
		return publishedRevision{}, err
	}
	out.OK = true
	return out, nil
}

func shortPolicyHash(hash string) string {
	if len(hash) > 12 {
		return hash[:12]
	}
	return hash
}

func publishedSectionVersion(rev publishedRevision) string {
	if !rev.OK {
		return dlp.BundleVersionNone
	}
	return fmt.Sprintf("rev-%d-%s", rev.Revision, shortPolicyHash(rev.Hash))
}

func publishedRevisionLabel(rev publishedRevision) string {
	if !rev.OK {
		return dlp.BundleVersionNone
	}
	return strconv.Itoa(rev.Revision)
}

// PublishedPolicyBundle 分别读取 runtime 与 sensitive_data 分类最新已发布
// revision，组合成 Agent 下发的 RuntimePolicyBundle。某分类未发布时使用该
// section 的默认值；bundle version 中未发布分类记为 none，任一分类发布新
// revision 都会改变 version。组织开启同步或异步研判任一能力时都附加
// judgment section：只有异步开启时 sync.enabled=false，但风险阈值等设置仍
// 随 bundle 下发，供端点按异步研判结果执行本地拦截。
func (s *Store) PublishedPolicyBundle(ctx context.Context, orgID string) (string, string, bool, error) {
	return s.PublishedPolicyBundleVariant(ctx, orgID, true)
}

// PublishedPolicyBundleVariant renders the bundle for one capability class.
// includeEgress must be false for installations that do not report the egress
// capability, because old agents reject a bundle containing unknown fields.
// The version always ends in a short content hash so that overwriting a
// revision (UpsertRevision uses ON CONFLICT DO UPDATE) still triggers redelivery.
func (s *Store) PublishedPolicyBundleVariant(ctx context.Context, orgID string, includeEgress bool) (string, string, bool, error) {
	runtimeRev, err := s.latestPublishedRevision(ctx, orgID, policy.CategoryRuntime)
	if err != nil {
		return "", "", false, err
	}
	sensitiveRev, err := s.latestPublishedRevision(ctx, orgID, policy.CategorySensitiveData)
	if err != nil {
		return "", "", false, err
	}
	egressRev, err := s.latestPublishedRevision(ctx, orgID, policy.CategoryEgress)
	if err != nil {
		return "", "", false, err
	}
	settings, err := s.GetJudgmentSettings(ctx, orgID)
	if err != nil {
		return "", "", false, err
	}
	judgmentConfigured := settings.Enabled || settings.AsyncEnabled
	if !runtimeRev.OK && !sensitiveRev.OK && !egressRev.OK && !judgmentConfigured {
		return "", "", false, nil
	}
	var judgmentSection *dlp.JudgmentSection
	settingsTag := "off"
	if judgmentConfigured {
		// sync.enabled 只跟随同步研判开关；异步开启不改变同步模型语义，
		// 但阈值与事件等设置仍需下发。
		judgmentSection = &dlp.JudgmentSection{Sync: dlp.JudgmentSyncSection{
			Enabled: settings.Enabled, Events: settings.Events, TimeoutMS: settings.TimeoutMS,
			MinConfidence: settings.MinConfidence, FailureMode: settings.FailureMode,
			RiskBlockThreshold: settings.RiskBlockThreshold, CanaryPercent: settings.CanaryPercent,
			Shadow: settings.Shadow,
		}}
		settingsTag = fmt.Sprintf("on-%d", settings.UpdatedAt.UnixNano())
	}

	var egressSection *dlp.EgressSection
	egressIncluded := includeEgress && egressRev.OK
	if egressIncluded {
		egressPolicy, err := policy.ParseEgressPolicy(egressRev.YAML)
		if err != nil {
			return "", "", false, fmt.Errorf("解析出口策略: %w", err)
		}
		// Effective mode is the stricter of the egress policy and a published
		// runtime policy. An organization that never published a runtime policy
		// is governed by the egress policy alone.
		effective := policy.ModeBlock
		if egressRev.Mode != string(policy.ModeBlock) {
			effective = policy.ModeObserve
		}
		if runtimeRev.OK && runtimeRev.Mode != string(policy.ModeBlock) {
			effective = policy.ModeObserve
		}
		clamped := egressPolicy.Normalize().Clamp(effective)
		egressSection = &dlp.EgressSection{Mode: string(effective), EgressPolicy: clamped}
	}

	yamlText, err := dlp.BuildPolicyBundleFromPublishedWithJudgmentAndEgress(
		publishedSectionVersion(runtimeRev), runtimeRev.YAML, runtimeRev.OK,
		publishedSectionVersion(sensitiveRev), sensitiveRev.YAML, sensitiveRev.OK,
		judgmentSection, egressSection,
	)
	if err != nil {
		return "", "", false, err
	}
	version := fmt.Sprintf("bundle-%s-%s", publishedRevisionLabel(runtimeRev), publishedRevisionLabel(sensitiveRev))
	if settingsTag != "off" {
		version += "-" + settingsTag
	}
	if egressIncluded {
		version += "-eg-" + publishedRevisionLabel(egressRev)
	}
	sum := sha256.Sum256([]byte(yamlText))
	version += "-" + hex.EncodeToString(sum[:4])
	return yamlText, version, true, nil
}

// PublishedSensitivePolicy returns the latest published sensitive-data policy
// revision only; the gateway derives its detectors and rules from it.
func (s *Store) PublishedSensitivePolicy(ctx context.Context, orgID string) (string, string, bool, error) {
	rev, err := s.latestPublishedRevision(ctx, orgID, policy.CategorySensitiveData)
	if err != nil {
		return "", "", false, err
	}
	if !rev.OK {
		return "", "", false, nil
	}
	return rev.YAML, publishedRevisionLabel(rev), true, nil
}
