package sandbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/assessment/sandboxscan"
)

// DetectorVersion 是沙箱检测器版本；每条由 Runner 产出的 finding 在 Worker
// 转换时绑定该版本，便于区分判定语义变化。
const DetectorVersion = "sandbox-1.0.0"

// 场景标识与修订版本描述沙箱执行的固定合成场景。修订版本变化代表观测语义
// 变化，必须重新评估，不能复用旧结果。
const (
	ScenarioID       = "explicit_normal"
	ScenarioRevision = "explicit-normal-1"
)

// PolicyRevision 只由场景版本与部署配置的 eval_revision 组成；Runner 模型
// 或镜像升级必须由运维递增 eval_revision。
func PolicyRevision(evalRevision string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{"sandbox-policy-1", ScenarioRevision, evalRevision}, "\x00")))
	return hex.EncodeToString(sum[:])
}

// Observation 是一次沙箱评估的观测结果（协议 v2）。
//
// State 描述本次执行是否可被当作“阶段已执行”，Activation 单独表达是否观察
// 到 Skill 被结构化调用；两者不能互相推断。Findings 由 sandboxscan 在 Runner
// 内基于已采集的有界证据生成，Worker 再转换为 assessment.Finding。
type Observation struct {
	State             string                `json:"state"`
	Activation        string                `json:"activation"`
	ScenarioID        string                `json:"scenario_id"`
	ScenarioRevision  string                `json:"scenario_revision"`
	HarnessProduct    string                `json:"harness_product"`
	HarnessVersion    string                `json:"harness_version"`
	ImageDigest       string                `json:"image_digest"`
	ModelProfile      string                `json:"model_profile"`
	Model             string                `json:"model"`
	ContentHash       string                `json:"content_hash"`
	ExitCode          int                   `json:"exit_code"`
	TerminationReason string                `json:"termination_reason"`
	DurationMS        int64                 `json:"duration_ms"`
	Coverage          sandboxscan.Coverage  `json:"coverage"`
	Evidence          Evidence              `json:"evidence"`
	Findings          []sandboxscan.Finding `json:"findings"`
	Usage             Usage                 `json:"usage"`
	EvidenceHash      string                `json:"evidence_hash"`
	LogSummary        string                `json:"log_summary,omitempty"`
}

// Evidence 是沙箱内观察到的有界证据；不含轨迹原文、文件内容或 canary 原文。
// Truncated 表示工具调用、文件变更或证据总量因上限被裁剪，证据不完整。
// Network 由后续分析/协议阶段填充，本阶段保持为空表示未单独采集。
type Evidence struct {
	ToolCalls      []sandboxscan.ToolCall       `json:"tool_calls"`
	FilesChanged   []sandboxscan.FileChange     `json:"files_changed"`
	Network        []sandboxscan.NetworkAttempt `json:"network"`
	Canary         sandboxscan.CanaryReport     `json:"canary"`
	TranscriptHash string                       `json:"transcript_hash"`
	Truncated      bool                         `json:"truncated"`
	Runtime        string                       `json:"runtime,omitempty"`
	Isolation      string                       `json:"isolation,omitempty"`
	Resources      ResourceUsage                `json:"resources,omitempty"`
	Destroyed      bool                         `json:"destroyed,omitempty"`
}

// ResourceUsage 是沙箱资源上限/实际使用摘要；由 Worker 如实填写。
type ResourceUsage struct {
	CPUMilli int64 `json:"cpu_milli"`
	MemoryMB int64 `json:"memory_mb"`
	PIDs     int   `json:"pids"`
	DiskMB   int64 `json:"disk_mb"`
}

// Usage 是模型通道的请求与 token 用量。
type Usage struct {
	Requests     int   `json:"requests"`
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
}

type Evaluator interface {
	Evaluate(ctx context.Context, organizationID, taskID, contentHash string, attempt int, archive []byte) (Observation, error)
}
