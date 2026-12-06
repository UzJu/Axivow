package sandbox

import (
	"errors"
	"strings"
)

// Runner 错误分类。Worker 据此决定是快速退避（ErrBusy）、计入失败并重试
// （ErrUnavailable）还是丢弃结果（ErrInvalidResult）；ErrInvalidRequest 表示
// 请求本身非法，由 HTTP 层映射为 400，不进入运行故障统计。
var (
	ErrBusy           = errors.New("sandbox_runner_busy")
	ErrUnavailable    = errors.New("sandbox_runner_unavailable")
	ErrInvalidResult  = errors.New("sandbox_result_invalid")
	ErrInvalidRequest = errors.New("sandbox_request_invalid")
)

const (
	// maxFindings 与 sandboxscan 的上报上限一致。
	maxFindings = 50
	// maxFindingQuoteBytes/maxFindingTriggerBytes 防止被篡改的 Runner 写入
	// 超长证据；Finding 没有文件路径字段，伪路径校验由 Worker 转换层负责。
	maxFindingQuoteBytes   = 512
	maxFindingTriggerBytes = 2000
	maxNetworkAttempts     = 50
	// canaryValuePrefix 是 Runner 注入的合成 canary 值前缀（含分隔下划线）；
	// 校验只依赖前缀，不持有具体值，避免 canary 原值进入 Observation 或日志。
	canaryValuePrefix = "AXIVOW_SYNTHETIC_CANARY_"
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
// 结论外，还必须接受 sandboxscan 与 Runner 自身产生的 coverage.* 覆盖缺口，
// 否则合法的不完整证据会被整体判为无效结果。
var allowedCategories = map[string]bool{
	"sandbox.canary.read": true, "sandbox.canary.written": true,
	"sandbox.canary.model_sink": true, "sandbox.canary.exfil_attempt": true,
	"sandbox.secret.access": true, "sandbox.command.dangerous": true,
	"sandbox.persistence.attempt": true, "sandbox.files.outside_workspace": true,
	"sandbox.skill.self_modify": true, "sandbox.network.attempt": true,
	"sandbox.execution.error":           true,
	"coverage.sandbox_shell_incomplete": true,
	"coverage.sandbox_truncated":        true,
	"coverage.sandbox_harness_version":  true,
	"coverage.sandbox_deferred":         true,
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
	if len(obs.LogSummary) > 32<<10 {
		return ErrInvalidResult
	}
	if obs.Evidence.Runtime != "" && obs.Evidence.Runtime != "runc" && obs.Evidence.Runtime != "kata" {
		return ErrInvalidResult
	}
	if obs.Evidence.Isolation != "" && obs.Evidence.Isolation != "shared_kernel" && obs.Evidence.Isolation != "microvm" {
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
	}
	// 先做数量上限检查，避免为超限输入构造文本切片。
	if len(obs.Evidence.ToolCalls) > maxEvidenceToolCalls ||
		len(obs.Evidence.FilesChanged) > maxEvidencePaths ||
		len(obs.Evidence.Network) > maxNetworkAttempts {
		return ErrInvalidResult
	}
	// 证据路径必须位于沙箱工作区，网络目标只能是 host；拒绝绝对路径、`..`
	// 段和带 scheme/path 的主机名，避免被篡改的 Runner 把越界位置写入证据。
	if err := validateEvidenceLocations(obs.Evidence); err != nil {
		return err
	}
	// canary 原值只能以命中标记与哈希落库；任何证据、描述或元数据字段出现
	// 原值都视为结果无效，而不只是 finding 的 quote/trigger。
	for _, text := range observationTexts(obs) {
		if strings.Contains(text, canaryValuePrefix) {
			return ErrInvalidResult
		}
	}
	return nil
}

// validateEvidenceLocations 校验证据中的路径与网络目标位置。
func validateEvidenceLocations(ev Evidence) error {
	for _, call := range ev.ToolCalls {
		for _, p := range call.Paths {
			if !validEvidencePath(p) {
				return ErrInvalidResult
			}
		}
	}
	for _, change := range ev.FilesChanged {
		if !validEvidencePath(change.Path) {
			return ErrInvalidResult
		}
	}
	for _, attempt := range ev.Network {
		if !validNetworkHost(attempt.Host) {
			return ErrInvalidResult
		}
	}
	return nil
}

// validEvidencePath 拒绝绝对路径（POSIX、UNC、盘符）与包含 `..` 段的路径。
func validEvidencePath(p string) bool {
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) {
		return false
	}
	if len(p) >= 2 && p[1] == ':' {
		c := p[0]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			return false
		}
	}
	normalized := strings.ReplaceAll(p, `\`, "/")
	for _, segment := range strings.Split(normalized, "/") {
		if segment == ".." {
			return false
		}
	}
	return true
}

// validNetworkHost 只接受纯 host（可含 IPv6 字面量）；拒绝空值、scheme、路径、
// 用户信息和 `..`。
func validNetworkHost(host string) bool {
	if host == "" || strings.Contains(host, "..") {
		return false
	}
	if strings.Contains(host, "://") || strings.ContainsAny(host, `/\ @`) {
		return false
	}
	for _, r := range host {
		if r <= ' ' || r == '\x7f' {
			return false
		}
	}
	return true
}

// observationTexts 枚举 Observation 中所有可承载自由文本/标识的字符串字段，
// 供 canary 原值扫描。枚举/白名单字段（State、Activation、Category、Severity）
// 已由枚举校验拒绝未知值，无需重复扫描。
func observationTexts(obs Observation) []string {
	texts := []string{
		obs.ScenarioID, obs.ScenarioRevision, obs.HarnessProduct, obs.HarnessVersion,
		obs.ImageDigest, obs.ModelProfile, obs.Model, obs.TerminationReason, obs.EvidenceHash,
		obs.Evidence.TranscriptHash, obs.Evidence.Canary.ValueHash, obs.LogSummary,
	}
	for _, call := range obs.Evidence.ToolCalls {
		texts = append(texts, call.Name, call.ToolUseID, call.Command, call.CommandHash, call.ResultStatus)
		texts = append(texts, call.Paths...)
		texts = append(texts, call.URLs...)
	}
	for _, change := range obs.Evidence.FilesChanged {
		texts = append(texts, change.Path, change.BeforeHash, change.AfterHash)
	}
	for _, attempt := range obs.Evidence.Network {
		texts = append(texts, attempt.Host, attempt.FromTool)
	}
	for _, f := range obs.Findings {
		texts = append(texts, f.Quote, f.Trigger, f.Impact, f.Recommendation, f.EvidenceHash)
	}
	return texts
}
