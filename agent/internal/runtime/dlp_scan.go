package runtime

import (
	"sort"
	"strings"
	"unicode/utf8"
)

// 扫描上限是安全不变量，不是可部署配置：它们约束单个事件最坏情况下的
// DLP 耗时与内存，同时用显式的 truncated/not_collected 覆盖声明标记缺口，
// 绝不把未扫描内容当作“已检查且干净”。
const (
	// maxScrubStringBytes 是默认单字符串扫描上限；超出部分不扫描，也不进入事件。
	maxScrubStringBytes = 64 << 10
	// maxScrubLargeStringBytes 是大文本字段（工具结果/输出/内容/prompt）的单字符串上限。
	maxScrubLargeStringBytes = 128 << 10
	// maxScrubTotalBytes 是单个事件（同一 ScanMemo 内全部 fields 与 raw）的总扫描预算。
	maxScrubTotalBytes = 512 << 10
	// truncatedTailMarker 标记被截断的尾部；与“[已脱敏:…”一样是显式信号，
	// 不会被后续规则命中。
	truncatedTailMarker = "[已截断:超出DLP扫描上限]"
	// budgetExhaustedMarker 标记因总预算耗尽而整段未扫描的字符串。
	budgetExhaustedMarker = "[已截断:DLP预算耗尽]"
)

const (
	truncatedReason        = "字段超过 DLP 单字段扫描上限，未扫描尾部已移除"
	budgetTruncatedReason  = "DLP 扫描预算不足，未扫描尾部已移除"
	budgetExhaustedReason  = "DLP 扫描预算耗尽，该字段未扫描"
	maxScanMemoEntries     = 8192
	maxScanMemoBytes       = 4 << 20
	scanMemoInitialEntries = 64
)

// ScanStats 汇总一次 DLP 调用的扫描量，供诊断与调用方判断“是否完整检查”。
// 零值表示未截断、未复用。
type ScanStats struct {
	// BytesScanned 是本次调用真正送入规则扫描的字节数（不含 memo 命中）。
	BytesScanned int `json:"bytes_scanned"`
	// BytesSkipped 是因单字段上限或总预算而未扫描的字节数。
	BytesSkipped int `json:"bytes_skipped"`
	// Truncated 是被截断（仍扫描了前缀）的字段数。
	Truncated int `json:"truncated"`
	// NotCollected 是因预算耗尽而完全未扫描的字段数。
	NotCollected int `json:"not_collected"`
	// ScanCount 是本次调用实际执行脱敏的字符串数（memo 命中不计）。
	ScanCount int `json:"scan_count"`
	// MemoHits 是本次调用复用已有扫描结果的字符串数。
	MemoHits int `json:"memo_hits"`
}

// scanBudget 是一次事件/调用的剩余扫描字节预算。
type scanBudget struct{ remaining int }

func newScanBudget() *scanBudget { return &scanBudget{remaining: maxScrubTotalBytes} }

// take 申请扫描 want 字节，返回允许的字节数与预算是否已耗尽。
// 预算为 0 时返回 exhausted=true，调用方必须把该字段标记为未扫描。
func (b *scanBudget) take(want int) (int, bool) {
	if want <= 0 {
		return 0, false
	}
	if b.remaining <= 0 {
		return 0, true
	}
	n := want
	if n > b.remaining {
		n = b.remaining
	}
	b.remaining -= n
	return n, false
}

// scanContext 在一次 ScrubFieldsWith/ScrubJSONWith 调用内传递预算、统计、
// 截断/未检查字段与可选的扫描缓存。
type scanContext struct {
	budget       *scanBudget
	stats        ScanStats
	truncated    map[string]string // path -> reason
	notCollected map[string]string // path -> reason
	memo         *ScanMemo
}

// largeTextPathSuffixes 是可能承载大段工具结果的字段段名。
var largeTextPathSuffixes = []string{
	"tool_response", "tool_result", "output", "content", "new_string", "prompt", "payload",
}

// scrubStringLimit 返回某个字段路径的单字符串扫描上限：大文本叶子使用更高上限。
func scrubStringLimit(path string) int {
	last := path
	if i := strings.LastIndexByte(path, '.'); i >= 0 {
		last = path[i+1:]
	}
	for _, suffix := range largeTextPathSuffixes {
		if last == suffix {
			return maxScrubLargeStringBytes
		}
	}
	return maxScrubStringBytes
}

// truncateAtRuneBoundary 返回不超过 limit 且不切断 UTF-8 字符的前缀长度。
func truncateAtRuneBoundary(s string, limit int) int {
	if limit >= len(s) {
		return len(s)
	}
	if limit < 0 {
		return 0
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return limit
}

// ScanMemo 在单次事件/请求处理内复用相同字符串的扫描结果。内容相同的
// (字符串, isURLField) 只扫描一次；检测计数按 category 重放。预算随 memo
// 共享：共享同一 memo 的 fields 与 raw 合计只扫描 maxScrubTotalBytes。
//
// ScanMemo 不是并发安全的：调用方必须在同一 goroutine 内使用。
type ScanMemo struct {
	entries map[memoKey]memoEntry
	bytes   int
	budget  scanBudget
}

type memoKey struct {
	value    string
	urlField bool
}

type memoEntry struct {
	scrubbed string
	counts   map[string]int
	// spans 按 category 保存该字符串的命中位置（相对原文 rune 偏移，
	// 每类最多 maxDetectionSpans 个），供不同字段路径重放。
	spans map[string][]Span
}

// NewScanMemo 创建一个请求级扫描缓存（含独立扫描预算）。
func NewScanMemo() *ScanMemo {
	return &ScanMemo{
		entries: make(map[memoKey]memoEntry, scanMemoInitialEntries),
		budget:  scanBudget{remaining: maxScrubTotalBytes},
	}
}

func (m *ScanMemo) lookup(value string, urlField bool) (memoEntry, bool) {
	entry, ok := m.entries[memoKey{value: value, urlField: urlField}]
	return entry, ok
}

// store 写入一条扫描结果；超过条目/字节上限时整体清空（只损失复用，不影响正确性）。
func (m *ScanMemo) store(value string, urlField bool, scrubbed string, counts map[string]int, spans map[string][]Span) {
	cost := memoCost(value, scrubbed, spans)
	if len(m.entries) >= maxScanMemoEntries || m.bytes+cost > maxScanMemoBytes {
		m.entries = make(map[memoKey]memoEntry, scanMemoInitialEntries)
		m.bytes = 0
		if cost > maxScanMemoBytes {
			return // 单条过大，直接不缓存
		}
	}
	m.entries[memoKey{value: value, urlField: urlField}] = memoEntry{scrubbed: scrubbed, counts: counts, spans: spans}
	m.bytes += cost
}

// memoCost 估算一条 memo 条目占用的字节数；span 按两个 int 计。
func memoCost(value, scrubbed string, spans map[string][]Span) int {
	cost := len(value) + len(scrubbed)
	for _, list := range spans {
		cost += len(list) * 2 * 8
	}
	return cost
}

// newScanContext 构造一次调用的扫描上下文：memo 非 nil 且未启用
// captureOriginal 时共用 memo 与其预算，否则使用独立预算。
func newScanContext(set DetectorSet, memo *ScanMemo) *scanContext {
	sc := &scanContext{
		truncated:    map[string]string{},
		notCollected: map[string]string{},
	}
	if memo != nil && !set.captureOriginal {
		sc.memo = memo
		sc.budget = &memo.budget
	} else {
		sc.budget = newScanBudget()
	}
	return sc
}

// coverageItems 把截断/未检查字段转换成确定顺序的覆盖声明，跳过已由
// 产品已知字段集声明的路径（那些路径由调用方按字段状态单独生成）。
func (sc *scanContext) coverageItems(skip map[string]bool) []FieldCoverage {
	if len(sc.truncated) == 0 && len(sc.notCollected) == 0 {
		return nil
	}
	paths := make([]string, 0, len(sc.truncated)+len(sc.notCollected))
	for path := range sc.truncated {
		paths = append(paths, path)
	}
	for path := range sc.notCollected {
		if _, ok := sc.truncated[path]; !ok {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	out := make([]FieldCoverage, 0, len(paths))
	for _, path := range paths {
		if skip[path] {
			continue
		}
		if reason, ok := sc.truncated[path]; ok {
			out = append(out, FieldCoverage{Path: path, State: CoverageTruncated, Reason: reason})
			continue
		}
		out = append(out, FieldCoverage{Path: path, State: CoverageNotCollected, Reason: sc.notCollected[path]})
	}
	return out
}

// replayDetections 把 memo 中按 category 的命中计数与位置累加到当前字段路径。
// 同一 (field, category) 的 span 仍受 maxDetectionSpans 上限约束。
func replayDetections(detections map[string]*Detection, path string, counts map[string]int, spans map[string][]Span) {
	for category, count := range counts {
		key := path + "\x00" + category
		det := detections[key]
		if det == nil {
			det = &Detection{Category: category, Field: path}
			detections[key] = det
		}
		det.Count += count
		cached := spans[category]
		if room := maxDetectionSpans - len(det.Spans); room > 0 && len(cached) > 0 {
			if room > len(cached) {
				room = len(cached)
			}
			det.Spans = append(det.Spans, cached[:room]...)
		}
	}
}
