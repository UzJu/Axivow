package config

import (
	"fmt"
	"regexp"

	"go.yaml.in/yaml/v3"
)

// AssessmentAutoConfig 是 Skill 自动评估的部署级配置。enabled、sandbox.enabled、
// sandbox.trigger 和 sandbox.min_severity 是组织未保存设置时使用的默认值；
// concurrency、队列与配额参数只由部署配置决定，组织不能覆盖。
type AssessmentAutoConfig struct {
	Enabled              bool                    `yaml:"enabled"`
	Detectors            []string                `yaml:"detectors"`
	ModelProfile         string                  `yaml:"model_profile"`
	SweepIntervalSeconds int                     `yaml:"sweep_interval_seconds"`
	BatchLimit           int                     `yaml:"batch_limit"`
	MaxRunsPerHour       int                     `yaml:"max_runs_per_hour_per_org"`
	RetryBackoffSeconds  int                     `yaml:"retry_backoff_seconds"`
	Concurrency          int                     `yaml:"concurrency"`
	TaskTimeoutSeconds   int                     `yaml:"task_timeout_seconds"`
	Sandbox              AssessmentSandboxConfig `yaml:"sandbox"`
}

// AssessmentSandboxConfig 只控制自动沙箱补建与队列容量；Runner 连接参数仍由
// 顶层 sandbox 段提供，两者不要混用。
type AssessmentSandboxConfig struct {
	Enabled           bool   `yaml:"enabled"`
	Trigger           string `yaml:"trigger"`
	MinSeverity       string `yaml:"min_severity"`
	Concurrency       int    `yaml:"concurrency"`
	QueueLimit        int    `yaml:"queue_limit"`
	MaxRunsPerHour    int    `yaml:"max_runs_per_hour_per_org"`
	MaxAttempts       int    `yaml:"max_attempts"`
	RetryNotExercised bool   `yaml:"retry_not_exercised"`

	// retryConfigured 记录 YAML 是否显式给出 retry_not_exercised，使默认值
	// true 不会覆盖部署显式写入的 false。
	retryConfigured bool
}

// sandboxYAMLKeys 是 assessment_auto.sandbox 允许的字段。自定义 UnmarshalYAML
// 会绕过外层 KnownFields 严格模式，因此这里显式拒绝未知字段。
var sandboxYAMLKeys = map[string]bool{
	"enabled":                   true,
	"trigger":                   true,
	"min_severity":              true,
	"concurrency":               true,
	"queue_limit":               true,
	"max_runs_per_hour_per_org": true,
	"max_attempts":              true,
	"retry_not_exercised":       true,
}

// UnmarshalYAML 在严格解码的同时记录 retry_not_exercised 是否出现，因为
// bool 的零值与“未配置”在结构体上无法区分。
func (s *AssessmentSandboxConfig) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.MappingNode {
		return fmt.Errorf("assessment_auto.sandbox 必须是映射")
	}
	for i := 0; i < len(value.Content); i += 2 {
		if key := value.Content[i].Value; !sandboxYAMLKeys[key] {
			return fmt.Errorf("assessment_auto.sandbox 未知字段 %q", key)
		}
	}
	type plain AssessmentSandboxConfig
	var decoded plain
	if err := value.Decode(&decoded); err != nil {
		return err
	}
	var probe struct {
		RetryNotExercised *bool `yaml:"retry_not_exercised"`
	}
	if err := value.Decode(&probe); err != nil {
		return err
	}
	*s = AssessmentSandboxConfig(decoded)
	s.retryConfigured = probe.RetryNotExercised != nil
	return nil
}

// 自动评估默认值：AI 快速阶段、每分钟扫描、每组织每小时 120 个任务，
// 沙箱默认关闭、默认触发模式 all。
const (
	defaultAssessmentAutoSweepIntervalSeconds = 60
	defaultAssessmentAutoBatchLimit           = 50
	defaultAssessmentAutoMaxRunsPerHour       = 120
	defaultAssessmentAutoRetryBackoffSeconds  = 900
	defaultAssessmentAutoConcurrency          = 2
	defaultAssessmentAutoTaskTimeoutSeconds   = 2700

	defaultAssessmentSandboxTrigger        = "all"
	defaultAssessmentSandboxMinSeverity    = "medium"
	defaultAssessmentSandboxConcurrency    = 2
	defaultAssessmentSandboxQueueLimit     = 500
	defaultAssessmentSandboxMaxRunsPerHour = 20
	defaultAssessmentSandboxMaxAttempts    = 3
)

// 容量参数范围。task_timeout_seconds 默认 45 分钟，覆盖大 Skill 的多块 AI
// 调用；低于 5 分钟会让 AI 阶段在正常推理完成前被取消。
const (
	minAssessmentAutoSweepIntervalSeconds = 30
	maxAssessmentAutoSweepIntervalSeconds = 3600
	minAssessmentAutoBatchLimit           = 1
	maxAssessmentAutoBatchLimit           = 500
	minAssessmentAutoMaxRunsPerHour       = 1
	maxAssessmentAutoMaxRunsPerHour       = 10000
	minAssessmentAutoRetryBackoffSeconds  = 60
	maxAssessmentAutoRetryBackoffSeconds  = 86400
	minAssessmentAutoConcurrency          = 1
	maxAssessmentAutoConcurrency          = 8
	minAssessmentAutoTaskTimeoutSeconds   = 300
	maxAssessmentAutoTaskTimeoutSeconds   = 3600

	minAssessmentSandboxConcurrency    = 1
	maxAssessmentSandboxConcurrency    = 8
	minAssessmentSandboxQueueLimit     = 1
	maxAssessmentSandboxQueueLimit     = 10000
	minAssessmentSandboxMaxRunsPerHour = 1
	maxAssessmentSandboxMaxRunsPerHour = 1000
	minAssessmentSandboxMaxAttempts    = 1
	maxAssessmentSandboxMaxAttempts    = 5
)

// evalRevisionPattern 限制递增标识为文件/镜像标签常用的安全字符，避免把
// 空白或控制字符拼进沙箱策略修订版本。
var evalRevisionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

func (c *Config) applyAssessmentAutoDefaults() {
	auto := &c.AssessmentAuto
	if len(auto.Detectors) == 0 {
		auto.Detectors = []string{"ai"}
	}
	if auto.SweepIntervalSeconds == 0 {
		auto.SweepIntervalSeconds = defaultAssessmentAutoSweepIntervalSeconds
	}
	if auto.BatchLimit == 0 {
		auto.BatchLimit = defaultAssessmentAutoBatchLimit
	}
	if auto.MaxRunsPerHour == 0 {
		auto.MaxRunsPerHour = defaultAssessmentAutoMaxRunsPerHour
	}
	if auto.RetryBackoffSeconds == 0 {
		auto.RetryBackoffSeconds = defaultAssessmentAutoRetryBackoffSeconds
	}
	if auto.Concurrency == 0 {
		auto.Concurrency = defaultAssessmentAutoConcurrency
	}
	if auto.TaskTimeoutSeconds == 0 {
		auto.TaskTimeoutSeconds = defaultAssessmentAutoTaskTimeoutSeconds
	}

	sandbox := &auto.Sandbox
	if sandbox.Trigger == "" {
		sandbox.Trigger = defaultAssessmentSandboxTrigger
	}
	if sandbox.MinSeverity == "" {
		sandbox.MinSeverity = defaultAssessmentSandboxMinSeverity
	}
	if sandbox.Concurrency == 0 {
		sandbox.Concurrency = defaultAssessmentSandboxConcurrency
	}
	if sandbox.QueueLimit == 0 {
		sandbox.QueueLimit = defaultAssessmentSandboxQueueLimit
	}
	if sandbox.MaxRunsPerHour == 0 {
		sandbox.MaxRunsPerHour = defaultAssessmentSandboxMaxRunsPerHour
	}
	if sandbox.MaxAttempts == 0 {
		sandbox.MaxAttempts = defaultAssessmentSandboxMaxAttempts
	}
	// retry_not_exercised 默认 true；仅当 YAML 未显式给出时填充，保留
	// 部署显式写入的 false。
	if !sandbox.retryConfigured {
		sandbox.RetryNotExercised = true
	}

	if c.Sandbox.EvalRevision == "" {
		c.Sandbox.EvalRevision = "1"
	}
}

// validateAssessmentAuto 校验自动评估配置。部署默认值总是参与校验，显式
// 越界值即使功能未启用也会在启动时失败，避免配置错误被静默忽略。
func (c Config) validateAssessmentAuto() error {
	auto := c.AssessmentAuto
	if len(auto.Detectors) == 0 {
		return fmt.Errorf("assessment_auto.detectors 不能为空")
	}
	seen := make(map[string]bool, len(auto.Detectors))
	for _, detector := range auto.Detectors {
		switch detector {
		case "ai", "static":
		default:
			return fmt.Errorf("assessment_auto.detectors 只支持 ai、static，实际 %q", detector)
		}
		if seen[detector] {
			return fmt.Errorf("assessment_auto.detectors 不允许重复: %q", detector)
		}
		seen[detector] = true
	}

	if err := checkAssessmentRange("sweep_interval_seconds", auto.SweepIntervalSeconds,
		minAssessmentAutoSweepIntervalSeconds, maxAssessmentAutoSweepIntervalSeconds); err != nil {
		return err
	}
	if err := checkAssessmentRange("batch_limit", auto.BatchLimit,
		minAssessmentAutoBatchLimit, maxAssessmentAutoBatchLimit); err != nil {
		return err
	}
	if err := checkAssessmentRange("max_runs_per_hour_per_org", auto.MaxRunsPerHour,
		minAssessmentAutoMaxRunsPerHour, maxAssessmentAutoMaxRunsPerHour); err != nil {
		return err
	}
	if err := checkAssessmentRange("retry_backoff_seconds", auto.RetryBackoffSeconds,
		minAssessmentAutoRetryBackoffSeconds, maxAssessmentAutoRetryBackoffSeconds); err != nil {
		return err
	}
	if err := checkAssessmentRange("concurrency", auto.Concurrency,
		minAssessmentAutoConcurrency, maxAssessmentAutoConcurrency); err != nil {
		return err
	}
	if err := checkAssessmentRange("task_timeout_seconds", auto.TaskTimeoutSeconds,
		minAssessmentAutoTaskTimeoutSeconds, maxAssessmentAutoTaskTimeoutSeconds); err != nil {
		return err
	}

	sandbox := auto.Sandbox
	switch sandbox.Trigger {
	case "all", "risk_findings":
	case "":
		return fmt.Errorf("assessment_auto.sandbox.trigger 不能为空")
	default:
		return fmt.Errorf("assessment_auto.sandbox.trigger 必须是 all 或 risk_findings，实际 %q", sandbox.Trigger)
	}
	switch sandbox.MinSeverity {
	case "critical", "high", "medium", "low", "info":
	case "":
		return fmt.Errorf("assessment_auto.sandbox.min_severity 不能为空")
	default:
		return fmt.Errorf("assessment_auto.sandbox.min_severity 无效: %q", sandbox.MinSeverity)
	}
	if err := checkAssessmentRange("sandbox.concurrency", sandbox.Concurrency,
		minAssessmentSandboxConcurrency, maxAssessmentSandboxConcurrency); err != nil {
		return err
	}
	if err := checkAssessmentRange("sandbox.queue_limit", sandbox.QueueLimit,
		minAssessmentSandboxQueueLimit, maxAssessmentSandboxQueueLimit); err != nil {
		return err
	}
	if err := checkAssessmentRange("sandbox.max_runs_per_hour_per_org", sandbox.MaxRunsPerHour,
		minAssessmentSandboxMaxRunsPerHour, maxAssessmentSandboxMaxRunsPerHour); err != nil {
		return err
	}
	if err := checkAssessmentRange("sandbox.max_attempts", sandbox.MaxAttempts,
		minAssessmentSandboxMaxAttempts, maxAssessmentSandboxMaxAttempts); err != nil {
		return err
	}
	if sandbox.Enabled && c.Sandbox.URL == "" {
		return fmt.Errorf("assessment_auto.sandbox.enabled=true 时必须配置顶层 sandbox.url")
	}
	if !evalRevisionPattern.MatchString(c.Sandbox.EvalRevision) {
		return fmt.Errorf("sandbox.eval_revision 只能包含字母、数字、点、下划线和短横线（1–64 字符）: %q",
			c.Sandbox.EvalRevision)
	}
	return nil
}

func checkAssessmentRange(field string, value, min, max int) error {
	if value < min || value > max {
		return fmt.Errorf("assessment_auto.%s 必须在 %d 到 %d 之间，实际 %d", field, min, max, value)
	}
	return nil
}
