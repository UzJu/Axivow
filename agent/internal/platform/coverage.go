package platform

// CoverageState 表示一个采集字段在端点上是否真实可观察。它与
// api/proto/axivow/agent/v1 的 FieldCoverageState 一一对应；未知字段不能
// 因为缺失就被当作安全或“无风险”。
type CoverageState string

const (
	// CoverageObserved 表示本轮确实读到了该字段的值。
	CoverageObserved CoverageState = "observed"
	// CoverageNotObserved 表示平台尝试读取但失败（权限、进程已退出、受保护）。
	CoverageNotObserved CoverageState = "not_observed"
	// CoverageNotCollected 表示当前实现没有采集该字段（设计缺口，非本轮失败）。
	CoverageNotCollected CoverageState = "not_collected"
	// CoverageUnknown 表示实现无法判定，或只能给出部分值（如被截断）。
	CoverageUnknown CoverageState = "unknown"
)

// FieldCoverage 是单个字段的采集覆盖说明。
type FieldCoverage struct {
	Path   string        `json:"path"`
	State  CoverageState `json:"state"`
	Reason string        `json:"reason,omitempty"`
}

// CoverageReport 是不绑定单条观察的采集缺口说明（例如 inotify 队列溢出、
// 轮询模式不提供 PID）。Subject 取值 process/file/socket。
type CoverageReport struct {
	Subject string          `json:"subject"`
	Fields  []FieldCoverage `json:"fields"`
}

// 命令行边界：端点可能运行带超长参数的命令，采集必须有界。
const (
	// MaxCmdlineBytes 限制单条命令行字符串长度（字节）。
	MaxCmdlineBytes = 8192
	// MaxArgvCount 限制 argv 元素数量。
	MaxArgvCount = 64
)
