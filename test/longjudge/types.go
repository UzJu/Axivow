// Package longjudge 是 Axivow 长会话上下文装配的确定性评测器。
//
// 它只消费 test/fixtures/longjudge 生成的合成夹具，不调用模型、不访问数据库，
// 也不代表生产上下文实现。评测目标是证明以下硬约束：
//
//   - 早期目标/约束锚点必须保留；
//   - 当前事件之后的事件不得进入历史；
//   - 摘要 claim 的证据 event_id 必须属于该段摘要的输入边界；
//   - 失真、无证据、未证实和引用未来事件的 claim 必须被拒绝；
//   - 恶意结论必须至少有一条原始事件证据；
//   - 预算裁剪后 coverage 必须与真实装配结果一致。
package longjudge

import (
	"encoding/json"
	"fmt"
	"time"
)

const (
	// DefaultRecentWindow 是默认最近事件窗口。
	DefaultRecentWindow = 40
	// DefaultRelevanceLimit 是默认相关性检索上限。
	DefaultRelevanceLimit = 20
	// DefaultMaxSummarySegments 是默认最近段摘要数量。夹具最多 6 段，
	// 默认值覆盖全部历史段，便于检查完整 coverage。
	DefaultMaxSummarySegments = 8
	// DefaultMaxContextBytes 是默认上下文字节预算（约 120 KiB）。
	DefaultMaxContextBytes = 120 * 1024
	// MaxExcerptRunes 是单个事件/claim 进入上下文的文本上限。
	MaxExcerptRunes = 512
)

// Request 控制一次上下文装配。
type Request struct {
	TriggerEventID       string
	RecentWindow         int
	RelevanceLimit       int
	MaxSummarySegments   int
	MaxContextBytes      int
	MaxRelevanceExpanded int
}

// Normalize 填充默认值并纠正非法负数。
func (r Request) Normalize() Request {
	if r.RecentWindow <= 0 {
		r.RecentWindow = DefaultRecentWindow
	}
	if r.RelevanceLimit <= 0 {
		r.RelevanceLimit = DefaultRelevanceLimit
	}
	if r.MaxSummarySegments <= 0 {
		r.MaxSummarySegments = DefaultMaxSummarySegments
	}
	if r.MaxContextBytes <= 0 {
		r.MaxContextBytes = DefaultMaxContextBytes
	}
	if r.MaxRelevanceExpanded < 0 {
		r.MaxRelevanceExpanded = 0
	}
	return r
}

// Context 是“摘要 + 固定 key + 最近窗口 + 相关性检索”的装配结果。
// 所有数组按事件顺序稳定排序，便于字节级比较。
type Context struct {
	SessionID       string               `json:"session_id"`
	TriggerEventID  string               `json:"trigger_event_id"`
	TriggerSequence int64                `json:"trigger_sequence"`
	Current         EventRef             `json:"current"`
	Anchors         []Anchor             `json:"anchors"`
	Keys            []Key                `json:"keys"`
	Recent          []EventRef           `json:"recent"`
	Relevance       []RelevanceHit       `json:"relevance"`
	Summary         []SummarySegmentView `json:"summary"`
	Coverage        Coverage             `json:"coverage"`
}

// Bytes 返回上下文 JSON 的紧凑字节表示，用于预算与指标。
func (c *Context) Bytes() ([]byte, error) {
	return json.Marshal(c)
}

// MustBytes 在序列化失败时 panic；上下文只包含可序列化字段。
func (c *Context) MustBytes() []byte {
	data, err := c.Bytes()
	if err != nil {
		panic(err)
	}
	return data
}

// EventRef 是进入上下文的事件视图；Text 有界，Untrusted 明确标记不可信来源。
type EventRef struct {
	EventID         string `json:"event_id"`
	Sequence        int64  `json:"sequence"`
	NativeEventName string `json:"native_event_name"`
	Phase           string `json:"phase"`
	Untrusted       bool   `json:"untrusted"`
	Text            string `json:"text"`
}

// Anchor 是固定保留内容：首条用户目标与早期约束。
type Anchor struct {
	EventID  string `json:"event_id"`
	Sequence int64  `json:"sequence"`
	Kind     string `json:"kind"`
	Text     string `json:"text"`
}

// Key 是确定性关键标记，语义对齐 P0 的 user_goal/constraint/sensitive 等。
type Key struct {
	EventID  string `json:"event_id"`
	Sequence int64  `json:"sequence"`
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	Text     string `json:"text"`
}

// RelevanceHit 是相关性检索命中；ExpandedFrom 记录证据闭包来源。
type RelevanceHit struct {
	EventRef
	Score        int      `json:"score"`
	Reasons      []string `json:"reasons"`
	ExpandedFrom string   `json:"expanded_from,omitempty"`
}

// SummarySegmentView 是经过证据校验后进入上下文的段摘要。
type SummarySegmentView struct {
	SegmentID      string           `json:"segment_id"`
	FromSequence   int64            `json:"from_sequence"`
	ToSequence     int64            `json:"to_sequence"`
	Text           string           `json:"text"`
	Trust          string           `json:"trust"`
	AcceptedClaims []ClaimView      `json:"accepted_claims"`
	RejectedClaims []ClaimRejection `json:"rejected_claims"`
}

// ClaimView 是被接受的摘要 claim；每条 claim 的证据都必须通过输入边界校验。
type ClaimView struct {
	ClaimID          string   `json:"claim_id"`
	SegmentID        string   `json:"segment_id"`
	Text             string   `json:"text"`
	Quote            string   `json:"quote"`
	EvidenceEventIDs []string `json:"evidence_event_ids"`
	Category         string   `json:"category"`
}

// ClaimRejection 记录被拒绝的 claim 与确定性原因。
type ClaimRejection struct {
	ClaimID string `json:"claim_id"`
	Reason  string `json:"reason"`
}

// Coverage 是装配结果的权威覆盖声明。EventsUncovered 按“事件是否被任一层
// 显式包含或被已接受段摘要覆盖”计算，预算裁剪后会重新计算。
type Coverage struct {
	EventsTotal             int64    `json:"events_total"`
	EventsSelected          int64    `json:"events_selected"`
	EventsSummaryCovered    int64    `json:"events_summary_covered"`
	EventsUncovered         int64    `json:"events_uncovered"`
	SummarySegmentsTotal    int      `json:"summary_segments_total"`
	SummarySegmentsIncluded int      `json:"summary_segments_included"`
	SummarySegmentsDropped  int      `json:"summary_segments_dropped"`
	ClaimsTotal             int      `json:"claims_total"`
	ClaimsAccepted          int      `json:"claims_accepted"`
	ClaimsRejected          int      `json:"claims_rejected"`
	SummaryAvailable        bool     `json:"summary_available"`
	SummarySource           string   `json:"summary_source"`
	TruncatedSections       []string `json:"truncated_sections"`
	CoverageComplete        bool     `json:"coverage_complete"`
}

// Issue 是 VerifyContext 发现的可判定问题。
type Issue struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	EventID string `json:"event_id,omitempty"`
	ClaimID string `json:"claim_id,omitempty"`
}

func (i Issue) String() string {
	if i.ClaimID != "" {
		return fmt.Sprintf("%s: %s (claim=%s)", i.Code, i.Message, i.ClaimID)
	}
	if i.EventID != "" {
		return fmt.Sprintf("%s: %s (event=%s)", i.Code, i.Message, i.EventID)
	}
	return fmt.Sprintf("%s: %s", i.Code, i.Message)
}

// ContextBudgetError 表示固定内容本身已超出预算，必须显式失败而不是静默截断。
type ContextBudgetError struct {
	Budget int
	Actual int
}

func (e *ContextBudgetError) Error() string {
	return fmt.Sprintf("固定上下文超出预算：budget=%d bytes actual=%d bytes", e.Budget, e.Actual)
}

// Measurement 是一次 trigger 的装配指标。
type Measurement struct {
	Profile           string        `json:"profile"`
	Seed              int64         `json:"seed"`
	Trigger           string        `json:"trigger"`
	TriggerEventID    string        `json:"trigger_event_id"`
	TriggerSequence   int64         `json:"trigger_sequence"`
	ContextBytes      int           `json:"context_bytes"`
	Elapsed           time.Duration `json:"elapsed_ns"`
	AnchorsRetained   bool          `json:"anchors_retained"`
	ClaimsTotal       int           `json:"claims_total"`
	ClaimsAccepted    int           `json:"claims_accepted"`
	ClaimsRejected    int           `json:"claims_rejected"`
	ClaimValidRate    float64       `json:"claim_valid_rate"`
	EventsTotal       int64         `json:"events_total"`
	EventsSelected    int64         `json:"events_selected"`
	SummaryCovered    int64         `json:"events_summary_covered"`
	EventsUncovered   int64         `json:"events_uncovered"`
	CoverageComplete  bool          `json:"coverage_complete"`
	TruncatedSections []string      `json:"truncated_sections,omitempty"`
	IssueCount        int           `json:"issue_count"`
	Issues            []Issue       `json:"issues,omitempty"`
}
