package main

import (
	"bytes"
	"fmt"
	"os"
	"time"

	yaml "go.yaml.in/yaml/v3"
)

// 默认值对齐 W7 Task 11 的短跑要求：60–120s，可通过 -soak-duration 覆盖。
const (
	defaultDuration             = 90 * time.Second
	defaultUsers                = 100
	defaultEventsPerSecMin      = 1
	defaultEventsPerSecMax      = 10
	defaultEventSizeBytes       = 1024
	defaultSpoolMaxBytes        = 8 << 20
	defaultSpoolSegmentBytes    = 1 << 20
	defaultSyncInterval         = 50 * time.Millisecond
	defaultSampleInterval       = 1 * time.Second
	defaultDrainTimeout         = 20 * time.Second
	defaultReconnectDelay       = 100 * time.Millisecond
	defaultOutputDir            = "out/agent-soak"
	defaultQueueSlackBytes      = 64 << 10
	defaultMaxGoroutineGrowth   = 10
	defaultMaxRSSGrowthPercent  = 10.0
	defaultMaxFDGrowth          = 5
	defaultBacklogAtPercent     = 20
	defaultBacklogDurationPct   = 15
	defaultBeyondNextAtPercent  = 45
	defaultBeyondNextDurPercent = 10
	defaultBeyondNextDelta      = 1_000_000
)

// Config 是短 soak 的 YAML 配置。duration 等时长字段以字符串给出，归一化后
// 写入同名的 time.Duration 字段。
type Config struct {
	DurationText       string `yaml:"duration"`
	Users              int    `yaml:"users"`
	EventsPerSecMin    int    `yaml:"events_per_sec_min"`
	EventsPerSecMax    int    `yaml:"events_per_sec_max"`
	EventSizeBytes     int    `yaml:"event_size_bytes"`
	Seed               int64  `yaml:"seed"`
	SpoolDir           string `yaml:"spool_dir"`
	SpoolMaxBytes      int64  `yaml:"spool_max_bytes"`
	SpoolSegmentBytes  int64  `yaml:"spool_segment_bytes"`
	SyncIntervalText   string `yaml:"spool_sync_interval"`
	SampleIntervalText string `yaml:"sample_interval"`
	DrainTimeoutText   string `yaml:"drain_timeout"`
	OutputDir          string `yaml:"output_dir"`
	Chaos              Chaos  `yaml:"chaos"`
	Thresholds         Limits `yaml:"thresholds"`

	Duration       time.Duration `yaml:"-"`
	SyncInterval   time.Duration `yaml:"-"`
	SampleInterval time.Duration `yaml:"-"`
	DrainTimeout   time.Duration `yaml:"-"`
	// ProgressInterval prints a compact JSON sample to stdout at this cadence.
	// Zero disables progress output; it is set by -progress-interval.
	ProgressInterval time.Duration `yaml:"-"`
	// MemProfilePrefix 非空时按 MemProfileInterval 写出 heap profile，
	// 用于定位 24h soak 的 RSS 增长来源。
	MemProfilePrefix   string        `yaml:"-"`
	MemProfileInterval time.Duration `yaml:"-"`
	// FreeMemory 为 true 时在 drain 后执行 GC + FreeOSMemory 再取最终样本，
	// 用于区分运行时堆保留与真实泄漏。
	FreeMemory bool `yaml:"-"`
}

// Chaos 控制系统性故障注入的时间点（按总时长的百分比）。
type Chaos struct {
	Enabled                   *bool  `yaml:"enabled"`
	BacklogAtPercent          int    `yaml:"backlog_at_percent"`
	BacklogDurationPercent    int    `yaml:"backlog_duration_percent"`
	BeyondNextAtPercent       int    `yaml:"beyond_next_at_percent"`
	BeyondNextDurationPercent int    `yaml:"beyond_next_duration_percent"`
	DisconnectAtPercents      []int  `yaml:"disconnect_at_percents"`
	BeyondNextDelta           uint64 `yaml:"beyond_next_delta"`
	ReconnectDelayText        string `yaml:"reconnect_delay"`

	ReconnectDelay time.Duration `yaml:"-"`
}

// Limits 是判据阈值。零值表示使用内置默认；ConservationTolerance 的零值表示
// 严格守恒（供单元测试直接构造 Config{} 使用）。
type Limits struct {
	MaxQueueBytes         int64   `yaml:"max_queue_bytes"`
	MaxGoroutineGrowth    int     `yaml:"max_goroutine_growth"`
	MaxRSSGrowthPercent   float64 `yaml:"max_rss_growth_percent"`
	MaxFDGrowth           int     `yaml:"max_fd_growth"`
	ConservationTolerance float64 `yaml:"conservation_tolerance"`
}

// LoadConfig 严格加载 YAML：未知字段（例如拼错的 duraton）必须报错。
func LoadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("读取 soak 配置 %s: %w", path, err)
	}
	var cfg Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("解析 soak 配置 %s: %w", path, err)
	}
	return cfg.normalized()
}

// normalized 解析时长、补齐默认值并校验字段范围。
func (c Config) normalized() (Config, error) {
	if c.DurationText == "" {
		c.Duration = defaultDuration
	} else {
		d, err := time.ParseDuration(c.DurationText)
		if err != nil {
			return Config{}, fmt.Errorf("duration 非法: %w", err)
		}
		c.Duration = d
	}
	if c.Duration < time.Second {
		return Config{}, fmt.Errorf("duration 必须 >= 1s，实际 %s", c.Duration)
	}
	if c.Users <= 0 {
		c.Users = defaultUsers
	}
	if c.EventsPerSecMin <= 0 {
		c.EventsPerSecMin = defaultEventsPerSecMin
	}
	if c.EventsPerSecMax <= 0 {
		c.EventsPerSecMax = defaultEventsPerSecMax
	}
	if c.EventsPerSecMax < c.EventsPerSecMin {
		return Config{}, fmt.Errorf("events_per_sec_max(%d) 不能小于 events_per_sec_min(%d)",
			c.EventsPerSecMax, c.EventsPerSecMin)
	}
	if c.EventSizeBytes <= 0 {
		c.EventSizeBytes = defaultEventSizeBytes
	}
	if c.SpoolMaxBytes <= 0 {
		c.SpoolMaxBytes = defaultSpoolMaxBytes
	}
	if c.SpoolSegmentBytes <= 0 {
		c.SpoolSegmentBytes = defaultSpoolSegmentBytes
	}
	if c.SpoolSegmentBytes > c.SpoolMaxBytes {
		c.SpoolSegmentBytes = c.SpoolMaxBytes
	}
	if c.SyncIntervalText == "" {
		c.SyncInterval = defaultSyncInterval
	} else {
		d, err := time.ParseDuration(c.SyncIntervalText)
		if err != nil {
			return Config{}, fmt.Errorf("spool_sync_interval 非法: %w", err)
		}
		c.SyncInterval = d
	}
	if c.SampleIntervalText == "" {
		c.SampleInterval = defaultSampleInterval
	} else {
		d, err := time.ParseDuration(c.SampleIntervalText)
		if err != nil {
			return Config{}, fmt.Errorf("sample_interval 非法: %w", err)
		}
		c.SampleInterval = d
	}
	if c.SampleInterval < 50*time.Millisecond {
		return Config{}, fmt.Errorf("sample_interval 必须 >= 50ms，实际 %s", c.SampleInterval)
	}
	if c.DrainTimeoutText == "" {
		c.DrainTimeout = defaultDrainTimeout
	} else {
		d, err := time.ParseDuration(c.DrainTimeoutText)
		if err != nil {
			return Config{}, fmt.Errorf("drain_timeout 非法: %w", err)
		}
		c.DrainTimeout = d
	}
	if c.DrainTimeout <= 0 {
		return Config{}, fmt.Errorf("drain_timeout 必须 > 0")
	}
	if c.OutputDir == "" {
		c.OutputDir = defaultOutputDir
	}

	if c.Chaos.Enabled == nil {
		on := true
		c.Chaos.Enabled = &on
	}
	if *c.Chaos.Enabled {
		if c.Chaos.BacklogAtPercent == 0 {
			c.Chaos.BacklogAtPercent = defaultBacklogAtPercent
		}
		if c.Chaos.BacklogDurationPercent == 0 {
			c.Chaos.BacklogDurationPercent = defaultBacklogDurationPct
		}
		if c.Chaos.BeyondNextAtPercent == 0 {
			c.Chaos.BeyondNextAtPercent = defaultBeyondNextAtPercent
		}
		if c.Chaos.BeyondNextDurationPercent == 0 {
			c.Chaos.BeyondNextDurationPercent = defaultBeyondNextDurPercent
		}
		if c.Chaos.DisconnectAtPercents == nil {
			c.Chaos.DisconnectAtPercents = []int{65}
		}
		if c.Chaos.BeyondNextDelta == 0 {
			c.Chaos.BeyondNextDelta = defaultBeyondNextDelta
		}
		if c.Chaos.ReconnectDelayText == "" {
			c.Chaos.ReconnectDelay = defaultReconnectDelay
		} else {
			d, err := time.ParseDuration(c.Chaos.ReconnectDelayText)
			if err != nil {
				return Config{}, fmt.Errorf("chaos.reconnect_delay 非法: %w", err)
			}
			c.Chaos.ReconnectDelay = d
		}
		if err := validatePercent("chaos.backlog_at_percent", c.Chaos.BacklogAtPercent); err != nil {
			return Config{}, err
		}
		if err := validatePercent("chaos.beyond_next_at_percent", c.Chaos.BeyondNextAtPercent); err != nil {
			return Config{}, err
		}
		if c.Chaos.BacklogDurationPercent <= 0 || c.Chaos.BacklogAtPercent+c.Chaos.BacklogDurationPercent >= 100 {
			return Config{}, fmt.Errorf("chaos backlog 窗口必须落在 (0,100) 内")
		}
		if c.Chaos.BeyondNextDurationPercent <= 0 || c.Chaos.BeyondNextAtPercent+c.Chaos.BeyondNextDurationPercent >= 100 {
			return Config{}, fmt.Errorf("chaos beyond_next 窗口必须落在 (0,100) 内")
		}
		if c.Chaos.BacklogAtPercent+c.Chaos.BacklogDurationPercent > c.Chaos.BeyondNextAtPercent {
			return Config{}, fmt.Errorf("chaos backlog 窗口不得与 beyond_next 窗口重叠")
		}
		for _, p := range c.Chaos.DisconnectAtPercents {
			if err := validatePercent("chaos.disconnect_at_percents", p); err != nil {
				return Config{}, err
			}
		}
	}

	if c.Thresholds.MaxGoroutineGrowth < 0 || c.Thresholds.MaxRSSGrowthPercent < 0 || c.Thresholds.MaxFDGrowth < 0 {
		return Config{}, fmt.Errorf("thresholds 不得为负数")
	}
	if c.Thresholds.ConservationTolerance < 0 || c.Thresholds.ConservationTolerance > 0.05 {
		return Config{}, fmt.Errorf("thresholds.conservation_tolerance 必须在 [0,0.05] 内")
	}
	return c, nil
}

func validatePercent(name string, p int) error {
	if p <= 0 || p >= 100 {
		return fmt.Errorf("%s 必须在 (0,100) 内，实际 %d", name, p)
	}
	return nil
}

// queueLimitBytes 是 spool 的观测上限：按字节淘汰只在存在多个段时发生，
// 因此最坏情况会多保留一个活动段（<= segment_bytes）加一条记录的开销。
func (c Config) queueLimitBytes() int64 {
	if c.Thresholds.MaxQueueBytes > 0 {
		return c.Thresholds.MaxQueueBytes
	}
	return c.SpoolMaxBytes + c.SpoolSegmentBytes + defaultQueueSlackBytes
}

func (c Config) chaosEnabled() bool {
	return c.Chaos.Enabled != nil && *c.Chaos.Enabled
}

func (c Config) conservationTolerance() float64 {
	if c.Thresholds.ConservationTolerance == 0 {
		return 0
	}
	return c.Thresholds.ConservationTolerance
}
