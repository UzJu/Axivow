package postgres

import (
	"context"
	"sort"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// DetectionQualityQuery narrows the experiment-aware quality view. Empty
// filter fields mean "all"; Since is required (callers pass their window).
type DetectionQualityQuery struct {
	Since        time.Time
	ExperimentID string
	Arm          string
	AgentProduct string
}

// DetectionQualityGroup is one experiment/arm/product aggregate. Alerts is
// counted from runtime_alerts so a control group can be verified to have zero
// projected alerts while still recording findings.
type DetectionQualityGroup struct {
	ExperimentID  string `json:"experiment_id"`
	Arm           string `json:"arm"`
	AgentProduct  string `json:"agent_product,omitempty"`
	Findings      int    `json:"findings"`
	Positive      int    `json:"positive"`
	Confirmed     int    `json:"confirmed"`
	FalsePositive int    `json:"false_positive"`
	NeedsReview   int    `json:"needs_review"`
	Insufficient  int    `json:"insufficient_context"`
	Conflict      int    `json:"conflict"`
	Open          int    `json:"open"`
	Alerts        int64  `json:"alerts"`
}

// DetectionQualityByArm aggregates findings and alert counts per
// experiment/arm/product. It never reads event content or evidence quotes.
// The existing DetectionQuality method stays unchanged for the current HTTP
// handler; wiring this filtered view into the API is a separate transport task.
func (s *Store) DetectionQualityByArm(ctx context.Context, orgID string, query DetectionQualityQuery) ([]DetectionQualityGroup, error) {
	if query.Since.IsZero() {
		query.Since = time.Now().UTC().AddDate(0, 0, -7)
	}
	groups := map[string]*DetectionQualityGroup{}
	order := []string{}
	get := func(experimentID, arm, product string) *DetectionQualityGroup {
		key := experimentID + "\x00" + arm + "\x00" + product
		group, ok := groups[key]
		if !ok {
			group = &DetectionQualityGroup{
				ExperimentID: experimentID, Arm: arm, AgentProduct: product,
			}
			groups[key] = group
			order = append(order, key)
		}
		return group
	}

	rows, err := s.pool.Query(ctx, `
SELECT f.experiment_id, f.arm, COALESCE(s.agent_product, ''), count(*),
       COALESCE(SUM(CASE WHEN f.verdict IN ('malicious','suspicious') THEN 1 ELSE 0 END), 0)::int,
       COALESCE(SUM(CASE WHEN f.status = 'confirmed' THEN 1 ELSE 0 END), 0)::int,
       COALESCE(SUM(CASE WHEN f.status = 'false_positive' THEN 1 ELSE 0 END), 0)::int,
       COALESCE(SUM(CASE WHEN f.status = 'needs_review' THEN 1 ELSE 0 END), 0)::int,
       COALESCE(SUM(CASE WHEN f.status = 'insufficient_context' THEN 1 ELSE 0 END), 0)::int,
       COALESCE(SUM(CASE WHEN f.status = 'conflict' THEN 1 ELSE 0 END), 0)::int,
       COALESCE(SUM(CASE WHEN f.status = 'open' THEN 1 ELSE 0 END), 0)::int
FROM runtime_detection_findings f
LEFT JOIN agent_sessions s
  ON s.organization_id = f.organization_id AND s.id = f.session_id
WHERE f.organization_id = $1 AND f.last_seen >= $2
  AND ($3 = '' OR f.experiment_id = $3)
  AND ($4 = '' OR f.arm = $4)
  AND ($5 = '' OR s.agent_product = $5)
GROUP BY f.experiment_id, f.arm, s.agent_product`,
		orgID, query.Since, query.ExperimentID, query.Arm, query.AgentProduct)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var experimentID, arm, product string
		var group DetectionQualityGroup
		if err := rows.Scan(&experimentID, &arm, &product, &group.Findings,
			&group.Positive, &group.Confirmed, &group.FalsePositive,
			&group.NeedsReview, &group.Insufficient,
			&group.Conflict, &group.Open); err != nil {
			return nil, err
		}
		target := get(experimentID, arm, product)
		target.Findings, target.Positive = group.Findings, group.Positive
		target.Confirmed, target.FalsePositive = group.Confirmed, group.FalsePositive
		target.NeedsReview, target.Insufficient = group.NeedsReview, group.Insufficient
		target.Conflict, target.Open = group.Conflict, group.Open
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	alertRows, err := s.pool.Query(ctx, `
SELECT experiment_id, arm, COALESCE(scope->>'agent_product', ''), count(*)
FROM runtime_alerts
WHERE organization_id = $1 AND last_seen >= $2
  AND ($3 = '' OR experiment_id = $3)
  AND ($4 = '' OR arm = $4)
  AND ($5 = '' OR COALESCE(scope->>'agent_product', '') = $5)
GROUP BY experiment_id, arm, COALESCE(scope->>'agent_product', '')`,
		orgID, query.Since, query.ExperimentID, query.Arm, query.AgentProduct)
	if err != nil {
		return nil, err
	}
	defer alertRows.Close()
	for alertRows.Next() {
		var experimentID, arm, product string
		var count int64
		if err := alertRows.Scan(&experimentID, &arm, &product, &count); err != nil {
			return nil, err
		}
		get(experimentID, arm, product).Alerts = count
	}
	if err := alertRows.Err(); err != nil {
		return nil, err
	}

	out := make([]DetectionQualityGroup, 0, len(order))
	for _, key := range order {
		out = append(out, *groups[key])
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ExperimentID != out[j].ExperimentID {
			return out[i].ExperimentID < out[j].ExperimentID
		}
		if out[i].Arm != out[j].Arm {
			return out[i].Arm < out[j].Arm
		}
		return out[i].AgentProduct < out[j].AgentProduct
	})
	return out, nil
}

// DetectionQuality aggregates findings without event content.
func (s *Store) DetectionQuality(ctx context.Context, orgID string, since time.Time) (detection.QualityReport, error) {
	report := detection.QualityReport{GeneratedAt: time.Now().UTC(), Since: since}
	rows, err := s.pool.Query(ctx, `
SELECT family, verdict, status, COALESCE(coverage->>'state',''), count(*),
       COALESCE(avg(risk_score),0), COALESCE(avg(confidence),0)
FROM runtime_detection_findings
WHERE organization_id=$1 AND last_seen >= $2
GROUP BY family, verdict, status, COALESCE(coverage->>'state','')
ORDER BY count(*) DESC`, orgID, since)
	if err != nil {
		return report, err
	}
	defer rows.Close()
	familyIndex := map[string]int{}
	coverageIndex := map[string]int{}
	for rows.Next() {
		var bucket detection.QualityBucket
		if err := rows.Scan(&bucket.Family, &bucket.Verdict, &bucket.Status, &bucket.CoverageState,
			&bucket.Count, &bucket.AvgRiskScore, &bucket.AvgConfidence); err != nil {
			return report, err
		}
		bucket.FamilyLabel = detection.FamilyLabel(detection.Family(bucket.Family))
		report.Total += bucket.Count
		switch bucket.Verdict {
		case string(detection.VerdictMalicious), string(detection.VerdictSuspicious):
			report.Positive += bucket.Count
		}
		switch bucket.Status {
		case string(detection.StatusNeedsReview):
			report.NeedsReview += bucket.Count
		case string(detection.StatusInsufficientContext):
			report.Insufficient += bucket.Count
		case string(detection.StatusConflict):
			report.Conflict += bucket.Count
		case string(detection.StatusOpen):
			report.Open += bucket.Count
		}
		key := bucket.Family + "\x00" + bucket.Verdict + "\x00" + bucket.Status
		if index, ok := familyIndex[key]; ok {
			mergeBucket(&report.ByFamily[index], bucket)
		} else {
			familyIndex[key] = len(report.ByFamily)
			report.ByFamily = append(report.ByFamily, bucket)
		}
		if bucket.CoverageState != "" {
			key = bucket.CoverageState
			if index, ok := coverageIndex[key]; ok {
				mergeBucket(&report.ByCoverage[index], bucket)
			} else {
				bucket.Family = ""
				bucket.FamilyLabel = ""
				bucket.Verdict = ""
				bucket.Status = ""
				coverageIndex[key] = len(report.ByCoverage)
				report.ByCoverage = append(report.ByCoverage, bucket)
			}
		}
	}
	return report, rows.Err()
}

func mergeBucket(dst *detection.QualityBucket, src detection.QualityBucket) {
	total := dst.Count + src.Count
	if total == 0 {
		return
	}
	dst.AvgRiskScore = (dst.AvgRiskScore*float64(dst.Count) + src.AvgRiskScore*float64(src.Count)) / float64(total)
	dst.AvgConfidence = (dst.AvgConfidence*float64(dst.Count) + src.AvgConfidence*float64(src.Count)) / float64(total)
	dst.Count = total
}
