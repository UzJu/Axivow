package behavior

import (
	"math"
	"testing"
)

func TestMedianQuantileAndMAD(t *testing.T) {
	tests := []struct {
		name    string
		values  []float64
		wantMed float64
		wantP90 float64
		wantP99 float64
		wantMAD float64
	}{
		{name: "empty", values: nil, wantMed: 0, wantP90: 0, wantP99: 0, wantMAD: 0},
		{name: "single", values: []float64{5}, wantMed: 5, wantP90: 5, wantP99: 5, wantMAD: 0},
		{name: "odd", values: []float64{1, 2, 3, 4, 5}, wantMed: 3, wantP90: 4.6, wantP99: 4.96, wantMAD: 1},
		{name: "even", values: []float64{1, 2, 3, 4}, wantMed: 2.5, wantP90: 3.7, wantP99: 3.97, wantMAD: 1},
		{name: "outlier resistant", values: []float64{1, 2, 3, 4, 100}, wantMed: 3, wantP90: 61.6, wantP99: 96.16, wantMAD: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Median(tc.values); math.Abs(got-tc.wantMed) > 1e-9 {
				t.Fatalf("Median=%v want %v", got, tc.wantMed)
			}
			if got := Quantile(tc.values, 0.9); math.Abs(got-tc.wantP90) > 1e-9 {
				t.Fatalf("P90=%v want %v", got, tc.wantP90)
			}
			if got := Quantile(tc.values, 0.99); math.Abs(got-tc.wantP99) > 1e-9 {
				t.Fatalf("P99=%v want %v", got, tc.wantP99)
			}
			if got := MAD(tc.values, Median(tc.values)); math.Abs(got-tc.wantMAD) > 1e-9 {
				t.Fatalf("MAD=%v want %v", got, tc.wantMAD)
			}
		})
	}
}

func TestStatExceedsUsesQuantileAndMAD(t *testing.T) {
	// 恒定基线：P99=10、MAD=0，必须明显超过 1.5*P99 才算偏差。
	flat := Summarize([]float64{10, 10, 10, 10})
	if flat.Exceeds(14) {
		t.Fatal("恒定基线不应把 14 判为偏差")
	}
	if !flat.Exceeds(16) {
		t.Fatal("恒定基线应把 16 判为偏差")
	}
	// 样本过少不做偏差判定，避免冷启动噪声。
	sparse := Summarize([]float64{1, 2})
	if sparse.Exceeds(1000) {
		t.Fatal("少于 3 个样本时不应判定偏差")
	}
}
