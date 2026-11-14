package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

func boolPtr(v bool) *bool { return &v }

// repoRoot 通过测试源文件定位仓库根目录，不依赖 go test 的进程 CWD。
func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("无法定位测试源文件")
	}
	// <repo>/agent/test/soak/main_test.go → <repo>
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

func TestLoadConfigRejectsUnknownFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "soak.yaml")
	// 拼错的 duraton 必须被严格字段校验拒绝。
	content := "duraton: 30s\nduration: 30s\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := LoadConfig(path)
	if err == nil {
		t.Fatal("未知字段 duraton 必须报错")
	}
	if !strings.Contains(err.Error(), "duraton") {
		t.Fatalf("错误信息应包含未知字段名: %v", err)
	}
}

func TestLoadConfigShortYAML(t *testing.T) {
	cfg, err := LoadConfig(filepath.Join(repoRoot(t), "test", "agent", "soak", "soak-short.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Duration < 60*time.Second || cfg.Duration > 120*time.Second {
		t.Fatalf("短 soak 时长 %s 不在 60–120s", cfg.Duration)
	}
	if !cfg.chaosEnabled() {
		t.Fatal("短 soak 默认应启用 chaos")
	}
}

func TestCheckAccountedEvents(t *testing.T) {
	base := Report{Produced: 1000, Acked: 900, FinalDepth: 90, Dropped: 10, GapReported: 10, Drained: true}
	if err := Check(base, Config{}); err != nil {
		t.Fatalf("守恒报告不应失败: %v", err)
	}
	base.Dropped = 11
	if err := Check(base, Config{}); err == nil {
		t.Fatal("未记账丢失必须失败")
	}
}

func TestCheckUnexplainedPositiveLoss(t *testing.T) {
	r := Report{Produced: 1000, Acked: 900, FinalDepth: 90, Dropped: 0, GapReported: 0, Drained: true}
	if err := Check(r, Config{}); err == nil {
		t.Fatal("10 条未解释丢失在严格模式下必须失败")
	}
	// 已记录损坏缺口可解释同样的差值。
	r.CorruptRetired = 10
	r.GapReported = 10
	if err := Check(r, Config{}); err != nil {
		t.Fatalf("已记账缺口不应失败: %v", err)
	}
}

func TestCheckGrowthThresholds(t *testing.T) {
	base := Report{Produced: 10, Acked: 10, Drained: true}
	if err := Check(base, Config{}); err != nil {
		t.Fatalf("基线报告不应失败: %v", err)
	}

	rss := base
	rss.BaselineRSSKB = 1000
	rss.RSSGrowthPercent = 10.1
	if err := Check(rss, Config{}); err == nil {
		t.Fatal("RSS 增长 10.1% 必须失败")
	}

	fd := base
	fd.BaselineFD = 20
	fd.FDGrowth = 6
	if err := Check(fd, Config{}); err == nil {
		t.Fatal("FD 增长 6 必须失败")
	}

	g := base
	g.GoroutineGrowth = 11
	if err := Check(g, Config{}); err == nil {
		t.Fatal("goroutine 增长 11 必须失败")
	}
}

func TestCheckQueueLimitPanicAndDrain(t *testing.T) {
	cfg, err := Config{}.normalized()
	if err != nil {
		t.Fatal(err)
	}
	base := Report{Produced: 1, Acked: 1, Drained: true, MaxBytes: cfg.queueLimitBytes()}
	if err := Check(base, cfg); err != nil {
		t.Fatalf("未超上限不应失败: %v", err)
	}
	base.MaxBytes = cfg.queueLimitBytes() + 1
	if err := Check(base, cfg); err == nil {
		t.Fatal("队列超上限必须失败")
	}
	base.MaxBytes = 0
	base.Panics = 1
	if err := Check(base, cfg); err == nil {
		t.Fatal("panic 必须失败")
	}
	base.Panics = 0
	base.Drained = false
	if err := Check(base, cfg); err == nil {
		t.Fatal("未排空必须失败")
	}
}

func TestAckForModes(t *testing.T) {
	batch := &agentv1.RuntimeEventBatch{Events: []*agentv1.RuntimeEvent{
		{EventId: "a", Sequence: 1},
		{EventId: "b", Sequence: 2},
	}}
	if _, ok := ackFor(ackNone, 0, batch); ok {
		t.Fatal("AckNone 不应回 ACK")
	}
	ack, ok := ackFor(ackMax, 0, batch)
	if !ok || ack.GetAcknowledgedThroughSequence() != 2 || len(ack.GetAcceptedEventIds()) != 2 {
		t.Fatalf("AckMax 结果错误: %+v", ack)
	}
	ack, ok = ackFor(ackBeyondNext, 100, batch)
	if !ok || ack.GetAcknowledgedThroughSequence() != 102 {
		t.Fatalf("AckBeyondNext 结果错误: %+v", ack)
	}
}

// TestRunShortSoak 端到端跑一次 3s soak（含积压、越界 ACK、断流重连），
// 验证进程内编排与判据可用。
func TestRunShortSoak(t *testing.T) {
	if testing.Short() {
		t.Skip("短模式跳过 3s soak")
	}
	cfg := Config{
		Duration:          3 * time.Second,
		Users:             4,
		EventsPerSecMin:   2,
		EventsPerSecMax:   3,
		EventSizeBytes:    256,
		Seed:              1,
		SpoolDir:          t.TempDir(),
		SpoolMaxBytes:     2 << 20,
		SpoolSegmentBytes: 256 << 10,
		SyncInterval:      20 * time.Millisecond,
		SampleInterval:    250 * time.Millisecond,
		DrainTimeout:      10 * time.Second,
		Chaos: Chaos{
			Enabled:                   boolPtr(true),
			BacklogAtPercent:          20,
			BacklogDurationPercent:    10,
			BeyondNextAtPercent:       40,
			BeyondNextDurationPercent: 5,
			DisconnectAtPercents:      []int{60},
			BeyondNextDelta:           1_000_000,
			ReconnectDelay:            50 * time.Millisecond,
		},
		Thresholds: Limits{
			ConservationTolerance: 0.001,
			MaxGoroutineGrowth:    50,
			MaxRSSGrowthPercent:   200,
			MaxFDGrowth:           50,
		},
	}
	report, samples, err := runSoak(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if report.Produced == 0 {
		t.Fatal("没有生成事件")
	}
	if report.Acked == 0 {
		t.Fatalf("没有事件被 ACK: %+v", report)
	}
	if len(samples) < 2 {
		t.Fatalf("采样过少: %d", len(samples))
	}
	if err := Check(report, cfg); err != nil {
		t.Fatalf("短 soak 判据失败: %v\nreport=%+v", err, report)
	}
}
