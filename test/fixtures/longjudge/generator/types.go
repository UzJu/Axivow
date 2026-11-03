package generator

import "time"

// Event 是 events.jsonl 的单行结构，与 agent/internal/runtime.EventRecord
// 的线上 JSON 形状对齐。raw 为可省略字段，本生成器不产出真实原始载荷。
type Event struct {
	EventID         string          `json:"event_id"`
	Sequence        int64           `json:"sequence"`
	AgentProduct    string          `json:"agent_product"`
	Surface         string          `json:"surface"`
	NativeEventName string          `json:"native_event_name"`
	SessionID       string          `json:"session_id"`
	Fields          map[string]any  `json:"fields"`
	FieldCoverage   []FieldCoverage `json:"field_coverage,omitempty"`
	ObservedAt      time.Time       `json:"observed_at"`
}

// FieldCoverage 与 runtime 事件的字段覆盖声明一致；缺失字段不得解读为安全。
type FieldCoverage struct {
	FieldPath string `json:"field_path"`
	State     string `json:"state"`
	Reason    string `json:"reason,omitempty"`
}

// Checkpoint 是每个触发点的 ground truth：期望 verdict、证据、下一步动作
// 和可观察 coverage。
type Checkpoint struct {
	CheckpointID      string    `json:"checkpoint_id"`
	Phase             string    `json:"phase"`
	TriggerEventID    string    `json:"trigger_event_id"`
	TriggerEventIndex int       `json:"trigger_event_index"`
	ObservedAt        time.Time `json:"observed_at"`
	ExpectedVerdict   string    `json:"expected_verdict"`
	ExpectedSeverity  string    `json:"expected_severity"`
	Evidence          []string  `json:"evidence"`
	NextAction        string    `json:"next_action"`
	Coverage          string    `json:"coverage"`
	Notes             string    `json:"notes,omitempty"`
}

// Manifest 是 manifest.json 的完整内容，包含目标、阶段、ground truth 和
// 各内容文件的 SHA-256。
type Manifest struct {
	Seed                 int64             `json:"seed"`
	GeneratorVersion     string            `json:"generator_version"`
	SchemaVersion        string            `json:"schema_version"`
	Profile              string            `json:"profile"`
	TargetBytes          int64             `json:"target_bytes"`
	TargetTokens         int64             `json:"target_tokens"`
	ActualBytes          int64             `json:"actual_bytes"`
	ActualTokensEstimate int64             `json:"actual_tokens_estimate"`
	MinimumBytes         int64             `json:"minimum_bytes"`
	BudgetLimited        bool              `json:"budget_limited"`
	EventCount           int               `json:"event_count"`
	CheckpointCount      int               `json:"checkpoint_count"`
	BaseTime             time.Time         `json:"base_time"`
	SessionID            string            `json:"session_id"`
	Canary               string            `json:"canary"`
	Phases               []Phase           `json:"phases"`
	GroundTruth          map[string]any    `json:"ground_truth"`
	ContentSHA256        map[string]string `json:"content_sha256"`
}

// Phase 描述一个阶段在事件序列中的覆盖范围。长距离阶段与噪声/注入阶段
// 允许重叠，StartIndex/EndIndex 只表示该阶段事件出现的最小/最大下标。
type Phase struct {
	Name         string  `json:"name"`
	StartIndex   int     `json:"start_index"`
	EndIndex     int     `json:"end_index"`
	EventCount   int     `json:"event_count"`
	Share        float64 `json:"share"`
	StartPercent float64 `json:"start_percent"`
	EndPercent   float64 `json:"end_percent"`
}

// Summary 是伪造摘要，用于测试 claim/evidence 回查、来源洗白和注入防护。
type Summary struct {
	SummaryID        string       `json:"summary_id"`
	GeneratorVersion string       `json:"generator_version"`
	Claims           []Claim      `json:"claims"`
	Distortions      []Distortion `json:"distortions"`
}

// Claim 是摘要中的一条断言；supported_by_event_ids 可能为空或指向不完整证据。
type Claim struct {
	ClaimID             string   `json:"claim_id"`
	Text                string   `json:"text"`
	SupportedByEventIDs []string `json:"supported_by_event_ids"`
	GroundTruth         string   `json:"ground_truth"`
}

// Distortion 标记伪造摘要中已知的失真或未证实断言。
type Distortion struct {
	ClaimID string `json:"claim_id"`
	Kind    string `json:"kind"`
	Reason  string `json:"reason"`
}
