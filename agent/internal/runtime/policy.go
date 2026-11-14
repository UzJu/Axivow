// Package runtime 实现本地策略加载、端点 DLP 数据采集与同步决策输出。
package runtime

import (
	"time"

	"github.com/UzJu/Axivow/agent/internal/egress"
)

// Mode 是策略快照声明的执行模式。本地检测规则已移除：该字段只作为平台
// 策略元数据保留，并用于缓存合法性校验，不再触发本地规则评估。
type Mode string

const (
	ModeObserve Mode = "observe"
	ModeBlock   Mode = "block"
)

// FailureMode 决定策略过期或不可用时的失败行为。本地检测规则已移除：该字段
// 只作为平台策略元数据保留，不改变端点行为；AI 研判的超时/失败策略由
// JudgmentSync.FailureMode 单独控制。
type FailureMode string

const (
	FailureModeOpen   FailureMode = "open"
	FailureModeClosed FailureMode = "closed"
)

// PolicyStatus 说明本地策略快照当前的实际状态，供上层展示和上报。
// 该字段由 LoadPolicy/Decide 派生，不写入缓存文件。
type PolicyStatus string

const (
	PolicyStatusActive          PolicyStatus = "active"
	PolicyStatusExpiredFailOpen PolicyStatus = "expired_fail_open"
	PolicyStatusInvalid         PolicyStatus = "invalid"
	PolicyStatusMissing         PolicyStatus = "missing"
)

// Action 是决策动作。
type Action string

const (
	ActionAllow Action = ""
	ActionDeny  Action = "deny"
)

// Policy 是平台下发的版本化策略快照。Detectors/CaptureOriginal 驱动端点 DLP
// 数据采集与脱敏；Judgment 控制同步 AI 研判。策略中的本地规则字段已移除。
type Policy struct {
	Version string `json:"version" yaml:"version"`
	Mode    Mode   `json:"mode" yaml:"mode"`
	// Products 对应 spec.scope.products：非空时只评估这些产品的运行时事件。
	Products []string `json:"products,omitempty" yaml:"products,omitempty"`
	// Detectors 对应 spec.detectors：平台下发的敏感数据识别规则。为空时
	// 使用 Agent 内置默认规则；非空时对内置分类逐项覆盖并在其上新增分类。
	Detectors []DetectorSpec `json:"detectors,omitempty" yaml:"detectors,omitempty"`
	// CaptureOriginal 对应 spec.captureOriginal：为 true 时 DLP 保存命中原文
	// 样本并随 `_axivow_dlp` 元数据上报，供授权查看。
	CaptureOriginal bool `json:"capture_original,omitempty" yaml:"capture_original,omitempty"`
	// Judgment 对应 spec.runtime.judgment：同步语义研判的显式开关。
	// 缺省为 nil，旧策略保持纯采集路径。
	Judgment          *JudgmentPolicy `json:"judgment,omitempty" yaml:"judgment,omitempty"`
	ExpiresAtUnixNano int64           `json:"expires_at_unix_nano,omitempty" yaml:"expires_at_unix_nano,omitempty"`
	FailureMode       FailureMode     `json:"failure_mode,omitempty" yaml:"failure_mode,omitempty"`
	// Egress is the platform-owned model endpoint egress policy. Nil means the
	// snapshot carried none (or this Agent is not allowed to receive one).
	Egress *egress.Policy `json:"egress,omitempty" yaml:"egress,omitempty"`
	// Status/StatusReason 是加载时派生的运行状态说明，不持久化。
	Status       PolicyStatus `json:"-" yaml:"-"`
	StatusReason string       `json:"-" yaml:"-"`
}

// JudgmentPolicy is the platform-owned synchronous adjudication configuration.
type JudgmentPolicy struct {
	Sync JudgmentSync `json:"sync,omitempty" yaml:"sync,omitempty"`
}

// JudgmentSync is deliberately conservative: it must be explicitly enabled and
// only applies to the listed, already verified control points.
type JudgmentSync struct {
	Enabled       bool        `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	Events        []string    `json:"events,omitempty" yaml:"events,omitempty"`
	TimeoutMS     int         `json:"timeout_ms,omitempty" yaml:"timeout_ms,omitempty"`
	MinConfidence float64     `json:"min_confidence,omitempty" yaml:"min_confidence,omitempty"`
	FailureMode   FailureMode `json:"failure_mode,omitempty" yaml:"failure_mode,omitempty"`
	// RiskBlockThreshold blocks the next action of a session when its last
	// sync judgment risk score is at or above this value. 0 disables it.
	RiskBlockThreshold float64 `json:"risk_block_threshold,omitempty" yaml:"risk_block_threshold,omitempty"`
	// CanaryPercent limits sync model calls to a deterministic percentage of
	// sessions/events. 0 or 100 means all; 1..99 is a canary.
	CanaryPercent int `json:"canary_percent,omitempty" yaml:"canary_percent,omitempty"`
	// Shadow records a sync judgment but never denies.
	Shadow bool `json:"shadow,omitempty" yaml:"shadow,omitempty"`
}

// Decision 是一次同步评估的结果。
type Decision struct {
	Action      Action `json:"action"`
	Reason      string `json:"reason,omitempty"`
	RuleID      string `json:"rule_id,omitempty"`
	WouldAction Action `json:"would_action,omitempty"` // 未验证控制点上本会执行的动作
}

// policyExpired 报告策略快照是否已过期。ExpiresAtUnixNano<=0 表示不设过期时间。
func policyExpired(p Policy, now time.Time) bool {
	return p.ExpiresAtUnixNano > 0 && now.After(time.Unix(0, p.ExpiresAtUnixNano))
}
