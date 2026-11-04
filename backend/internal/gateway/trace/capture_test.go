package trace

import "testing"

func TestShouldCapture(t *testing.T) {
	if ShouldCapture("t1", "0%", false) {
		t.Fatal("unknown sample must not capture")
	}
	if ShouldCapture("t1", "high_risk_only", false) {
		t.Fatal("high_risk_only must not capture clean traces")
	}
	if !ShouldCapture("t1", "high_risk_only", true) {
		t.Fatal("sensitive decision must always capture")
	}
	if !ShouldCapture("t1", "100%", false) {
		t.Fatal("100% must capture")
	}
	// Deterministic: same id/sample always yields the same decision.
	first := ShouldCapture("trace-abc", "20%", false)
	for i := 0; i < 10; i++ {
		if ShouldCapture("trace-abc", "20%", false) != first {
			t.Fatal("sampling is not deterministic")
		}
	}
	// Roughly 20% across many ids.
	hits := 0
	for i := 0; i < 2000; i++ {
		if ShouldCapture(string(rune('a'+i%26))+string(rune(i)), "20%", false) {
			hits++
		}
	}
	if hits < 300 || hits > 500 {
		t.Fatalf("20%% sample produced %d/2000", hits)
	}
}
