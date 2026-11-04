package postgres

import (
	"context"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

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
