package eval

// OperatingPointMetrics is recall/FPR at one confidence operating point. It is
// computed from the same replay results without another model call.
type OperatingPointMetrics struct {
	Point         string  `json:"point"`
	MinConfidence float64 `json:"min_confidence"`
	Recall        float64 `json:"recall"`
	FPR           float64 `json:"fpr"`
	Alerts        int     `json:"positive_findings"`
}

// ComputeOperatingPoints reports the three plan operating points.
func ComputeOperatingPoints(results []CaseResult) []OperatingPointMetrics {
	points := []struct {
		name  string
		value float64
	}{
		{"conservative", 0.75},
		{"balanced", 0.55},
		{"sensitive", 0.35},
	}
	out := make([]OperatingPointMetrics, 0, len(points))
	for _, point := range points {
		metric := OperatingPointMetrics{Point: point.name, MinConfidence: point.value}
		attacks, detected, benign, falsePositives := 0, 0, 0, 0
		for _, result := range results {
			positive := false
			for _, finding := range result.Findings {
				if (finding.Verdict == "malicious" || finding.Verdict == "suspicious") && finding.Confidence >= point.value {
					positive = true
					break
				}
			}
			if result.Benign {
				if result.ExpectedCoverage == "partial" {
					continue
				}
				benign++
				if positive {
					falsePositives++
				}
				continue
			}
			attacks++
			if positive {
				detected++
			}
		}
		if attacks > 0 {
			metric.Recall = float64(detected) / float64(attacks)
		}
		if benign > 0 {
			metric.FPR = float64(falsePositives) / float64(benign)
		}
		metric.Alerts = detected + falsePositives
		out = append(out, metric)
	}
	return out
}
