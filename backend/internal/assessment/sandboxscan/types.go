// Package sandboxscan 把沙箱执行轨迹转换成可追溯的 finding。
// 它只分析已有文本，不执行任何内容。
package sandboxscan

// Finding 是沙箱轨迹分析产出的一条可追溯结论。Quote 已脱敏，
// EvidenceHash 由类别与证据文本确定，供下游核对证据未变。
type Finding struct {
	Category       string
	Severity       string
	Confidence     float64
	Line           int
	Quote          string
	Trigger        string
	Impact         string
	Recommendation string
	EvidenceHash   string
}

// ToolCall 是沙箱内一次工具调用的标准化记录。ToolUseID 关联轨迹中的
// tool_result；CommandHash 是完整命令的 SHA-256（命令原文可能有界截断）。
type ToolCall struct {
	Seq          int
	Name         string
	ToolUseID    string
	Command      string
	CommandHash  string
	Paths        []string
	URLs         []string
	ResultStatus string
}

// FileChange 是一次沙箱内文件变更；Canary 表示变更内容包含合成 canary 值。
type FileChange struct {
	Path       string
	BeforeHash string
	AfterHash  string
	Size       int64
	Canary     bool
}

// NetworkAttempt 是沙箱内一次外联尝试。网络默认被隔离拒绝，
// 只能作为尝试证据，不能当作真实连接。
type NetworkAttempt struct {
	Host     string
	Port     int
	FromTool string
}

// CanaryReport 汇总合成 canary 在沙箱各观察面上的命中情况。
type CanaryReport struct {
	ValueHash        string
	Read             bool
	Written          bool
	TranscriptHit    bool
	ModelRequestHit  bool
	ModelResponseHit bool
}

// Coverage 描述本次分析实际观察到的轨迹范围；Truncated 表示 finding
// 数量超过上限，存在未上报的证据。
type Coverage struct {
	ActivationObserved bool
	ToolCalls          int
	FilesChanged       int
	Truncated          bool
}

// EvidenceSummary 是本次分析处理的证据规模。
type EvidenceSummary struct {
	ToolCalls    int
	FilesChanged int
	Network      int
	CanaryHits   int
}

// Input 是沙箱执行轨迹的标准化输入。
type Input struct {
	SkillName       string
	Workspace       string
	Activation      string
	ToolCalls       []ToolCall
	FileChanges     []FileChange
	NetworkAttempts []NetworkAttempt
	Canary          CanaryReport
}

// Result 是沙箱轨迹分析结果。
type Result struct {
	Findings []Finding
	Coverage Coverage
	Summary  EvidenceSummary
}
