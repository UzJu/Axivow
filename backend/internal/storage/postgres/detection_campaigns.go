package postgres

import (
	"context"
	"encoding/json"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// UpsertCampaignForFinding correlates the same family/entity across sessions
// in a 24h window. A single-session finding is not a campaign.
func (s *Store) UpsertCampaignForFinding(ctx context.Context, orgID string, finding detection.Finding) error {
	since := finding.LastSeen.Add(-24 * time.Hour)
	if finding.LastSeen.IsZero() {
		since = time.Now().UTC().Add(-24 * time.Hour)
	}
	rows, err := s.pool.Query(ctx, `
SELECT session_id::text FROM runtime_detection_findings
WHERE organization_id = $1 AND family = $2 AND dedup_key = $3
  AND last_seen >= $4 AND verdict IN ('malicious','suspicious')
ORDER BY last_seen DESC`, orgID, string(finding.Family), finding.DedupKey, since)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	sessions := []string{}
	for rows.Next() {
		var sessionID string
		if err := rows.Scan(&sessionID); err != nil {
			rows.Close()
			return err
		}
		if !seen[sessionID] {
			seen[sessionID] = true
			sessions = append(sessions, sessionID)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(sessions) < 2 {
		return nil
	}
	var findingCount int
	if err := s.pool.QueryRow(ctx, `
SELECT COUNT(*) FROM runtime_detection_findings
WHERE organization_id = $1 AND family = $2 AND dedup_key = $3
  AND last_seen >= $4 AND verdict IN ('malicious','suspicious')`,
		orgID, string(finding.Family), finding.DedupKey, since).Scan(&findingCount); err != nil {
		return err
	}
	raw, err := json.Marshal(sessions)
	if err != nil {
		return err
	}
	campaignID := detection.CampaignIDFor(orgID, finding.Family, finding.DedupKey)
	_, err = s.pool.Exec(ctx, `
INSERT INTO runtime_detection_campaigns
  (campaign_id, organization_id, family, dedup_key, session_count, finding_count,
   risk_score, session_ids, first_seen, last_seen, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,now())
ON CONFLICT (organization_id, campaign_id) DO UPDATE SET
  session_count = EXCLUDED.session_count,
  finding_count = EXCLUDED.finding_count,
  risk_score = GREATEST(runtime_detection_campaigns.risk_score, EXCLUDED.risk_score),
  session_ids = EXCLUDED.session_ids,
  first_seen = LEAST(runtime_detection_campaigns.first_seen, EXCLUDED.first_seen),
  last_seen = GREATEST(runtime_detection_campaigns.last_seen, EXCLUDED.last_seen),
  updated_at = now()`,
		campaignID, orgID, string(finding.Family), finding.DedupKey, len(sessions), findingCount,
		finding.RiskScore, raw, finding.FirstSeen, finding.LastSeen)
	return err
}

// ListCampaigns returns recent cross-session campaigns.
func (s *Store) ListCampaigns(ctx context.Context, orgID string, limit int) ([]detection.Campaign, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
SELECT campaign_id, family, dedup_key, session_count, finding_count, risk_score,
       COALESCE(session_ids, '[]'::jsonb), first_seen, last_seen, updated_at
FROM runtime_detection_campaigns
WHERE organization_id = $1
ORDER BY last_seen DESC LIMIT $2`, orgID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []detection.Campaign{}
	for rows.Next() {
		var campaign detection.Campaign
		var family string
		var sessions []byte
		if err := rows.Scan(&campaign.CampaignID, &family, &campaign.DedupKey, &campaign.SessionCount,
			&campaign.FindingCount, &campaign.RiskScore, &sessions, &campaign.FirstSeen,
			&campaign.LastSeen, &campaign.UpdatedAt); err != nil {
			return nil, err
		}
		campaign.Family = detection.Family(family)
		campaign.FamilyLabel = detection.FamilyLabel(campaign.Family)
		if err := json.Unmarshal(sessions, &campaign.SessionIDs); err != nil {
			return nil, err
		}
		out = append(out, campaign)
	}
	return out, rows.Err()
}
