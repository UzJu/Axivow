package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"runtime"
	"runtime/debug"
	"runtime/pprof"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/UzJu/Axivow/agent/internal/spool"
	"github.com/UzJu/Axivow/agent/internal/testkit/eventgen"
	"github.com/UzJu/Axivow/agent/internal/transport"
)

// maxStoredSamples 限制采集器内存：24h × 1s 的全量样本本身会占用十几 MB，
// 混入被测进程的 RSS 并掩盖真实增长。超过上限后按均匀抽稀（步长翻倍）保留，
// CSV 与中位数统计仍覆盖整段运行。
const maxStoredSamples = 20000

// sampleCollector 汇总周期性采样与队列峰值。所有方法并发安全。
type sampleCollector struct {
	mu       sync.Mutex
	samples  []Sample
	seen     int
	stride   int
	maxDepth int
	maxBytes int64
}

func (c *sampleCollector) append(s Sample) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s.Depth > c.maxDepth {
		c.maxDepth = s.Depth
	}
	if s.Bytes > c.maxBytes {
		c.maxBytes = s.Bytes
	}
	c.seen++
	if c.stride <= 0 {
		c.stride = 1
	}
	if c.seen%c.stride != 0 {
		return
	}
	c.samples = append(c.samples, s)
	if len(c.samples) < maxStoredSamples {
		return
	}
	kept := c.samples[:0]
	for i := 0; i < len(c.samples); i += 2 {
		kept = append(kept, c.samples[i])
	}
	c.samples = kept
	c.stride *= 2
}

func (c *sampleCollector) snapshot() []Sample {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]Sample, len(c.samples))
	copy(out, c.samples)
	return out
}

// runSoak 执行一次进程内 soak：eventgen 生产者 → FileSpool → transport.Client
// → 假 Backend，期间按计划注入 ACK 积压、越界 ACK 与断流重连。
func runSoak(ctx context.Context, cfg Config) (Report, []Sample, error) {
	cfg = cfg.runtimeDefaults()
	if err := validateRuntimeConfig(cfg); err != nil {
		return Report{}, nil, err
	}
	fmt.Printf("soak start: duration=%s users=%d events_per_sec=%d-%d sample_interval=%s\n",
		cfg.Duration, cfg.Users, cfg.EventsPerSecMin, cfg.EventsPerSecMax, cfg.SampleInterval)

	spoolDir := cfg.SpoolDir
	if spoolDir == "" {
		dir, err := os.MkdirTemp("", "axivow-soak-spool-*")
		if err != nil {
			return Report{}, nil, fmt.Errorf("创建临时 spool 目录: %w", err)
		}
		defer os.RemoveAll(dir)
		spoolDir = dir
	}

	sp, err := spool.OpenFileSpoolWithOptions(spoolDir, spool.Options{
		MaxBytes:     cfg.SpoolMaxBytes,
		SegmentBytes: cfg.SpoolSegmentBytes,
		SyncMode:     spool.SyncBatched,
		SyncInterval: cfg.SyncInterval,
	})
	if err != nil {
		return Report{}, nil, fmt.Errorf("打开 FileSpool: %w", err)
	}
	defer sp.Close()

	backend := startFakeBackend()
	defer backend.close()

	conn, err := backend.dial()
	if err != nil {
		return Report{}, nil, fmt.Errorf("连接假 Backend: %w", err)
	}
	defer conn.Close()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := transport.NewClient(logger, conn, sp,
		"soak-installation", "soak", runtime.GOOS, runtime.GOARCH)
	// 10s 心跳：2 个周期（20s）才触发停滞看门狗，短于 chaos backlog 窗口，
	// 避免把“后端暂时不 ACK”误判成断流，同时仍能覆盖心跳路径。
	client.SetHeartbeatInterval(10 * time.Second)

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	client.Start(runCtx)

	start := time.Now()
	var panics atomic.Int64
	var produced atomic.Uint64
	var reconnects atomic.Uint64
	phase := &atomic.Value{}
	phase.Store("normal")

	var supervisorWG sync.WaitGroup
	supervisorWG.Add(1)
	go func() {
		defer supervisorWG.Done()
		defer recoverPanic(&panics, "transport")
		for runCtx.Err() == nil {
			_ = client.Run(runCtx)
			if runCtx.Err() != nil {
				return
			}
			reconnects.Add(1)
			select {
			case <-runCtx.Done():
				return
			case <-time.After(cfg.Chaos.ReconnectDelay):
			}
		}
	}()

	stopProducers := make(chan struct{})
	var producerWG sync.WaitGroup
	span := cfg.EventsPerSecMax - cfg.EventsPerSecMin
	for user := 0; user < cfg.Users; user++ {
		rate := cfg.EventsPerSecMin
		if span > 0 {
			rate += (user + int(cfg.Seed&0x7fffffff)) % (span + 1)
		}
		producerWG.Add(1)
		go func(user, rate int) {
			defer producerWG.Done()
			defer recoverPanic(&panics, "producer")
			ticker := time.NewTicker(time.Second / time.Duration(rate))
			defer ticker.Stop()
			for n := 0; ; n++ {
				client.Enqueue(eventgen.User(user, n, cfg.EventSizeBytes))
				produced.Add(1)
				select {
				case <-stopProducers:
					return
				case <-runCtx.Done():
					return
				case <-ticker.C:
				}
			}
		}(user, rate)
	}

	stopBackground := make(chan struct{})
	var backgroundWG sync.WaitGroup
	if cfg.chaosEnabled() {
		actions := buildChaosActions(cfg, backend, phase)
		backgroundWG.Add(1)
		go func() {
			defer backgroundWG.Done()
			defer recoverPanic(&panics, "chaos")
			for _, action := range actions {
				select {
				case <-stopBackground:
					return
				case <-time.After(time.Until(start.Add(action.at))):
				}
				action.run()
			}
		}()
	}

	collector := &sampleCollector{}
	var lastProgress time.Time
	var lastProfile time.Time
	takeSample := func() Sample {
		st := sp.Stats()
		m := readPlatformMetrics()
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		s := Sample{
			ElapsedS:        time.Since(start).Seconds(),
			Phase:           phase.Load().(string),
			Depth:           st.Depth,
			Bytes:           st.Bytes,
			WriteFailed:     st.WriteFailed,
			CorruptRetired:  st.CorruptRetired,
			LostTail:        st.LostTail,
			CapacityDropped: st.CapacityDropped,
			AckRejected:     st.AckRejected,
			RSSKB:           m.RSSKB,
			Goroutines:      runtime.NumGoroutine(),
			FDs:             m.FDs,
			HeapAllocBytes:  int64(ms.HeapAlloc),
			HeapInuseBytes:  int64(ms.HeapInuse),
			HeapSysBytes:    int64(ms.HeapSys),
			StackInuseBytes: int64(ms.StackInuse),
			NumGC:           ms.NumGC,
		}
		collector.append(s)
		if cfg.ProgressInterval > 0 && time.Since(lastProgress) >= cfg.ProgressInterval {
			lastProgress = time.Now()
			if b, err := json.Marshal(s); err == nil {
				fmt.Println(string(b))
			}
		}
		if cfg.MemProfilePrefix != "" && cfg.MemProfileInterval > 0 && time.Since(lastProfile) >= cfg.MemProfileInterval {
			lastProfile = time.Now()
			writeHeapProfile(cfg.MemProfilePrefix, s.ElapsedS)
		}
		return s
	}
	takeSample()

	backgroundWG.Add(1)
	go func() {
		defer backgroundWG.Done()
		defer recoverPanic(&panics, "sampler")
		ticker := time.NewTicker(cfg.SampleInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stopBackground:
				return
			case <-runCtx.Done():
				return
			case <-ticker.C:
				takeSample()
			}
		}
	}()

	timer := time.NewTimer(cfg.Duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		close(stopProducers)
		producerWG.Wait()
		close(stopBackground)
		backgroundWG.Wait()
		cancelRun()
		supervisorWG.Wait()
		return Report{}, collector.snapshot(), ctx.Err()
	case <-timer.C:
	}

	// 停止新增事件，进入恢复阶段：恢复 MaxSeq ACK 并在 drain_timeout 内排空。
	close(stopProducers)
	producerWG.Wait()
	close(stopBackground)
	backgroundWG.Wait()

	backend.setMode(ackMax)
	phase.Store("drain")
	drained := false
	deadline := time.Now().Add(cfg.DrainTimeout)
	for {
		if sp.Depth() == 0 {
			drained = true
			break
		}
		if time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			cancelRun()
			supervisorWG.Wait()
			return Report{}, collector.snapshot(), ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	final := takeSample()
	if cfg.FreeMemory {
		runtime.GC()
		debug.FreeOSMemory()
		final = takeSample()
	}
	if cfg.MemProfilePrefix != "" {
		writeHeapProfile(cfg.MemProfilePrefix, final.ElapsedS)
	}

	cancelRun()
	supervisorWG.Wait()

	st := sp.Stats()
	report := Report{
		DurationS:       time.Since(start).Seconds(),
		Produced:        produced.Load(),
		Acked:           st.LastAcked,
		FinalDepth:      st.Depth,
		Dropped:         st.CapacityDropped,
		Corrupt:         st.CorruptRetired + st.LostTail + st.WriteFailed,
		GapReported:     st.CapacityDropped + st.CorruptRetired + st.LostTail + st.WriteFailed,
		CorruptRetired:  st.CorruptRetired,
		LostTail:        st.LostTail,
		WriteFailed:     st.WriteFailed,
		AckRejected:     st.AckRejected,
		Reconnects:      reconnects.Load(),
		MaxDepth:        collector.maxDepth,
		MaxBytes:        collector.maxBytes,
		QueueLimitBytes: cfg.queueLimitBytes(),
		RSSKB:           final.RSSKB,
		Goroutines:      final.Goroutines,
		FD:              final.FDs,
		Panics:          int(panics.Load()),
		Drained:         drained,
		GrowthEvaluated: cfg.Duration >= 30*time.Second,
	}
	applyGrowth(&report, collector.snapshot(), cfg)
	return report, collector.snapshot(), nil
}

// chaosAction 是某个时间点要执行的故障注入动作。
type chaosAction struct {
	at   time.Duration
	name string
	run  func()
}

func buildChaosActions(cfg Config, backend *fakeBackend, phase *atomic.Value) []chaosAction {
	at := func(p int) time.Duration {
		return cfg.Duration * time.Duration(p) / 100
	}
	actions := []chaosAction{
		{at(cfg.Chaos.BacklogAtPercent), "backlog_start", func() {
			backend.setMode(ackNone)
			phase.Store("ack_none")
		}},
		{at(cfg.Chaos.BacklogAtPercent + cfg.Chaos.BacklogDurationPercent), "backlog_end", func() {
			backend.setMode(ackMax)
			phase.Store("normal")
		}},
		{at(cfg.Chaos.BeyondNextAtPercent), "beyond_next_start", func() {
			backend.setMode(ackBeyondNext)
			phase.Store("ack_beyond_next")
		}},
		{at(cfg.Chaos.BeyondNextAtPercent + cfg.Chaos.BeyondNextDurationPercent), "beyond_next_end", func() {
			backend.setMode(ackMax)
			phase.Store("normal")
		}},
	}
	for _, p := range cfg.Chaos.DisconnectAtPercents {
		actions = append(actions, chaosAction{at(p), "disconnect", func() {
			phase.Store("disconnect")
			backend.disconnectAll()
		}})
	}
	sort.Slice(actions, func(i, j int) bool { return actions[i].at < actions[j].at })
	return actions
}

func recoverPanic(panics *atomic.Int64, name string) {
	if r := recover(); r != nil {
		panics.Add(1)
		fmt.Fprintf(os.Stderr, "soak: %s goroutine panic: %v\n", name, r)
	}
}

// applyGrowth 以 warmup 之后的样本中位数为基线，用尾部 25% 的中位数计算增长，
// 避免单个采样尖峰导致短跑误判；持续泄漏仍会抬高中位数。
func applyGrowth(report *Report, samples []Sample, cfg Config) {
	if len(samples) < 4 {
		return
	}
	warmupS := cfg.Duration.Seconds() * 0.2
	eligible := make([]Sample, 0, len(samples))
	for _, s := range samples {
		if s.ElapsedS >= warmupS {
			eligible = append(eligible, s)
		}
	}
	if len(eligible) < 4 {
		eligible = samples
	}
	half := len(eligible) / 2
	if half < 2 {
		half = 2
	}
	if half > len(eligible) {
		half = len(eligible)
	}
	base := eligible[:half]
	tail := eligible[len(eligible)*3/4:]
	if len(tail) == 0 {
		tail = eligible[len(eligible)-1:]
	}

	if rss := medianRSS(base); rss > 0 {
		tailRSS := medianRSS(tail)
		report.BaselineRSSKB = rss
		report.TailRSSKB = tailRSS
		report.RSSGrowthPercent = float64(tailRSS-rss) / float64(rss) * 100
	}
	if fd := medianInt(base, func(s Sample) int { return s.FDs }); fd > 0 {
		tailFD := medianInt(tail, func(s Sample) int { return s.FDs })
		report.BaselineFD = fd
		report.TailFD = tailFD
		report.FDGrowth = tailFD - fd
	}
	g := medianInt(base, func(s Sample) int { return s.Goroutines })
	tailG := medianInt(tail, func(s Sample) int { return s.Goroutines })
	report.BaselineGoroutines = g
	report.TailGoroutines = tailG
	report.GoroutineGrowth = tailG - g
}

// writeHeapProfile 写出一次 heap profile；失败只提示，不改变 soak 结果。
func writeHeapProfile(prefix string, elapsed float64) {
	name := fmt.Sprintf("%s-%06d.pprof", prefix, int(elapsed))
	f, err := os.Create(name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "soak: 创建 heap profile 失败: %v\n", err)
		return
	}
	defer f.Close()
	if err := pprof.WriteHeapProfile(f); err != nil {
		fmt.Fprintf(os.Stderr, "soak: 写 heap profile 失败: %v\n", err)
	}
}

func medianRSS(samples []Sample) int64 {
	vals := make([]int64, 0, len(samples))
	for _, s := range samples {
		if s.RSSKB > 0 {
			vals = append(vals, s.RSSKB)
		}
	}
	if len(vals) == 0 {
		return 0
	}
	sort.Slice(vals, func(i, j int) bool { return vals[i] < vals[j] })
	return vals[len(vals)/2]
}

func medianInt(samples []Sample, pick func(Sample) int) int {
	vals := make([]int, 0, len(samples))
	for _, s := range samples {
		if v := pick(s); v > 0 {
			vals = append(vals, v)
		}
	}
	if len(vals) == 0 {
		return 0
	}
	sort.Ints(vals)
	return vals[len(vals)/2]
}

// runtimeDefaults 为直接构造的 Config（单元测试）补齐运行期必需字段。
func (c Config) runtimeDefaults() Config {
	if c.SampleInterval <= 0 {
		c.SampleInterval = defaultSampleInterval
	}
	if c.DrainTimeout <= 0 {
		c.DrainTimeout = defaultDrainTimeout
	}
	if c.Chaos.ReconnectDelay <= 0 {
		c.Chaos.ReconnectDelay = defaultReconnectDelay
	}
	if c.Chaos.BeyondNextDelta == 0 {
		c.Chaos.BeyondNextDelta = defaultBeyondNextDelta
	}
	if c.SpoolMaxBytes <= 0 {
		c.SpoolMaxBytes = defaultSpoolMaxBytes
	}
	if c.SpoolSegmentBytes <= 0 {
		c.SpoolSegmentBytes = defaultSpoolSegmentBytes
	}
	if c.EventSizeBytes <= 0 {
		c.EventSizeBytes = defaultEventSizeBytes
	}
	if c.Users <= 0 {
		c.Users = defaultUsers
	}
	if c.EventsPerSecMin <= 0 {
		c.EventsPerSecMin = defaultEventsPerSecMin
	}
	if c.EventsPerSecMax < c.EventsPerSecMin {
		c.EventsPerSecMax = c.EventsPerSecMin
	}
	return c
}

func validateRuntimeConfig(c Config) error {
	if c.Duration <= 0 {
		return fmt.Errorf("duration 必须 > 0")
	}
	if c.SampleInterval <= 0 {
		return fmt.Errorf("sample_interval 必须 > 0")
	}
	if c.DrainTimeout <= 0 {
		return fmt.Errorf("drain_timeout 必须 > 0")
	}
	return nil
}
