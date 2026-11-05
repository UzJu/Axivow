package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

const (
	// DefaultSummarySegmentEvents 是单个摘要分段默认最多包含的投影数。
	DefaultSummarySegmentEvents = 50
	// DefaultSummarySegmentBytes 是单个摘要分段默认的最大输入字节数。
	DefaultSummarySegmentBytes = 65536
	// MaxSummarySegmentEvents 是 segment_events 的上限。
	MaxSummarySegmentEvents = 200
	// MinSummarySegmentBytes / MaxSummarySegmentBytes 是 segment_bytes 的范围。
	MinSummarySegmentBytes = 4096
	MaxSummarySegmentBytes = 262144
)

// SegmentOptions 是摘要分段上限。零值使用默认值，越界值收敛到允许范围。
type SegmentOptions struct {
	MaxEvents int
	MaxBytes  int
}

// Segment 是一段待摘要的原始投影。SourceHash 覆盖实际参与摘要的事件字段，
// 用于“同一 source_hash 不重复调用”和版本幂等。
type Segment struct {
	Events         []Projection
	FromSequence   int64
	ToSequence     int64
	FromObservedAt time.Time
	ToObservedAt   time.Time
	SourceHash     string
	Bytes          int
	Truncated      bool
}

// BuildSegment 从 summary_through_sequence 之后的有序投影中截取有界分段。
// 它只处理调用方已按水位过滤的投影，不读取未来事件、不读取 native payload，
// 也不把上一版摘要作为输入。第一个事件总是保留，保证摘要水位单调推进。
func BuildSegment(projections []Projection, opts SegmentOptions) (Segment, bool, error) {
	if len(projections) == 0 {
		return Segment{}, false, nil
	}
	maxEvents := opts.MaxEvents
	if maxEvents <= 0 {
		maxEvents = DefaultSummarySegmentEvents
	}
	if maxEvents > MaxSummarySegmentEvents {
		maxEvents = MaxSummarySegmentEvents
	}
	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultSummarySegmentBytes
	}
	if maxBytes < MinSummarySegmentBytes {
		maxBytes = MinSummarySegmentBytes
	}
	if maxBytes > MaxSummarySegmentBytes {
		maxBytes = MaxSummarySegmentBytes
	}

	ordered := make([]Projection, 0, len(projections))
	seen := make(map[string]bool, len(projections))
	for _, projection := range projections {
		if strings.TrimSpace(projection.EventID) == "" || seen[projection.EventID] {
			continue
		}
		seen[projection.EventID] = true
		ordered = append(ordered, projection)
	}
	if len(ordered) == 0 {
		return Segment{}, false, nil
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Sequence != ordered[j].Sequence {
			return ordered[i].Sequence < ordered[j].Sequence
		}
		if !ordered[i].ObservedAt.Equal(ordered[j].ObservedAt) {
			return ordered[i].ObservedAt.Before(ordered[j].ObservedAt)
		}
		return ordered[i].EventID < ordered[j].EventID
	})

	included := make([]Projection, 0, len(ordered))
	totalBytes := 0
	truncated := false
	for _, projection := range ordered {
		if len(included) >= maxEvents {
			truncated = true
			break
		}
		encoded, err := json.Marshal(summaryInputEventFrom(projection))
		if err != nil {
			return Segment{}, false, err
		}
		if len(included) > 0 && totalBytes+len(encoded) > maxBytes {
			truncated = true
			break
		}
		included = append(included, projection)
		totalBytes += len(encoded)
	}
	if totalBytes > maxBytes {
		// 单个事件超过字节上限时仍保留它，但必须声明截断。
		truncated = true
	}

	segment := Segment{
		Events:         included,
		FromSequence:   included[0].Sequence,
		ToSequence:     included[len(included)-1].Sequence,
		FromObservedAt: included[0].ObservedAt,
		ToObservedAt:   included[len(included)-1].ObservedAt,
		Bytes:          totalBytes,
		Truncated:      truncated,
	}
	segment.SourceHash = segmentSourceHash(included)
	return segment, true, nil
}

// segmentSourceHash 对参与摘要的事件做确定性哈希。字段集合与模型输入一致，
// 不包含 native payload 或摘要文本。
func segmentSourceHash(events []Projection) string {
	digest := sha256.New()
	for _, projection := range events {
		fmt.Fprintf(digest, "%s\x00%d\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\n",
			projection.EventID,
			projection.Sequence,
			projection.EventKind,
			projection.ToolName,
			projection.PathDir,
			projection.URLHost,
			projection.CommandDigest,
			projection.Excerpt,
			projection.ObservedAt.UTC().Format(time.RFC3339Nano))
	}
	return hex.EncodeToString(digest.Sum(nil))
}
