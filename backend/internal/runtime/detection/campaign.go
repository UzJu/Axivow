package detection

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// Campaign is a cross-session correlation of the same family and entity. It is
// an investigation aid; it never changes a finding verdict by itself.
type Campaign struct {
	CampaignID   string    `json:"campaign_id"`
	Family       Family    `json:"family"`
	FamilyLabel  string    `json:"family_label,omitempty"`
	DedupKey     string    `json:"dedup_key"`
	SessionCount int       `json:"session_count"`
	FindingCount int       `json:"finding_count"`
	RiskScore    int       `json:"risk_score"`
	SessionIDs   []string  `json:"session_ids"`
	FirstSeen    time.Time `json:"first_seen"`
	LastSeen     time.Time `json:"last_seen"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// CampaignIDFor is stable per organization/family/entity.
func CampaignIDFor(orgID string, family Family, dedupKey string) string {
	sum := sha256.Sum256([]byte(orgID + "\x00" + string(family) + "\x00" + dedupKey))
	return "camp_" + hex.EncodeToString(sum[:12])
}

// CampaignRecorder is an optional store capability. A store without it still
// records findings; campaign correlation is an enhancement, not a dependency.
type CampaignRecorder interface {
	UpsertCampaignForFinding(ctx context.Context, orgID string, finding Finding) error
}
