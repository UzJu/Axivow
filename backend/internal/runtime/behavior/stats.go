package behavior

import (
	"math"
	"sort"
)

// Stat 是一个数值特征的稳健统计摘要。Median/MAD 用于抵抗离群点，分位数
// 用于表达“超出历史 P99”这类可解释的偏差；两者都不依赖正态分布假设。
type Stat struct {
	Count  int     `json:"count"`
	Median float64 `json:"median"`
	MAD    float64 `json:"mad"`
	P50    float64 `json:"p50"`
	P90    float64 `json:"p90"`
	P99    float64 `json:"p99"`
	Max    float64 `json:"max"`
}

// Median 返回有序样本中位数；空切片返回 0。输入不会被修改。
func Median(values []float64) float64 {
	return Quantile(values, 0.5)
}

// MAD 返回中位数绝对偏差。空切片返回 0。
func MAD(values []float64, median float64) float64 {
	if len(values) == 0 {
		return 0
	}
	dev := make([]float64, 0, len(values))
	for _, value := range values {
		dev = append(dev, math.Abs(value-median))
	}
	return Quantile(dev, 0.5)
}

// Quantile 返回线性插值分位数，q 会被限制在 [0,1]。空切片返回 0。
func Quantile(values []float64, q float64) float64 {
	if len(values) == 0 {
		return 0
	}
	if q <= 0 {
		return minValue(values)
	}
	if q >= 1 {
		return maxValue(values)
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	if len(sorted) == 1 {
		return sorted[0]
	}
	pos := q * float64(len(sorted)-1)
	lower := int(math.Floor(pos))
	upper := int(math.Ceil(pos))
	if lower == upper {
		return sorted[lower]
	}
	frac := pos - float64(lower)
	return sorted[lower] + (sorted[upper]-sorted[lower])*frac
}

// Summarize 计算一个特征的稳健统计摘要。
func Summarize(values []float64) Stat {
	if len(values) == 0 {
		return Stat{}
	}
	median := Median(values)
	return Stat{
		Count:  len(values),
		Median: median,
		MAD:    MAD(values, median),
		P50:    Quantile(values, 0.5),
		P90:    Quantile(values, 0.9),
		P99:    Quantile(values, 0.99),
		Max:    maxValue(values),
	}
}

// Exceeds 判断当前值是否显著超过历史分布：必须同时超过 P99 与
// median + 4*MAD（MAD 为 0 时使用 1.5*P99 的保守倍数），并留出最小差异，
// 避免对恒定小基数特征产生噪声判定。
func (s Stat) Exceeds(value float64) bool {
	if s.Count < 3 || s.P99 <= 0 || value <= s.P99 {
		return false
	}
	threshold := s.Median + 4*s.MAD
	if s.MAD == 0 {
		threshold = s.P99 * 1.5
	}
	if value <= threshold {
		return false
	}
	return value-s.P99 > math.Max(0.5, s.P99*0.01)
}

func minValue(values []float64) float64 {
	minimum := values[0]
	for _, value := range values[1:] {
		if value < minimum {
			minimum = value
		}
	}
	return minimum
}

func maxValue(values []float64) float64 {
	maximum := values[0]
	for _, value := range values[1:] {
		if value > maximum {
			maximum = value
		}
	}
	return maximum
}
