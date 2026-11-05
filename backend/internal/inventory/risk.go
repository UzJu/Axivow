package inventory

import (
	"context"
	"strings"
	"time"
)

// RiskLevel is the effective severity of one risk source or of an asset.
// "none" means a source was checked and produced no findings; "unknown" means
// no conclusion exists (not assessed, incomplete, failed, or no authorized
// source). The two must never be rendered as the same state.
type RiskLevel string

const (
	RiskLevelCritical RiskLevel = "critical"
	RiskLevelHigh     RiskLevel = "high"
	RiskLevelMedium   RiskLevel = "medium"
	RiskLevelLow      RiskLevel = "low"
	RiskLevelInfo     RiskLevel = "info"
	RiskLevelNone     RiskLevel = "none"
	RiskLevelUnknown  RiskLevel = "unknown"
)

// RiskState is the aggregate assessment state for one asset.
type RiskState string

const (
	RiskStateAssessed      RiskState = "assessed"
	RiskStateNotAssessed   RiskState = "not_assessed"
	RiskStateUnknown       RiskState = "unknown"
	RiskStateNotAuthorized RiskState = "not_authorized"
)

// RiskSource identifies where a risk summary comes from. Sources are displayed
// separately and their counts are never added together.
type RiskSource string

const (
	RiskSourceSkillFindings RiskSource = "skill_findings"
	RiskSourceMCPConfig     RiskSource = "mcp_config"
	RiskSourceRuntimeAlerts RiskSource = "runtime_alerts"
	RiskSourceSensitive     RiskSource = "sensitive_events"
)

// RiskLinkBasis records how evidence was attached to an asset. Only asset_id
// is a stored direct key; the others are evidence-based inferences.
type RiskLinkBasis string

const (
	RiskLinkAssetID           RiskLinkBasis = "asset_id"
	RiskLinkSkillNameEndpoint RiskLinkBasis = "skill_name_endpoint"
	RiskLinkSessionEndpoint   RiskLinkBasis = "session_endpoint"
	RiskLinkEndpoint          RiskLinkBasis = "endpoint"
	RiskLinkNone              RiskLinkBasis = "none"
)

// AssessmentState mirrors assessment_runs.state plus the derived not_run state.
type AssessmentState string

const (
	AssessmentStateNotRun       AssessmentState = "not_run"
	AssessmentStateQueued       AssessmentState = "queued"
	AssessmentStateRunning      AssessmentState = "running"
	AssessmentStateCompleted    AssessmentState = "completed"
	AssessmentStateFailed       AssessmentState = "failed"
	AssessmentStateInconclusive AssessmentState = "inconclusive"
	AssessmentStateUnknown      AssessmentState = "unknown"
)

// SeverityCounts is a fixed-shape count used by API responses and UI badges.
type SeverityCounts struct {
	Critical int `json:"critical"`
	High     int `json:"high"`
	Medium   int `json:"medium"`
	Low      int `json:"low"`
	Info     int `json:"info"`
}

// Add increments the bucket for severity. Unknown severities are ignored so a
// malformed detector value cannot become an implicit risk level.
func (c *SeverityCounts) Add(severity string) {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "critical":
		c.Critical++
	case "high":
		c.High++
	case "medium":
		c.Medium++
	case "low":
		c.Low++
	case "info":
		c.Info++
	}
}

// Level returns the highest severity present, or RiskLevelNone when empty.
func (c SeverityCounts) Level() RiskLevel {
	switch {
	case c.Critical > 0:
		return RiskLevelCritical
	case c.High > 0:
		return RiskLevelHigh
	case c.Medium > 0:
		return RiskLevelMedium
	case c.Low > 0:
		return RiskLevelLow
	case c.Info > 0:
		return RiskLevelInfo
	default:
		return RiskLevelNone
	}
}

// RiskLevelRank orders levels for merging. unknown ranks below none so a
// checked-clean source wins over an unassessed one when both are present.
func RiskLevelRank(level RiskLevel) int {
	switch level {
	case RiskLevelCritical:
		return 6
	case RiskLevelHigh:
		return 5
	case RiskLevelMedium:
		return 4
	case RiskLevelLow:
		return 3
	case RiskLevelInfo:
		return 2
	case RiskLevelNone:
		return 1
	default:
		return 0
	}
}

// MaxRiskLevel returns the highest level. When all inputs are unknown/empty it
// returns RiskLevelUnknown, never RiskLevelNone.
func MaxRiskLevel(levels ...RiskLevel) RiskLevel {
	best := RiskLevelUnknown
	bestRank := -1
	for _, level := range levels {
		if level == "" {
			continue
		}
		if rank := RiskLevelRank(level); rank > bestRank {
			best = level
			bestRank = rank
		}
	}
	return best
}

// AssetRiskSourceSummary is one source's contribution to an asset's risk.
type AssetRiskSourceSummary struct {
	Source           RiskSource      `json:"source"`
	RiskLevel        RiskLevel       `json:"risk_level"`
	FindingCount     int             `json:"finding_count"`
	OpenFindingCount int             `json:"open_finding_count"`
	AlertCount       int             `json:"alert_count"`
	EventCount       int             `json:"event_count"`
	CoverageGapCount int             `json:"coverage_gap_count"`
	BySeverity       SeverityCounts  `json:"by_severity"`
	LastSeenAt       *time.Time      `json:"last_seen_at"`
	LastAssessedAt   *time.Time      `json:"last_assessed_at"`
	AssessmentState  AssessmentState `json:"assessment_state"`
	LinkBasis        RiskLinkBasis   `json:"link_basis"`
	Inferred         bool            `json:"inferred"`
	Limitations      []string        `json:"limitations"`
}

// AssetRiskSummary is the per-asset projection returned by the risk summary API.
// It intentionally does not embed Asset: callers join by asset_id and the list
// endpoint stays independent of asset storage.
type AssetRiskSummary struct {
	AssetID             string                   `json:"asset_id"`
	AssetType           AssetType                `json:"asset_type"`
	Name                string                   `json:"name"`
	AgentProduct        string                   `json:"agent_product"`
	RiskState           RiskState                `json:"risk_state"`
	RiskLevel           RiskLevel                `json:"risk_level"`
	Sources             []AssetRiskSourceSummary `json:"sources"`
	UnauthorizedSources []RiskSource             `json:"unauthorized_sources"`
	Limitations         []string                 `json:"limitations"`
}

// AssetRiskTotals is the page-level summary. Counts are mutually exclusive
// states, not additions of source counts.
type AssetRiskTotals struct {
	AssetsTotal        int            `json:"assets_total"`
	AssetsWithRisk     int            `json:"assets_with_risk"`
	AssetsAssessedNone int            `json:"assets_assessed_none"`
	AssetsNotAssessed  int            `json:"assets_not_assessed"`
	AssetsUnknown      int            `json:"assets_unknown"`
	BySeverity         SeverityCounts `json:"by_severity"`
}

// AssetRiskSummaryList is the HTTP response envelope.
type AssetRiskSummaryList struct {
	Items               []AssetRiskSummary `json:"items"`
	Summary             AssetRiskTotals    `json:"summary"`
	UnauthorizedSources []RiskSource       `json:"unauthorized_sources"`
}

// AssetRiskStore aggregates directly keyed risk sources (Skill findings and MCP
// configuration/risk) for the requested assets.
type AssetRiskStore interface {
	ListAssetRiskSummaries(ctx context.Context, orgID string, assetIDs []string) ([]AssetRiskSummary, error)
}

// InferredAssetRiskStore aggregates evidence-based runtime sources. It is kept
// separate so the P0 store does not have to implement runtime queries, and the
// HTTP layer can degrade to "source unavailable" when the store is absent.
type InferredAssetRiskStore interface {
	ListInferredAssetRisks(ctx context.Context, orgID string, assetIDs []string) (map[string][]AssetRiskSourceSummary, error)
}
