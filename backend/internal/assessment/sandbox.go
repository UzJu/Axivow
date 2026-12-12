package assessment

import (
	"encoding/json"
	"time"
)

// SandboxEvidence 是一次沙箱执行尝试的持久化证据摘要（sandbox_runs 行）。
// Coverage/Evidence 保存 Runner 上报的原始 JSON，由读取方按版本解释，避免
// Backend 领域模型绑定某个 Harness 版本的内部结构。
type SandboxEvidence struct {
	RunID             string          `json:"run_id"`
	Attempt           int             `json:"attempt"`
	ContentHash       string          `json:"content_hash"`
	PolicyRevision    string          `json:"policy_revision"`
	State             string          `json:"state"`
	Activation        string          `json:"activation"`
	ScenarioID        string          `json:"scenario_id"`
	ScenarioRevision  string          `json:"scenario_revision"`
	HarnessProduct    string          `json:"harness_product"`
	HarnessVersion    string          `json:"harness_version"`
	ImageDigest       string          `json:"image_digest"`
	ModelProfile      string          `json:"model_profile"`
	Model             string          `json:"model"`
	TerminationReason string          `json:"termination_reason"`
	ExitCode          *int            `json:"exit_code,omitempty"`
	LogSummary        string          `json:"log_summary,omitempty"`
	AvailableAttempts []int           `json:"available_attempts,omitempty"`
	DurationMS        int64           `json:"duration_ms"`
	Coverage          json.RawMessage `json:"coverage"`
	Evidence          json.RawMessage `json:"evidence"`
	EvidenceHash      string          `json:"evidence_hash"`
	ModelRequests     int             `json:"model_requests"`
	InputTokens       int64           `json:"input_tokens"`
	OutputTokens      int64           `json:"output_tokens"`
	CreatedAt         time.Time       `json:"created_at"`
}

// SandboxQueueStats 是部署级沙箱队列快照，供控制台展示 Runner 积压。计数跨
// 组织（Worker 全局领取任务）；Deferred 统计因队列上限而推迟、等待下一轮补建
// 的 run 数，OldestQueuedSeconds 为最老 queued 任务的等待时长。
type SandboxQueueStats struct {
	Queued              int   `json:"queued"`
	Running             int   `json:"running"`
	RetryWait           int   `json:"retry_wait"`
	Failed              int   `json:"failed"`
	Deferred            int   `json:"deferred"`
	OldestQueuedSeconds int64 `json:"oldest_queued_seconds"`
}

// FinalRunState 按 spec 4.5 聚合阶段状态得到 run 终态。stageStates 可以包含
// sandbox 键（快速阶段写入的 pending），但沙箱阶段结果只由 sandboxState 决定：
// 空字符串表示沙箱按部署策略未执行（开关关闭），与 not_triggered 一样不参与
// 完整性判定，也不计入 completed。
//
//   - 所有实际执行的检测器都是 completed → completed；
//   - 没有任何检测器 completed → inconclusive；
//   - 至少一个 completed 且存在覆盖缺口 → partial。
func FinalRunState(stageStates map[string]string, sandboxState string) RunState {
	completed := 0
	incomplete := false
	for stage, state := range stageStates {
		if stage == "sandbox" {
			continue
		}
		switch state {
		case "completed":
			completed++
		case "not_triggered":
			// 按策略不执行的阶段不构成覆盖缺口。
		default:
			incomplete = true
		}
	}
	switch sandboxState {
	case "completed":
		completed++
	case "", "not_triggered":
		// 未执行（开关关闭）或按策略跳过，不参与完整性判定。
	default:
		incomplete = true
	}
	if completed == 0 {
		return RunInconclusive
	}
	if incomplete {
		return RunPartial
	}
	return RunCompleted
}

// FastStageComplete 判断快速阶段是否给出了完整、可判断风险的结论。任一阶段
// 未完成（unavailable/timeout/failed/unsupported 等）或没有任何 completed
// 阶段时返回 false；调用方据此把风险触发模式按“有风险”处理，避免因 AI 不可用
// 漏掉动态验证。
func FastStageComplete(stageStates map[string]string) bool {
	completed := false
	for stage, state := range stageStates {
		if stage == "sandbox" {
			continue
		}
		switch state {
		case "completed":
			completed = true
		case "not_triggered":
		default:
			return false
		}
	}
	return completed
}

// SeverityAtLeast 判断 severity 是否达到 min。空 severity 表示没有可判断的
// finding，一律不满足任何阈值。
func SeverityAtLeast(severity, min Severity) bool {
	if severity == "" {
		return false
	}
	return severityPriority(severity) >= severityPriority(min)
}
