package config

import (
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

// validAssessmentAutoTestConfig 返回除 assessment_auto 外其余必填项合法的配置，
// 供 validate 用例验证跨字段约束。
func validAssessmentAutoTestConfig() Config {
	c := Config{
		HTTPAddr: "127.0.0.1:8000",
		GRPCAddr: "127.0.0.1:9443",
		Database: Database{
			Host: "localhost", Port: 5432, Name: "axivow", User: "axivow",
			PasswordFile: "secret", SSLMode: "disable",
		},
		Session:    Session{IdleTimeout: Duration(time.Hour), AbsoluteTimeout: Duration(2 * time.Hour)},
		Auth:       Auth{LoginMaxFailures: 5, LoginFailureWindow: Duration(10 * time.Minute), LoginLockDuration: Duration(15 * time.Minute)},
		Enrollment: Enrollment{TokenTTL: Duration(time.Hour)},
		Assets:     Assets{SkillUploadMaxBytes: 1024},
	}
	c.applyDefaults()
	return c
}

func TestAssessmentAutoDefaultsAndValidation(t *testing.T) {
	cfg := Config{}
	cfg.applyDefaults()
	if len(cfg.AssessmentAuto.Detectors) != 1 || cfg.AssessmentAuto.Detectors[0] != "ai" {
		t.Fatalf("detectors=%v", cfg.AssessmentAuto.Detectors)
	}
	cfg.AssessmentAuto.Sandbox.Enabled = true
	if err := cfg.validateAssessmentAuto(); err == nil {
		t.Fatal("sandbox without url must fail")
	}
	cfg.Sandbox = validManagerConfig()
	if err := cfg.validateAssessmentAuto(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestAssessmentAutoDefaults(t *testing.T) {
	cfg := Config{}
	cfg.applyDefaults()

	auto := cfg.AssessmentAuto
	if len(auto.Detectors) != 1 || auto.Detectors[0] != "ai" {
		t.Fatalf("detectors=%v", auto.Detectors)
	}
	if auto.SweepIntervalSeconds != 60 {
		t.Fatalf("sweep_interval_seconds=%d", auto.SweepIntervalSeconds)
	}
	if auto.BatchLimit != 50 {
		t.Fatalf("batch_limit=%d", auto.BatchLimit)
	}
	if auto.MaxRunsPerHour != 120 {
		t.Fatalf("max_runs_per_hour_per_org=%d", auto.MaxRunsPerHour)
	}
	if auto.RetryBackoffSeconds != 900 {
		t.Fatalf("retry_backoff_seconds=%d", auto.RetryBackoffSeconds)
	}
	if auto.Concurrency != 2 {
		t.Fatalf("concurrency=%d", auto.Concurrency)
	}
	if auto.TaskTimeoutSeconds != 2700 {
		t.Fatalf("task_timeout_seconds=%d", auto.TaskTimeoutSeconds)
	}
	if !auto.Enabled {
		t.Fatal("assessment_auto.enabled 应按规格默认开启")
	}
	sandbox := auto.Sandbox
	if sandbox.Enabled {
		t.Fatal("sandbox.enabled 默认必须关闭")
	}
	if sandbox.Trigger != "all" || sandbox.MinSeverity != "medium" {
		t.Fatalf("trigger=%q min_severity=%q", sandbox.Trigger, sandbox.MinSeverity)
	}
	if sandbox.Concurrency != 2 || sandbox.QueueLimit != 500 {
		t.Fatalf("concurrency=%d queue_limit=%d", sandbox.Concurrency, sandbox.QueueLimit)
	}
	if sandbox.MaxRunsPerHour != 20 || sandbox.MaxAttempts != 3 {
		t.Fatalf("max_runs_per_hour=%d max_attempts=%d", sandbox.MaxRunsPerHour, sandbox.MaxAttempts)
	}
	if !sandbox.RetryNotExercised {
		t.Fatal("retry_not_exercised 默认必须为 true")
	}
}

func TestAssessmentAutoDetectorValidation(t *testing.T) {
	cases := map[string][]string{
		"empty":   nil,
		"unknown": {"semantic"},
		"repeat":  {"ai", "ai"},
	}
	for name, detectors := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := validAssessmentAutoTestConfig()
			cfg.AssessmentAuto.Detectors = detectors
			if err := cfg.validate("backend.yaml"); err == nil {
				t.Fatalf("detectors=%v 必须被拒绝", detectors)
			}
		})
	}

	cfg := validAssessmentAutoTestConfig()
	cfg.AssessmentAuto.Detectors = []string{"static", "ai"}
	if err := cfg.validate("backend.yaml"); err != nil {
		t.Fatalf("static+ai 应合法: %v", err)
	}
}

func TestAssessmentAutoRangeValidation(t *testing.T) {
	mutations := map[string]func(*AssessmentAutoConfig){
		"sweep_interval_seconds": func(c *AssessmentAutoConfig) { c.SweepIntervalSeconds = 29 },
		"batch_limit":            func(c *AssessmentAutoConfig) { c.BatchLimit = 501 },
		"max_runs_per_hour":      func(c *AssessmentAutoConfig) { c.MaxRunsPerHour = 0 },
		"retry_backoff_seconds":  func(c *AssessmentAutoConfig) { c.RetryBackoffSeconds = 59 },
		"concurrency":            func(c *AssessmentAutoConfig) { c.Concurrency = 9 },
		"task_timeout_seconds":   func(c *AssessmentAutoConfig) { c.TaskTimeoutSeconds = 299 },
		"sandbox.concurrency":    func(c *AssessmentAutoConfig) { c.Sandbox.Concurrency = 0 },
		"sandbox.queue_limit":    func(c *AssessmentAutoConfig) { c.Sandbox.QueueLimit = 0 },
		"sandbox.max_runs":       func(c *AssessmentAutoConfig) { c.Sandbox.MaxRunsPerHour = 1001 },
		"sandbox.max_attempts":   func(c *AssessmentAutoConfig) { c.Sandbox.MaxAttempts = 6 },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			cfg := validAssessmentAutoTestConfig()
			mutate(&cfg.AssessmentAuto)
			err := cfg.validate("backend.yaml")
			if err == nil {
				t.Fatalf("%s 越界必须被拒绝", name)
			}
			if !strings.Contains(err.Error(), "assessment_auto") {
				t.Fatalf("错误应指出 assessment_auto: %v", err)
			}
		})
	}
}

func TestAssessmentAutoSandboxTriggerValidation(t *testing.T) {
	cases := map[string]struct {
		trigger string
		level   string
	}{
		"trigger": {"sometimes", "medium"},
		"level":   {"all", "severe"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := validAssessmentAutoTestConfig()
			cfg.AssessmentAuto.Sandbox.Trigger = tc.trigger
			cfg.AssessmentAuto.Sandbox.MinSeverity = tc.level
			if err := cfg.validate("backend.yaml"); err == nil {
				t.Fatalf("trigger=%q min_severity=%q 必须被拒绝", tc.trigger, tc.level)
			}
		})
	}
}

func TestAssessmentAutoSandboxRequiresManagerURL(t *testing.T) {
	cfg := validAssessmentAutoTestConfig()
	cfg.AssessmentAuto.Sandbox.Enabled = true
	cfg.Sandbox = SandboxRuntimeConfig{}
	err := cfg.validate("backend.yaml")
	if err == nil || !strings.Contains(err.Error(), "sandbox.manager.url") {
		t.Fatalf("sandbox.enabled=true 且未配置 Manager 必须被拒绝: %v", err)
	}

	cfg.Sandbox = validManagerConfig()
	if err := cfg.validate("backend.yaml"); err != nil {
		t.Fatalf("配置 Manager 后应合法: %v", err)
	}
}

func TestSandboxEvalRevisionDefaultsAndValidation(t *testing.T) {
	cfg := Config{}
	cfg.applyDefaults()
	if cfg.Sandbox.EvalRevision != "1" {
		t.Fatalf("eval_revision 默认=%q，期望 1", cfg.Sandbox.EvalRevision)
	}
	if got := cfg.Sandbox.EffectiveEvalRevision(); got != "1" {
		t.Fatalf("EffectiveEvalRevision=%q", got)
	}

	cfg = validAssessmentAutoTestConfig()
	cfg.Sandbox.EvalRevision = "bad revision"
	if err := cfg.validate("backend.yaml"); err == nil {
		t.Fatal("包含空格的 eval_revision 必须被拒绝")
	}

	cfg.Sandbox.EvalRevision = "2026.11-image-2"
	if err := cfg.validate("backend.yaml"); err != nil {
		t.Fatalf("合法 eval_revision 被拒绝: %v", err)
	}
}

func TestAssessmentAutoYAMLDecode(t *testing.T) {
	raw := `
assessment_auto:
  enabled: true
  detectors: [static]
  sandbox:
    enabled: false
    retry_not_exercised: false
`
	decoder := yaml.NewDecoder(strings.NewReader(raw))
	decoder.KnownFields(true)
	var cfg Config
	if err := decoder.Decode(&cfg); err != nil {
		t.Fatalf("解码 assessment_auto: %v", err)
	}
	cfg.applyDefaults()
	if !cfg.AssessmentAuto.Enabled {
		t.Fatal("enabled 未生效")
	}
	if len(cfg.AssessmentAuto.Detectors) != 1 || cfg.AssessmentAuto.Detectors[0] != "static" {
		t.Fatalf("detectors=%v", cfg.AssessmentAuto.Detectors)
	}
	// 显式 false 不能被默认 true 覆盖。
	if cfg.AssessmentAuto.Sandbox.RetryNotExercised {
		t.Fatal("显式 retry_not_exercised=false 被默认值覆盖")
	}
	// 其余容量参数仍取默认值。
	if cfg.AssessmentAuto.BatchLimit != 50 || cfg.AssessmentAuto.Sandbox.QueueLimit != 500 {
		t.Fatalf("defaults not applied: %+v", cfg.AssessmentAuto)
	}
}

func TestAssessmentAutoRejectsUnknownFields(t *testing.T) {
	for name, raw := range map[string]string{
		"top":     "assessment_auto:\n  unknown_field: 1\n",
		"sandbox": "assessment_auto:\n  sandbox:\n    unknown_field: 1\n",
	} {
		t.Run(name, func(t *testing.T) {
			decoder := yaml.NewDecoder(strings.NewReader(raw))
			decoder.KnownFields(true)
			var cfg Config
			if err := decoder.Decode(&cfg); err == nil {
				t.Fatal("assessment_auto 未知字段必须被拒绝")
			}
		})
	}
}

func TestAssessmentAutoExplicitValuesNotSilentlyDefaulted(t *testing.T) {
	cases := map[string]string{
		"empty detectors":           "assessment_auto:\n  detectors: []\n",
		"zero concurrency":          "assessment_auto:\n  concurrency: 0\n",
		"zero batch":                "assessment_auto:\n  batch_limit: 0\n",
		"empty sandbox concurrency": "assessment_auto:\n  sandbox:\n    concurrency: 0\n",
		"enabled false":             "assessment_auto:\n  enabled: false\n",
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			decoder := yaml.NewDecoder(strings.NewReader(raw))
			decoder.KnownFields(true)
			var cfg Config
			if err := decoder.Decode(&cfg); err != nil {
				t.Fatalf("解码: %v", err)
			}
			cfg.applyDefaults()
			if name == "enabled false" {
				if cfg.AssessmentAuto.Enabled {
					t.Fatal("显式 enabled=false 不能被默认值覆盖")
				}
				if err := cfg.validateAssessmentAuto(); err != nil {
					t.Fatalf("显式 enabled=false 应合法: %v", err)
				}
				return
			}
			if err := cfg.validateAssessmentAuto(); err == nil {
				t.Fatalf("%s 必须被校验拒绝，不能静默使用默认值", name)
			}
		})
	}
}
