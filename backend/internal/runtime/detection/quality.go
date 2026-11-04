package detection

import "time"

// QualityBucket is one aggregate row for the detection quality dashboard.
type QualityBucket struct {
	Family        string  `json:"family,omitempty"`
	FamilyLabel   string  `json:"family_label,omitempty"`
	Verdict       string  `json:"verdict,omitempty"`
	Status        string  `json:"status,omitempty"`
	CoverageState string  `json:"coverage_state,omitempty"`
	Count         int     `json:"count"`
	AvgRiskScore  float64 `json:"avg_risk_score"`
	AvgConfidence float64 `json:"avg_confidence"`
}

// QualityReport is the bounded detection quality view. It never contains
// event text or evidence quotes.
type QualityReport struct {
	GeneratedAt  time.Time       `json:"generated_at"`
	Since        time.Time       `json:"since"`
	Total        int             `json:"total"`
	Positive     int             `json:"positive"`
	Open         int             `json:"open"`
	NeedsReview  int             `json:"needs_review"`
	Insufficient int             `json:"insufficient_context"`
	Conflict     int             `json:"conflict"`
	ByFamily     []QualityBucket `json:"by_family"`
	ByCoverage   []QualityBucket `json:"by_coverage"`
}
