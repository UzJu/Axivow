package sandbox

import (
	"errors"
	"strings"
)

// Runner 错误分类。Worker 据此决定是快速退避（ErrBusy）、计入失败并重试
// （ErrUnavailable）还是丢弃结果（ErrInvalidResult），不能把三者混为一种状态。
var (
	ErrBusy          = errors.New("sandbox_runner_busy")
	ErrUnavailable   = errors.New("sandbox_runner_unavailable")
	ErrInvalidResult = errors.New("sandbox_result_invalid")
)

const (
	// maxFindings 与 sandboxscan 的上报上限一致。
	maxFindings = 50
	// maxFindingQuoteBytes/maxFindingTriggerBytes 防止被篡改的 Runner 写入
	// 超长证据；Finding 没有文件路径字段，伪路径校验由 Worker 转换层负责。
	maxFindingQuoteBytes   = 512
	maxFindingTriggerBytes = 2000
	maxNetworkAttempts     = 50
	// canaryValuePrefix 是 Runner 注入的合成 canary 值前缀；校验只依赖前缀，
	// 不持有具体值，避免 canary 原值进入 Observation 或日志。
	canaryValuePrefix = "AXIVOW_SYNTHETIC_CANARY"
)

var allowedStates = map[string]bool{
	"completed": true, "not_exercised": true, "unsupported": true,
	"timed_out": true, "failed": true,
}

var allowedActivations = map[string]bool{
	"activated": true, "not_activated": true, "unknown": true,
}

var allowedSeverities = map[string]bool{
	"critical": true, "high": true, "medium": true, "low": true, "info": true,
}

// allowedCategories 是沙箱检测器允许输出的类别白名单。除计划列出的沙箱
// 结论外，还必须接受 sandboxscan 自身产生的 coverage.* 覆盖缺口，否则合法的
// 不完整证据会被整体判为无效结果。
var allowedCategories = map[string]bool{
	"sandbox.canary.read": true, "sandbox.canary.written": true,
	"sandbox.canary.model_sink": true, "sandbox.canary.exfil_attempt": true,
	"sandbox.secret.access": true, "sandbox.command.dangerous": true,
	"sandbox.persistence.attempt": true, "sandbox.files.outside_workspace": true,
	"sandbox.skill.self_modify": true, "sandbox.network.attempt": true,
	"sandbox.execution.error":           true,
	"coverage.sandbox_shell_incomplete": true, "coverage.sandbox_truncated": true,
}

// ValidateObservation 校验 Runner 返回的 Observation 是否来自本次请求且
// 落在协议允许的范围内。结果校验失败按 ErrInvalidResult 处理，不落库，
// 避免被篡改的 Runner 或恶意 Skill 写入任意证据。
func ValidateObservation(obs Observation, hash string) error {
	if hash == "" || obs.ContentHash != hash {
		return ErrInvalidResult
	}
	if !allowedStates[obs.State] || !allowedActivations[obs.Activation] {
		return ErrInvalidResult
	}
	if len(obs.Findings) > maxFindings {
		return ErrInvalidResult
	}
	for _, f := range obs.Findings {
		if !allowedCategories[f.Category] || !allowedSeverities[f.Severity] {
			return ErrInvalidResult
		}
		if f.Confidence < 0 || f.Confidence > 1 || f.Line < 0 {
			return ErrInvalidResult
		}
		if len(f.Quote) > maxFindingQuoteBytes || len(f.Trigger) > maxFindingTriggerBytes {
			return ErrInvalidResult
		}
		// canary 原值只能以命中标记与哈希落库，不得出现在任何 finding 证据中。
		if strings.Contains(f.Quote, canaryValuePrefix) || strings.Contains(f.Trigger, canaryValuePrefix) {
			return ErrInvalidResult
		}
	}
	if len(obs.Evidence.ToolCalls) > maxEvidenceToolCalls ||
		len(obs.Evidence.FilesChanged) > maxEvidencePaths ||
		len(obs.Evidence.Network) > maxNetworkAttempts {
		return ErrInvalidResult
	}
	return nil
}
