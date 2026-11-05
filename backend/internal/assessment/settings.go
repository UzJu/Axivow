package assessment

import (
	"errors"
	"time"
)

// SkillAssessmentSettings 是组织级自动评估与沙箱评估开关。Source 为 yaml 时
// 表示使用部署默认值（组织尚未保存），organization 表示组织已保存的行。
type SkillAssessmentSettings struct {
	AutoEnabled        bool      `json:"auto_enabled"`
	SandboxEnabled     bool      `json:"sandbox_enabled"`
	SandboxTrigger     string    `json:"sandbox_trigger"`
	SandboxMinSeverity Severity  `json:"sandbox_min_severity"`
	Source             string    `json:"source"`
	UpdatedAt          time.Time `json:"updated_at,omitempty"`
}

// DefaultSkillAssessmentSettings 返回部署默认值：自动评估开启、沙箱关闭。
func DefaultSkillAssessmentSettings() SkillAssessmentSettings {
	return SkillAssessmentSettings{
		AutoEnabled: true, SandboxEnabled: false,
		SandboxTrigger: "all", SandboxMinSeverity: SeverityMedium, Source: "yaml",
	}
}

// Validate 校验取值；调用方在写入组织设置前执行。
func (s SkillAssessmentSettings) Validate() error {
	if s.SandboxTrigger != "all" && s.SandboxTrigger != "risk_findings" {
		return errors.New("invalid sandbox_trigger")
	}
	switch s.SandboxMinSeverity {
	case SeverityCritical, SeverityHigh, SeverityMedium, SeverityLow, SeverityInfo:
	default:
		return errors.New("invalid sandbox_min_severity")
	}
	return nil
}

// SandboxTask 是沙箱队列中的一条任务，Attempt 在每次领取时递增。
type SandboxTask struct {
	ID              string
	OrganizationID  string
	AssessmentRunID string
	ContentHash     string
	PolicyRevision  string
	TriggerMode     string
	Origin          string
	Priority        int
	State           string
	Attempt         int
	Failures        int
	AvailableAt     time.Time
	ClaimedAt       *time.Time
	LeaseExpiresAt  *time.Time
	LastError       string
}

// SandboxTaskSpec 描述入队一条沙箱任务所需的字段。
type SandboxTaskSpec struct {
	OrganizationID  string
	AssessmentRunID string
	ContentHash     string
	PolicyRevision  string
	TriggerMode     string
	Origin          string
	Priority        int
}
