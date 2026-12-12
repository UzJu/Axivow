package behavior

import (
	"testing"
	"time"
)

func TestUpdateWindowBoundaries(t *testing.T) {
	base := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	baseline := Baseline{}
	for i := 0; i < 3; i++ {
		baseline = Update(baseline, Features{EventCount: 10, DurationSeconds: 60, Hosts: []string{"api.example"}, ToolCounts: map[string]int{"Read": 1}}, base.Add(time.Duration(i)*time.Minute))
	}
	if baseline.Fast.SampleSessions != 3 || baseline.Slow.SampleSessions != 3 {
		t.Fatalf("初始窗口样本数错误: fast=%d slow=%d", baseline.Fast.SampleSessions, baseline.Slow.SampleSessions)
	}

	// 25 小时后：fast 窗口只保留最近 24h 的 1 个样本，slow 保留全部 4 个。
	later := base.Add(25 * time.Hour)
	baseline = Update(baseline, Features{EventCount: 12}, later)
	if baseline.Fast.SampleSessions != 1 {
		t.Fatalf("fast 窗口样本数=%d want 1", baseline.Fast.SampleSessions)
	}
	if baseline.Slow.SampleSessions != 4 {
		t.Fatalf("slow 窗口样本数=%d want 4", baseline.Slow.SampleSessions)
	}

	// 超过 fast 保留期（3 天）的样本被丢弃；24h 窗口统计仍只含最新样本。
	baseline = Update(baseline, Features{EventCount: 14}, base.Add(4*24*time.Hour))
	if len(baseline.Fast.Samples) != 2 {
		t.Fatalf("fast 保留样本=%d want 2", len(baseline.Fast.Samples))
	}
	if baseline.Fast.SampleSessions != 1 || baseline.Fast.Stats[FeatureEventCount].Max != 14 {
		t.Fatalf("fast 统计错误: sessions=%d stats=%+v", baseline.Fast.SampleSessions, baseline.Fast.Stats)
	}
}

func TestUpdateColdStartUntrained(t *testing.T) {
	baseline := Update(Baseline{}, Features{EventCount: 3}, time.Now())
	if baseline.Trained() {
		t.Fatal("单个样本不应达到冷启动阈值")
	}
	// 达到双窗口阈值后才 trained。
	at := time.Now()
	for i := 0; i < SlowMinSessions; i++ {
		baseline = Update(baseline, Features{EventCount: 3}, at.Add(time.Duration(i)*time.Second))
	}
	if !baseline.Trained() {
		t.Fatalf("达到阈值后应 trained: fast=%d slow=%d", baseline.Fast.SampleSessions, baseline.Slow.SampleSessions)
	}
}

func TestUpdateKeepsOnlyBoundedWindowTags(t *testing.T) {
	at := time.Now()
	baseline := Baseline{}
	for i := 0; i < 20; i++ {
		features := Features{
			Hosts:      []string{"host" + itoa(i) + ".example"},
			ToolCounts: map[string]int{"Tool" + itoa(i): 1},
		}
		baseline = Update(baseline, features, at.Add(time.Duration(i)*time.Second))
	}
	if len(baseline.Fast.Hosts) > maxWindowHosts || len(baseline.Fast.Tools) > maxWindowTools {
		t.Fatalf("窗口标签未收敛: hosts=%d tools=%d", len(baseline.Fast.Hosts), len(baseline.Fast.Tools))
	}
	if baseline.Fast.Stats[FeatureHostCount].Median != 1 {
		t.Fatalf("host_count 统计错误: %+v", baseline.Fast.Stats[FeatureHostCount])
	}
}

func TestUpdateCountsTruncatedSessions(t *testing.T) {
	at := time.Now()
	baseline := Update(Baseline{}, Features{EventCount: 1, Truncated: true}, at)
	if baseline.Fast.TruncatedSessions != 1 || baseline.Slow.TruncatedSessions != 1 {
		t.Fatalf("截断会话未计数: fast=%d slow=%d",
			baseline.Fast.TruncatedSessions, baseline.Slow.TruncatedSessions)
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var buf [8]byte
	pos := len(buf)
	for i > 0 {
		pos--
		buf[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(buf[pos:])
}
