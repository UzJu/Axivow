package sandbox

import (
	"context"

	"github.com/UzJu/Axivow/backend/internal/assessment/sandboxscan"
)

// Observation 是一次沙箱评估的观测结果。
//
// Status/Activated 是当前协议的兼容字段；Task 3 会用 State/Activation、
// Coverage/Findings 统一，并重新校验。Evidence/Usage 在本任务先落地采集结果，
// 字段形态与后续协议 v2 保持一致，避免重复定义。
type Observation struct {
	Status       string   `json:"status"`
	Activated    bool     `json:"activated"`
	ContentHash  string   `json:"content_hash"`
	Image        string   `json:"image"`
	EvidenceHash string   `json:"evidence_hash,omitempty"`
	ExitCode     int      `json:"exit_code"`
	Reason       string   `json:"reason,omitempty"`
	Evidence     Evidence `json:"evidence"`
	Usage        Usage    `json:"usage"`
}

// Evidence 是沙箱内观察到的有界证据；不含轨迹原文、文件内容或 canary 原文。
// Truncated 表示工具调用或文件变更因上限被裁剪，证据不完整。
// Network 由后续分析/协议阶段填充，本阶段保持为空表示未单独采集。
type Evidence struct {
	ToolCalls      []sandboxscan.ToolCall       `json:"tool_calls"`
	FilesChanged   []sandboxscan.FileChange     `json:"files_changed"`
	Network        []sandboxscan.NetworkAttempt `json:"network"`
	Canary         sandboxscan.CanaryReport     `json:"canary"`
	TranscriptHash string                       `json:"transcript_hash"`
	Truncated      bool                         `json:"truncated"`
}

// Usage 是模型通道的请求与 token 用量。
type Usage struct {
	Requests     int   `json:"requests"`
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
}

type Evaluator interface {
	Evaluate(context.Context, string, string, []byte) (Observation, error)
}
