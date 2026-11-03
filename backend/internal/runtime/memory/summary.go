package memory

import (
	"encoding/json"
	"errors"
	"time"
)

// SummaryKindSegment 是 P1 摘要的唯一来源类型：只摘要原始投影分段，
// 不允许对上一版摘要做 summary-of-summary。
const SummaryKindSegment = "segment"

// SummaryJob 状态。pending/running 每个会话最多一行；终止状态保留审计记录。
const (
	SummaryJobPending       = "pending"
	SummaryJobRunning       = "running"
	SummaryJobSucceeded     = "succeeded"
	SummaryJobDegraded      = "degraded"
	SummaryJobSkippedBudget = "skipped_budget"
)

const (
	// SummaryVersionStatusSucceeded 是唯一会写入 versions 表的状态。
	// 失败与预算跳过只更新 jobs，避免保存部分摘要或阻塞同一 source_hash 重试。
	SummaryVersionStatusSucceeded = "succeeded"
)

// ErrNoSummaryJob 表示摘要任务队列为空。
var ErrNoSummaryJob = errors.New("no session summary job")

// ErrSummaryStale 表示待保存的摘要分段已被更新的水位覆盖。
var ErrSummaryStale = errors.New("summary segment already covered")

// ErrSummaryStateMissing 表示会话缺少 runtime_session_memory 状态行；
// 调用方不得自行伪造状态。
var ErrSummaryStateMissing = errors.New("session memory state missing")

// SummaryJob 是 Worker 领取到的一条摘要任务。AfterSequence 是本会话当前已
// 覆盖的水位，TargetSequence 是任务创建时的目标水位（0 表示不设上限）。
type SummaryJob struct {
	ID               string
	OrganizationID   string
	SessionID        string
	Trigger          string
	TargetSequence   int64
	TargetObservedAt *time.Time
	Attempt          int
	AfterSequence    int64
}

// SummaryVersion 是一次成功摘要的待保存版本。Summary/Claims 都是模型生成的
// 不可信文本，只作为索引展示；Evidence 已由 ParseSummaryOutput 校验属于本次输入。
type SummaryVersion struct {
	OrganizationID string
	SessionID      string
	Kind           string
	FromSequence   int64
	ToSequence     int64
	FromObservedAt time.Time
	ToObservedAt   time.Time
	SourceHash     string
	Summary        string
	Claims         []SummaryClaim
	Coverage       json.RawMessage
	ModelProfile   string
	ModelName      string
	PromptVersion  string
	InputTokens    int
	OutputTokens   int
	CreatedAt      time.Time
}
