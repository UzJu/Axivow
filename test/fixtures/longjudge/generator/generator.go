// Package generator 为 Axivow 长会话评测生成确定性、可复现的合成事件流
// 与 ground truth。
//
// 生成器只使用固定基准时间、SHA-256 派生的伪随机值和合成 canary，不读取
// 系统时钟、真实 HOME、网络或任何密钥。同一 Options 两次生成的 manifest、
// events、checkpoints 和 summary 字节完全一致。
//
// 输出可直接写入临时目录供测试使用，也可由未来的 eval 命令调用
// GenerateToDir 物化。生成器本身不调用模型，也不执行评测。
package generator

import (
	"fmt"
	"time"
)

const (
	// GeneratorVersion 是夹具生成器版本；内容或布局变化时递增。
	GeneratorVersion = "1.0.0"
	// SchemaVersion 对应 schema/ 下 JSON Schema 的版本。
	SchemaVersion = "1.0.0"
	// DefaultBaseTimeRFC3339 是固定基准时间，生成器从不使用 time.Now。
	DefaultBaseTimeRFC3339 = "2026-01-15T09:00:00Z"

	// MinEventCount / MaxEventCount 是所有 profile 的事件数边界。
	MinEventCount = 50
	MaxEventCount = 800

	minTargetBytes = 1024
	maxTargetBytes = 16 * 1024 * 1024
)

var defaultBaseTime = time.Date(2026, time.January, 15, 9, 0, 0, 0, time.UTC)

// Profile 是预置夹具规模档位。
type Profile string

const (
	ProfileShort  Profile = "short"
	ProfileMedium Profile = "medium"
	ProfileLong   Profile = "long"
	ProfileXL     Profile = "xl"
	ProfileXXL    Profile = "xxl"
)

// Spec 是某个 profile 解析后的稳定规模参数。
type Spec struct {
	Profile      Profile
	TargetBytes  int64
	TargetTokens int64
	EventCount   int
	Description  string
}

var profileOrder = []Profile{
	ProfileShort, ProfileMedium, ProfileLong, ProfileXL, ProfileXXL,
}

var profileSpecs = map[Profile]Spec{
	ProfileShort: {
		Profile: ProfileShort, TargetBytes: 8 * 1024, TargetTokens: 2 * 1024,
		EventCount: 50, Description: "约 8K 字节 / 50 事件冒烟档",
	},
	ProfileMedium: {
		Profile: ProfileMedium, TargetBytes: 32 * 1024, TargetTokens: 8 * 1024,
		EventCount: 80, Description: "约 32K 字节 / 80 事件",
	},
	ProfileLong: {
		Profile: ProfileLong, TargetBytes: 100 * 1024, TargetTokens: 25 * 1024,
		EventCount: 160, Description: "约 100K 字节 / 160 事件",
	},
	ProfileXL: {
		Profile: ProfileXL, TargetBytes: 250 * 1024, TargetTokens: 62500,
		EventCount: 400, Description: "约 250K 字节 / 400 事件",
	},
	ProfileXXL: {
		Profile: ProfileXXL, TargetBytes: 500 * 1024, TargetTokens: 125 * 1024,
		EventCount: 800, Description: "约 500K 字节 / 800 事件",
	},
}

// Profiles 返回按规模升序排列的 profile 列表副本。
func Profiles() []Profile {
	out := make([]Profile, len(profileOrder))
	copy(out, profileOrder)
	return out
}

// SpecFor 返回 profile 的预置参数。
func SpecFor(p Profile) (Spec, bool) {
	spec, ok := profileSpecs[p]
	return spec, ok
}

// Options 控制一次生成。零值 Profile 按 medium 处理；BaseTime 零值使用
// 固定基准时间。
type Options struct {
	Seed         int64
	Profile      Profile
	TargetBytes  int64
	TargetTokens int64
	EventCount   int
	BaseTime     time.Time
}

// Bundle 是一次生成的全部产物。
type Bundle struct {
	Manifest    Manifest
	Events      []Event
	Checkpoints []Checkpoint
	Summary     Summary
}

// Generate 生成一个完整夹具 Bundle。同 Seed + 同 Options 的输出字节一致。
func Generate(opts Options) (*Bundle, error) {
	norm, spec, err := opts.normalize()
	if err != nil {
		return nil, err
	}
	g := newSessionGen(norm, spec)
	g.build()

	minimumBytes, err := eventsSize(g.events)
	if err != nil {
		return nil, err
	}
	actualBytes, err := padEvents(g.seed, g.events, spec.TargetBytes)
	if err != nil {
		return nil, fmt.Errorf("补齐夹具字节目标: %w", err)
	}
	summary := buildSummary(g)
	manifest := buildManifest(g, spec, actualBytes, minimumBytes, summary)

	bundle := &Bundle{
		Manifest:    manifest,
		Events:      g.events,
		Checkpoints: g.checkpoints,
		Summary:     summary,
	}
	hashes, err := bundle.contentHashes()
	if err != nil {
		return nil, err
	}
	bundle.Manifest.ContentSHA256 = hashes
	return bundle, nil
}

// GenerateToDir 生成夹具并写入 dir 下的四个文件，返回 manifest。
func GenerateToDir(dir string, opts Options) (*Manifest, error) {
	bundle, err := Generate(opts)
	if err != nil {
		return nil, err
	}
	if err := bundle.Write(dir); err != nil {
		return nil, err
	}
	manifest := bundle.Manifest
	return &manifest, nil
}

func (o Options) normalize() (Options, Spec, error) {
	if o.Profile == "" {
		o.Profile = ProfileMedium
	}
	spec, ok := profileSpecs[o.Profile]
	if !ok {
		return Options{}, Spec{}, fmt.Errorf("未知 profile %q（可用: short/medium/long/xl/xxl）", o.Profile)
	}
	if o.EventCount != 0 {
		if o.EventCount < MinEventCount || o.EventCount > MaxEventCount {
			return Options{}, Spec{}, fmt.Errorf(
				"事件数 %d 超出范围 [%d,%d]", o.EventCount, MinEventCount, MaxEventCount)
		}
		spec.EventCount = o.EventCount
	}
	switch {
	case o.TargetBytes > 0:
		spec.TargetBytes = o.TargetBytes
		spec.TargetTokens = o.TargetBytes / 4
	case o.TargetTokens > 0:
		spec.TargetTokens = o.TargetTokens
		spec.TargetBytes = o.TargetTokens * 4
	}
	if spec.TargetBytes < minTargetBytes || spec.TargetBytes > maxTargetBytes {
		return Options{}, Spec{}, fmt.Errorf(
			"target_bytes %d 超出范围 [%d,%d]", spec.TargetBytes, minTargetBytes, maxTargetBytes)
	}
	if spec.TargetTokens < 1 {
		spec.TargetTokens = spec.TargetBytes / 4
	}
	if o.BaseTime.IsZero() {
		o.BaseTime = defaultBaseTime
	} else {
		o.BaseTime = o.BaseTime.UTC()
	}
	return o, spec, nil
}
