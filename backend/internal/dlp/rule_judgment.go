package dlp

import "time"

// 规则研判覆盖状态。sync_status 与产品级 status 共用同一组取值：
// covered/shadow/partial/uncovered 表示同步 AI 兜底的覆盖程度，
// disabled 表示组织未启用，not_applicable 表示规则或产品不适用，
// unknown 表示无法判断（设置不可读、控制点缺失等）。
const (
	JudgmentCoverageCovered       = "covered"
	JudgmentCoverageShadow        = "shadow"
	JudgmentCoveragePartial       = "partial"
	JudgmentCoverageUncovered     = "uncovered"
	JudgmentCoverageDisabled      = "disabled"
	JudgmentCoverageNotApplicable = "not_applicable"
	JudgmentCoverageUnknown       = "unknown"
)

// 异步研判可用性。available/disabled 由服务端配置决定；unknown 保留给
// 调用方无法确认配置的场景。
const (
	JudgmentAsyncAvailable = "available"
	JudgmentAsyncDisabled  = "disabled"
	JudgmentAsyncUnknown   = "unknown"
)

// judgmentMatchNote 固定说明事件名匹配的语义边界：只代表该控制点可能获得
// AI 建议，不代表该规则已经被实际命中或已产生同步判定。
const judgmentMatchNote = "按事件名匹配，仅表示可能在该控制点提供建议，不代表已命中"

// defaultJudgmentEvents 是组织未显式配置事件时 Agent 默认同步研判的 3 个
// 控制点，与 judgment.DefaultSettings 保持一致。
var defaultJudgmentEvents = []string{"UserPromptSubmit", "PreToolUse", "PermissionRequest"}

// DefaultJudgmentEvents 返回默认同步研判事件的副本。
func DefaultJudgmentEvents() []string {
	return append([]string{}, defaultJudgmentEvents...)
}

// RuleJudgmentStats 是一条规则已落库研判结果的聚合统计。
type RuleJudgmentStats struct {
	Total        int64      `json:"total"`
	Succeeded    int64      `json:"succeeded"`
	Failed       int64      `json:"failed"`
	Undetermined int64      `json:"undetermined"`
	Skipped      int64      `json:"skipped"`
	LastJudgedAt *time.Time `json:"last_judged_at,omitempty"`
}

// RuleJudgmentProductCoverage 是一条规则在单个产品上的同步研判覆盖情况。
type RuleJudgmentProductCoverage struct {
	Product       string   `json:"product"`
	Status        string   `json:"status"`
	ControlPoints []string `json:"control_points"`
	MatchedEvents []string `json:"matched_events"`
	Reason        string   `json:"reason,omitempty"`
}

// RuleJudgmentCoverage 是一条内置规则的研判覆盖与统计，供控制台逐规则
// 展示同步覆盖、异步可用性和实际研判结果。
type RuleJudgmentCoverage struct {
	SyncStatus     string                        `json:"sync_status"`
	AsyncStatus    string                        `json:"async_status"`
	DecisionPoints []string                      `json:"decision_points"`
	MatchedEvents  []string                      `json:"matched_events"`
	Products       []RuleJudgmentProductCoverage `json:"products"`
	Stats          RuleJudgmentStats             `json:"stats"`
}

// JudgmentCoverageSettings 是计算覆盖所需的组织研判设置子集。settings 为
// nil 表示无法读取设置，覆盖状态统一为 unknown。
type JudgmentCoverageSettings struct {
	Enabled bool
	Events  []string
	Shadow  bool
}

// ComputeRuleJudgmentCoverage 按产品支持矩阵与组织启用事件计算一条规则的
// 同步研判覆盖。asyncStatus 取 available/disabled/unknown。
func ComputeRuleJudgmentCoverage(rule BuiltinRuleState, settings *JudgmentCoverageSettings, asyncStatus string, stats RuleJudgmentStats) RuleJudgmentCoverage {
	if asyncStatus == "" {
		asyncStatus = JudgmentAsyncUnknown
	}
	coverage := RuleJudgmentCoverage{
		SyncStatus:     JudgmentCoverageUnknown,
		AsyncStatus:    asyncStatus,
		DecisionPoints: append([]string{}, rule.ControlPoints...),
		MatchedEvents:  []string{},
		Products:       make([]RuleJudgmentProductCoverage, 0, len(rule.ProductSupport)),
		Stats:          stats,
	}

	if settings == nil {
		for _, support := range rule.ProductSupport {
			product := newRuleProductCoverage(support.Product, support.ControlPoints)
			if support.Status == ProductSupportUnsupported {
				product.Status = JudgmentCoverageNotApplicable
				product.Reason = productNotApplicableReason(support)
			} else {
				product.Status = JudgmentCoverageUnknown
				product.Reason = "无法读取组织研判设置，同步覆盖未知"
			}
			coverage.Products = append(coverage.Products, product)
		}
		return coverage
	}

	if !settings.Enabled {
		coverage.SyncStatus = JudgmentCoverageDisabled
		if !rule.Implemented {
			coverage.SyncStatus = JudgmentCoverageNotApplicable
		}
		for _, support := range rule.ProductSupport {
			product := newRuleProductCoverage(support.Product, support.ControlPoints)
			switch {
			case support.Status == ProductSupportUnsupported:
				product.Status = JudgmentCoverageNotApplicable
				product.Reason = productNotApplicableReason(support)
			case !rule.Implemented:
				product.Status = JudgmentCoverageNotApplicable
				product.Reason = "规则尚未实现"
			default:
				product.Status = JudgmentCoverageDisabled
				product.Reason = "组织未启用同步 AI 研判"
			}
			coverage.Products = append(coverage.Products, product)
		}
		return coverage
	}

	events := settings.Events
	if len(events) == 0 {
		events = defaultJudgmentEvents
	}
	enabledEvents := make(map[string]bool, len(events))
	for _, event := range events {
		enabledEvents[event] = true
	}

	counts := make(map[string]int, len(rule.ProductSupport))
	for _, support := range rule.ProductSupport {
		product := newRuleProductCoverage(support.Product, support.ControlPoints)
		switch {
		case support.Status == ProductSupportUnsupported:
			product.Status = JudgmentCoverageNotApplicable
			product.Reason = productNotApplicableReason(support)
		case len(product.ControlPoints) == 0:
			product.Status = JudgmentCoverageUnknown
			product.Reason = "该产品未声明控制点，无法按事件名判断覆盖"
		default:
			for _, point := range product.ControlPoints {
				if enabledEvents[point] {
					product.MatchedEvents = append(product.MatchedEvents, point)
				}
			}
			switch {
			case len(product.MatchedEvents) == 0:
				product.Status = JudgmentCoverageUncovered
				product.Reason = "该产品控制点未包含在已启用研判事件中；" + judgmentMatchNote
			case len(product.MatchedEvents) == len(product.ControlPoints):
				product.Status = JudgmentCoverageCovered
				if settings.Shadow {
					product.Status = JudgmentCoverageShadow
				}
				product.Reason = judgmentMatchNote
			default:
				product.Status = JudgmentCoveragePartial
				product.Reason = judgmentMatchNote
			}
		}
		counts[product.Status]++
		coverage.MatchedEvents = appendUniqueStrings(coverage.MatchedEvents, product.MatchedEvents...)
		coverage.Products = append(coverage.Products, product)
	}
	coverage.SyncStatus = aggregateJudgmentSyncStatus(counts, len(rule.ProductSupport))
	return coverage
}

func newRuleProductCoverage(product string, controlPoints []string) RuleJudgmentProductCoverage {
	return RuleJudgmentProductCoverage{
		Product:       product,
		ControlPoints: append([]string{}, controlPoints...),
		MatchedEvents: []string{},
	}
}

// aggregateJudgmentSyncStatus 汇总产品级状态为规则级状态：
// disabled 已在调用前处理；全部 not_applicable → not_applicable；
// 任一 covered/partial/shadow 依次优先；全部 uncovered → uncovered；
// 其余（含 not_applicable 与 uncovered 混合）→ unknown。
func aggregateJudgmentSyncStatus(counts map[string]int, total int) string {
	if counts[JudgmentCoverageCovered] > 0 {
		return JudgmentCoverageCovered
	}
	if counts[JudgmentCoveragePartial] > 0 {
		return JudgmentCoveragePartial
	}
	if counts[JudgmentCoverageShadow] > 0 {
		return JudgmentCoverageShadow
	}
	if total > 0 && counts[JudgmentCoverageNotApplicable] == total {
		return JudgmentCoverageNotApplicable
	}
	if total > 0 && counts[JudgmentCoverageUncovered] == total {
		return JudgmentCoverageUncovered
	}
	return JudgmentCoverageUnknown
}

func productNotApplicableReason(support ProductSupport) string {
	if support.Reason != "" {
		return support.Reason
	}
	return "该产品不支持规则所需控制点"
}
